package siyuan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
	"github.com/feedweir/feedweir/internal/integrations"
)

var (
	localAssetPattern  = regexp.MustCompile(`/api/media/asset/([^/\s)"'>]+)/([a-zA-Z0-9._%-]+)`)
	unsafeDocNameChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)
	entrySyncLocksMu   sync.Mutex
	entrySyncLocks     = make(map[string]*sync.Mutex)
)

func lockEntrySync(userID, entryID int64) func() {
	key := fmt.Sprintf("%d:%d", userID, entryID)
	entrySyncLocksMu.Lock()
	mu, ok := entrySyncLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		entrySyncLocks[key] = mu
	}
	entrySyncLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// SyncResult describes the outcome of syncing a single FeedWeir entry to SiYuan Note.
type SyncResult struct {
	DocID          string `json:"doc_id"`
	Path           string `json:"path"`
	Status         string `json:"status"`
	UploadedAssets int    `json:"uploaded_assets"`
}

func sanitizeDocTitle(title string) string {
	s := strings.TrimSpace(title)
	s = unsafeDocNameChars.ReplaceAllString(s, "_")
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > 60 {
		s = string(runes[:60])
	}
	s = strings.Trim(s, "._- ")
	if s == "" {
		return "untitled"
	}
	return s
}

func renderAnnotationsMarkdown(anns []db.EntryAnnotation) string {
	if len(anns) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## 划线与笔记\n\n")
	for _, a := range anns {
		for _, ln := range strings.Split(strings.TrimSpace(a.QuoteText), "\n") {
			b.WriteString("> " + ln + "\n")
		}
		if len(a.Comments) > 0 {
			if len(a.Comments) == 1 {
				if c := strings.TrimSpace(a.Comments[0].Content); c != "" {
					b.WriteString("\n- 笔记：" + c + "\n")
				}
			} else {
				b.WriteString("\n- 笔记时间线：\n")
				for _, c := range a.Comments {
					if txt := strings.TrimSpace(c.Content); txt != "" {
						b.WriteString(fmt.Sprintf("  - [%s] %s\n", c.CreatedAt.UTC().Format("2006-01-02 15:04"), txt))
					}
				}
			}
		} else if note := strings.TrimSpace(a.Note); note != "" {
			b.WriteString("\n- 笔记：" + note + "\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func renderEntryMarkdown(e db.Entry, anns []db.EntryAnnotation) string {
	var b strings.Builder
	b.WriteString("# " + strings.TrimSpace(e.Title) + "\n\n")
	if strings.TrimSpace(e.FeedTitle) != "" {
		b.WriteString("- 来源：" + strings.TrimSpace(e.FeedTitle) + "\n")
	}
	if strings.TrimSpace(e.Author) != "" {
		b.WriteString("- 作者：" + strings.TrimSpace(e.Author) + "\n")
	}
	if !e.PublishedAt.IsZero() {
		b.WriteString("- 发布时间：" + e.PublishedAt.UTC().Format("2006-01-02 15:04") + " UTC\n")
	}
	if strings.TrimSpace(e.URL) != "" {
		b.WriteString("- 原文链接：" + strings.TrimSpace(e.URL) + "\n")
	}
	if len(e.Tags) > 0 {
		names := make([]string, 0, len(e.Tags))
		for _, t := range e.Tags {
			if n := strings.TrimSpace(t.Name); n != "" {
				names = append(names, n)
			}
		}
		if len(names) > 0 {
			b.WriteString("- 标签：" + strings.Join(names, ", ") + "\n")
		}
	}
	b.WriteString("\n---\n\n")

	htmlBody := e.ContentHTML
	if strings.TrimSpace(e.FulltextHTML) != "" {
		htmlBody = e.FulltextHTML
	}
	if strings.TrimSpace(htmlBody) != "" {
		if mdBody, err := exporter.ConvertHTMLToMarkdown(htmlBody); err == nil && mdBody != "" {
			b.WriteString(mdBody)
			b.WriteString("\n")
		}
	} else if strings.TrimSpace(e.Summary) != "" {
		b.WriteString(strings.TrimSpace(e.Summary))
		b.WriteString("\n")
	}

	if annMd := renderAnnotationsMarkdown(anns); annMd != "" {
		b.WriteString("\n---\n\n")
		b.WriteString(annMd)
	}
	return b.String()
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// safeUploadAssetName produces an ASCII-safe multipart filename for SiYuan /api/asset/upload.
func safeUploadAssetName(prefix, file string) string {
	isPureASCII := true
	for i := 0; i < len(prefix); i++ {
		c := prefix[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			isPureASCII = false
			break
		}
	}
	if isPureASCII && prefix != "" {
		return prefix + "-" + file
	}
	return "asset-" + sha256Hex(prefix)[:8] + "-" + file
}

func uploadAndRewriteLocalAssets(ctx context.Context, client *Client, assetsDir, md string) (string, int) {
	if strings.TrimSpace(assetsDir) == "" {
		return md, 0
	}
	matches := localAssetPattern.FindAllStringSubmatch(md, -1)
	if len(matches) == 0 {
		return md, 0
	}
	replaced := make(map[string]string, len(matches))
	uploaded := 0
	absBase, err := filepath.Abs(assetsDir)
	if err != nil {
		return md, 0
	}

	for _, m := range matches {
		orig := m[0]
		if _, done := replaced[orig]; done {
			continue
		}
		prefix, pErr := url.PathUnescape(m[1])
		file, fErr := url.PathUnescape(m[2])
		if pErr != nil || fErr != nil || prefix == "" || file == "" {
			continue
		}
		if strings.Contains(prefix, "..") || strings.Contains(file, "..") ||
			strings.ContainsAny(prefix, `/\`) || strings.ContainsAny(file, `/\`) ||
			strings.ContainsRune(prefix, 0) || strings.ContainsRune(file, 0) {
			continue
		}
		candidate := filepath.Join(absBase, prefix, file)
		absTarget, absErr := filepath.Abs(candidate)
		if absErr != nil || !strings.HasPrefix(absTarget, absBase+string(filepath.Separator)) {
			continue
		}
		data, readErr := os.ReadFile(absTarget)
		if readErr != nil || len(data) == 0 {
			continue
		}
		uploadName := safeUploadAssetName(prefix, file)
		remotePath, upErr := client.UploadAsset(ctx, uploadName, data)
		if upErr != nil {
			applog.L("siyuan").Warn("upload local asset to siyuan failed", "file", uploadName, "error", applog.RedactError(upErr))
			continue
		}
		replaced[orig] = remotePath
		uploaded++
	}
	out := md
	for orig, remote := range replaced {
		out = strings.ReplaceAll(out, orig, remote)
	}
	return out, uploaded
}

// Target adapts SiYuan Note sync to the integrations.NoteSyncTarget interface.
type Target struct {
	store        *db.Store
	allowPrivate bool
}

var _ integrations.NoteSyncTarget = (*Target)(nil)

// NewNoteSyncTarget constructs a SiYuan implementation of integrations.NoteSyncTarget.
func NewNoteSyncTarget(store *db.Store, allowPrivate bool) *Target {
	return &Target{store: store, allowPrivate: allowPrivate}
}

// Name returns the stable identifier for this note sync target.
func (t *Target) Name() string {
	return "siyuan"
}

// SyncEntry pushes entryID for userID to SiYuan Note and returns a normalized NoteSyncResult.
func (t *Target) SyncEntry(ctx context.Context, userID, entryID int64, force bool) (*integrations.NoteSyncResult, error) {
	res, err := SyncEntry(ctx, t.store, t.allowPrivate, userID, entryID, force)
	if err != nil || res == nil {
		return nil, err
	}
	return &integrations.NoteSyncResult{
		DocID:          res.DocID,
		Path:           res.Path,
		Status:         res.Status,
		UploadedAssets: res.UploadedAssets,
	}, nil
}

// SyncEntry syncs a single FeedWeir entry (and its annotations) to the user's configured SiYuan Note instance.
func SyncEntry(ctx context.Context, store *db.Store, allowPrivate bool, userID, entryID int64, force bool) (*SyncResult, error) {
	// Serialize concurrent sync attempts per (userID, entryID) to prevent duplicate SiYuan documents.
	unlock := lockEntrySync(userID, entryID)
	defer unlock()

	recordFailure := func(targetURL string, syncErr error) {
		msg := applog.RedactError(syncErr)
		if uErr := store.UpsertSiYuanSyncEntry(ctx, db.SiYuanSyncEntry{
			UserID:    userID,
			EntryID:   entryID,
			LastError: msg,
		}); uErr != nil {
			applog.L("siyuan").Warn("persist siyuan entry error failed", "user_id", userID, "entry_id", entryID, "error", applog.RedactError(uErr))
		}
		if sErr := store.RecordSiYuanLastStatus(ctx, userID, msg); sErr != nil {
			applog.L("siyuan").Warn("persist siyuan config error failed", "user_id", userID, "error", applog.RedactError(sErr))
		}
		applog.L("siyuan").Warn("siyuan entry sync failed",
			"user_id", userID,
			"entry_id", entryID,
			"target_host", applog.RedactURL(targetURL),
			"error", msg,
		)
	}

	cfg, err := store.GetSiYuanConfig(ctx, userID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.NotebookID) == "" {
		return nil, errors.New("请先完善思源笔记服务地址与目标笔记本")
	}
	token, err := store.GetUserSecret(ctx, userID, db.SecretSiYuanAPIToken)
	if err != nil {
		recordFailure(cfg.BaseURL, err)
		return nil, err
	}
	client, err := NewClient(cfg.BaseURL, token, allowPrivate)
	if err != nil {
		recordFailure(cfg.BaseURL, err)
		return nil, err
	}
	prefix, err := NormalizePathPrefix(cfg.PathPrefix)
	if err != nil {
		recordFailure(cfg.BaseURL, err)
		return nil, err
	}

	entry, err := store.GetEntryForUser(ctx, userID, entryID)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return nil, errors.New("文章不存在")
	}
	anns, err := store.ListEntryAnnotations(ctx, userID, entryID)
	if err != nil {
		return nil, err
	}

	md := renderEntryMarkdown(*entry, anns)
	contentHash := sha256Hex(md)

	existing, err := store.GetSiYuanSyncEntry(ctx, userID, entryID)
	if err != nil {
		return nil, err
	}
	if !force && existing != nil && existing.SiYuanDocID != "" && existing.ContentHash == contentHash && existing.LastError == "" {
		return &SyncResult{
			DocID:  existing.SiYuanDocID,
			Path:   existing.SiYuanPath,
			Status: "unchanged",
		}, nil
	}

	now := time.Now().UTC()

	// Incremental update: if the mapped SiYuan document still exists, skip redundant appends when
	// contentHash matches, or append a timestamped snapshot preserving user edits and backlinks.
	if existing != nil && existing.SiYuanDocID != "" {
		exists, exErr := client.BlockExists(ctx, existing.SiYuanDocID)
		if exErr != nil {
			recordFailure(cfg.BaseURL, exErr)
			return nil, exErr
		}
		if exists {
			if existing.ContentHash == contentHash && existing.LastError == "" {
				return &SyncResult{
					DocID:  existing.SiYuanDocID,
					Path:   existing.SiYuanPath,
					Status: "unchanged",
				}, nil
			}
			var inc strings.Builder
			inc.WriteString(fmt.Sprintf("\n---\n\n> FeedWeir 增量同步更新（%s UTC）\n\n", now.Format("2006-01-02 15:04")))
			inc.WriteString(fmt.Sprintf("- 当前标题：%s\n", strings.TrimSpace(entry.Title)))
			if len(entry.Tags) > 0 {
				names := make([]string, 0, len(entry.Tags))
				for _, t := range entry.Tags {
					if n := strings.TrimSpace(t.Name); n != "" {
						names = append(names, n)
					}
				}
				if len(names) > 0 {
					inc.WriteString("- 标签：" + strings.Join(names, ", ") + "\n")
				}
			}
			if annMd := renderAnnotationsMarkdown(anns); annMd != "" {
				inc.WriteString("\n" + annMd)
			}
			if err := client.AppendBlock(ctx, existing.SiYuanDocID, inc.String()); err != nil {
				recordFailure(cfg.BaseURL, err)
				return nil, err
			}
			if err := store.UpsertSiYuanSyncEntry(ctx, db.SiYuanSyncEntry{
				UserID:      userID,
				EntryID:     entryID,
				SiYuanDocID: existing.SiYuanDocID,
				SiYuanPath:  existing.SiYuanPath,
				ContentHash: contentHash,
				SyncedAt:    &now,
				LastError:   "",
			}); err != nil {
				return nil, err
			}
			if sErr := store.RecordSiYuanLastStatus(ctx, userID, ""); sErr != nil {
				applog.L("siyuan").Warn("update siyuan last status failed", "user_id", userID, "error", applog.RedactError(sErr))
			}
			applog.L("siyuan").Info("siyuan entry incrementally updated",
				"user_id", userID,
				"entry_id", entryID,
				"doc_id", existing.SiYuanDocID,
			)
			return &SyncResult{
				DocID:  existing.SiYuanDocID,
				Path:   existing.SiYuanPath,
				Status: "updated",
			}, nil
		}
	}

	uploadedAssets := 0
	if cfg.UploadAssets {
		md, uploadedAssets = uploadAndRewriteLocalAssets(ctx, client, store.AssetsDir, md)
	}

	monthBucket := now.Format("2006-01")
	if !entry.PublishedAt.IsZero() {
		monthBucket = entry.PublishedAt.UTC().Format("2006-01")
	}
	docPath := fmt.Sprintf("%s/%s/%s-%d", prefix, monthBucket, sanitizeDocTitle(entry.Title), entry.ID)
	docID, err := client.CreateDocWithMd(ctx, cfg.NotebookID, docPath, md)
	if err != nil {
		recordFailure(cfg.BaseURL, err)
		return nil, err
	}

	attrs := map[string]string{
		"custom-feedweir-entry-id": fmt.Sprintf("%d", entry.ID),
	}
	if strings.TrimSpace(entry.URL) != "" {
		attrs["custom-feedweir-url"] = strings.TrimSpace(entry.URL)
	}
	if attrErr := client.SetBlockAttrs(ctx, docID, attrs); attrErr != nil {
		applog.L("siyuan").Warn("set siyuan custom attrs failed", "doc_id", docID, "entry_id", entryID, "error", applog.RedactError(attrErr))
	}

	if err := store.UpsertSiYuanSyncEntry(ctx, db.SiYuanSyncEntry{
		UserID:      userID,
		EntryID:     entryID,
		SiYuanDocID: docID,
		SiYuanPath:  docPath,
		ContentHash: contentHash,
		SyncedAt:    &now,
		LastError:   "",
	}); err != nil {
		applog.L("siyuan").Error("created siyuan doc but failed to persist mapping",
			"user_id", userID,
			"entry_id", entryID,
			"doc_id", docID,
			"error", applog.RedactError(err),
		)
		return nil, err
	}
	if sErr := store.RecordSiYuanLastStatus(ctx, userID, ""); sErr != nil {
		applog.L("siyuan").Warn("update siyuan last status failed", "user_id", userID, "error", applog.RedactError(sErr))
	}
	applog.L("siyuan").Info("siyuan entry created",
		"user_id", userID,
		"entry_id", entryID,
		"doc_id", docID,
		"uploaded_assets", uploadedAssets,
	)
	return &SyncResult{
		DocID:          docID,
		Path:           docPath,
		Status:         "created",
		UploadedAssets: uploadedAssets,
	}, nil
}
