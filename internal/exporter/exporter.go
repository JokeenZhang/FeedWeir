package exporter

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/opml"
)

const (
	exportEntryBatchSize = 100
	exportSavedBatchSize = 50
)

var unsafeFilenameChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)

// AssetScope controls which archived images are bundled into an exported ZIP archive.
type AssetScope string

const (
	AssetScopeProtected AssetScope = "protected"
	AssetScopeAll       AssetScope = "all"
	AssetScopeNone      AssetScope = "none"
)

// ArchiveOptions customizes archive packaging behavior.
type ArchiveOptions struct {
	AssetScope AssetScope
}

// NormalizeAssetScope returns a valid AssetScope, defaulting to AssetScopeProtected.
func NormalizeAssetScope(raw string) AssetScope {
	switch AssetScope(strings.ToLower(strings.TrimSpace(raw))) {
	case AssetScopeNone:
		return AssetScopeNone
	case AssetScopeAll:
		return AssetScopeAll
	default:
		return AssetScopeProtected
	}
}

// PreparedArchive holds lightweight metadata and entry IDs ready to stream into a ZIP writer.
type PreparedArchive struct {
	ctx         context.Context
	store       *db.Store
	userID      int64
	OPMLBytes   []byte
	ExportedAt  string
	Folders     []db.Folder
	Feeds       []db.Feed
	Tags        []db.Tag
	Settings    map[string]string
	Annotations []db.EntryAnnotation
	EntryLinks  []db.EntryLink
	entryIDs    []int64
	AssetsDir   string
	assetScope  AssetScope
}

// PrepareArchive queries and validates lightweight export metadata owned by userID with protected-only assets.
func PrepareArchive(ctx context.Context, store *db.Store, userID int64) (*PreparedArchive, error) {
	return PrepareArchiveWithOptions(ctx, store, userID, ArchiveOptions{AssetScope: AssetScopeProtected})
}

// PrepareArchiveWithOptions queries export metadata owned by userID using opts.
func PrepareArchiveWithOptions(ctx context.Context, store *db.Store, userID int64, opts ArchiveOptions) (*PreparedArchive, error) {
	opmlBytes, err := opml.Export(ctx, store, userID)
	if err != nil {
		return nil, fmt.Errorf("export opml: %w", err)
	}
	folders, err := loadFolders(ctx, store, userID)
	if err != nil {
		return nil, err
	}
	feeds, err := loadFeeds(ctx, store, userID)
	if err != nil {
		return nil, err
	}
	tags, err := loadTags(ctx, store, userID)
	if err != nil {
		return nil, err
	}
	settings, err := store.GetUserSettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	if settings == nil {
		settings = map[string]string{}
	}
	delete(settings, "webdav_password")
	entryIDs, err := store.ListEntryIDsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	annotations, err := store.ListAllAnnotationsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if annotations == nil {
		annotations = []db.EntryAnnotation{}
	}
	entryLinks, err := store.ListAllManualEntryLinksForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if entryLinks == nil {
		entryLinks = []db.EntryLink{}
	}

	return &PreparedArchive{
		ctx:         ctx,
		store:       store,
		userID:      userID,
		OPMLBytes:   opmlBytes,
		ExportedAt:  time.Now().UTC().Format(time.RFC3339),
		Folders:     folders,
		Feeds:       feeds,
		Tags:        tags,
		Settings:    settings,
		Annotations: annotations,
		EntryLinks:  entryLinks,
		entryIDs:    entryIDs,
		AssetsDir:   store.AssetsDir,
		assetScope:  NormalizeAssetScope(string(opts.AssetScope)),
	}, nil
}

func writeIndentedJSONField(w io.Writer, key string, val any, trailingComma bool) error {
	keyBytes, err := json.Marshal(key)
	if err != nil {
		return err
	}
	valBytes, err := json.MarshalIndent(val, "  ", "  ")
	if err != nil {
		return err
	}
	suffix := "\n"
	if trailingComma {
		suffix = ",\n"
	}
	_, err = fmt.Fprintf(w, "  %s: %s%s", keyBytes, valBytes, suffix)
	return err
}

// WriteZIP streams a PreparedArchive into w with bounded per-batch entry memory.
func (p *PreparedArchive) WriteZIP(w io.Writer) error {
	if p == nil || p.store == nil {
		return fmt.Errorf("prepared archive store is required")
	}
	ctx := p.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	zw := zip.NewWriter(w)
	// Leave zw unclosed on mid-stream errors so callers do not see a deceptive partial central directory.

	if err := writeZipFile(zw, "subscriptions.opml", p.OPMLBytes); err != nil {
		return err
	}

	annByEntry := make(map[int64][]db.EntryAnnotation)
	linkedEntryIDs := make(map[int64]bool)
	for _, a := range p.Annotations {
		annByEntry[a.EntryID] = append(annByEntry[a.EntryID], a)
		for _, targetID := range db.ParseEntryMentionIDs(a.Note) {
			linkedEntryIDs[targetID] = true
		}
		for _, c := range a.Comments {
			for _, targetID := range db.ParseEntryMentionIDs(c.Content) {
				linkedEntryIDs[targetID] = true
			}
		}
	}
	for _, l := range p.EntryLinks {
		linkedEntryIDs[l.SourceEntryID] = true
		linkedEntryIDs[l.TargetEntryID] = true
	}

	seenAssets := make(map[string]bool)
	var assetList []string
	collectAssets := func(e db.Entry) {
		for _, m := range db.ExtractAssetRelPaths(e.ContentHTML, e.FulltextHTML, e.ThumbnailURL) {
			rel := filepath.FromSlash(m)
			if !seenAssets[rel] {
				full := filepath.Join(p.AssetsDir, rel)
				if info, statErr := os.Stat(full); statErr == nil && !info.IsDir() {
					seenAssets[rel] = true
					assetList = append(assetList, rel)
				}
			}
		}
	}

	metaFile, err := zw.Create("metadata.json")
	if err != nil {
		return err
	}
	if _, err := io.WriteString(metaFile, "{\n"); err != nil {
		return err
	}
	if err := writeIndentedJSONField(metaFile, "exported_at", p.ExportedAt, true); err != nil {
		return err
	}
	if err := writeIndentedJSONField(metaFile, "app", "FeedWeir (讯堰)", true); err != nil {
		return err
	}
	if err := writeIndentedJSONField(metaFile, "user_id", p.userID, true); err != nil {
		return err
	}
	if err := writeIndentedJSONField(metaFile, "folders", p.Folders, true); err != nil {
		return err
	}
	if err := writeIndentedJSONField(metaFile, "feeds", p.Feeds, true); err != nil {
		return err
	}
	if err := writeIndentedJSONField(metaFile, "tags", p.Tags, true); err != nil {
		return err
	}
	if err := writeIndentedJSONField(metaFile, "settings", p.Settings, true); err != nil {
		return err
	}

	if _, err := io.WriteString(metaFile, `  "entries": [`); err != nil {
		return err
	}
	scope := NormalizeAssetScope(string(p.assetScope))
	var savedEntryIDs []int64
	totalEntries := 0
	if err := p.forEachEntryBatch(ctx, p.entryIDs, exportEntryBatchSize, func(batch []db.Entry) error {
		for _, e := range batch {
			isProtected := e.IsReadLater || e.IsMediaPinned || len(e.Tags) > 0 || len(annByEntry[e.ID]) > 0 || linkedEntryIDs[e.ID]
			if scope == AssetScopeAll || (scope == AssetScopeProtected && isProtected) {
				collectAssets(e)
			}
			if isProtected {
				savedEntryIDs = append(savedEntryIDs, e.ID)
			}
			b, err := json.MarshalIndent(e, "    ", "  ")
			if err != nil {
				return err
			}
			if totalEntries == 0 {
				if _, err := io.WriteString(metaFile, "\n    "); err != nil {
					return err
				}
			} else {
				if _, err := io.WriteString(metaFile, ",\n    "); err != nil {
					return err
				}
			}
			if _, err := metaFile.Write(b); err != nil {
				return err
			}
			totalEntries++
		}
		return nil
	}); err != nil {
		return err
	}
	if totalEntries == 0 {
		if _, err := io.WriteString(metaFile, "],\n"); err != nil {
			return err
		}
	} else {
		if _, err := io.WriteString(metaFile, "\n  ],\n"); err != nil {
			return err
		}
	}
	if err := writeIndentedJSONField(metaFile, "annotations", p.Annotations, true); err != nil {
		return err
	}
	if err := writeIndentedJSONField(metaFile, "entry_links", p.EntryLinks, false); err != nil {
		return err
	}
	if _, err := io.WriteString(metaFile, "}\n"); err != nil {
		return err
	}

	exportedMarkdownCount := 0
	if err := p.forEachEntryBatch(ctx, savedEntryIDs, exportSavedBatchSize, func(batch []db.Entry) error {
		for _, e := range batch {
			md := renderEntryMarkdown(e, annByEntry[e.ID])
			datePrefix := e.PublishedAt.Format("2006-01-02")
			safeTitle := sanitizeFilename(e.Title)
			if safeTitle == "" {
				safeTitle = "untitled"
			}
			name := fmt.Sprintf("saved/%s-%s-%d.md", datePrefix, safeTitle, e.ID)
			if err := writeZipFile(zw, name, []byte(md)); err != nil {
				return err
			}
			exportedMarkdownCount++
		}
		return nil
	}); err != nil {
		return err
	}

	for _, rel := range assetList {
		if err := ctx.Err(); err != nil {
			return err
		}
		fullPath := filepath.Join(p.AssetsDir, rel)
		zipPath := filepath.ToSlash(filepath.Join("assets", rel))
		if err := copyFileToZip(zw, zipPath, fullPath); err != nil {
			return err
		}
	}

	readme := fmt.Sprintf(
		"讯堰 (FeedWeir) 个人全量便携归档\n导出时间 (UTC): %s\n订阅源数量: %d\n文章总数: %d\n已保存 Markdown 篇数 (稍后阅读/带标签/永久离线归档): %d\n离线图片文件数 (策略: %s): %d\n\n文件说明:\n- subscriptions.opml: 标准 OPML 2.0 订阅文件，可导入任何 RSS 阅读器\n- metadata.json: 个人订阅、文件夹、标签、配置与文章结构化 JSON 数据\n- saved/*.md: 珍藏文章的独立 Markdown 副本（含 YAML Frontmatter），可直接由 Obsidian / 思源笔记打开\n- assets/*: 本地离线归档的图片附件，与 saved/*.md 相对路径自动关联\n",
		p.ExportedAt, len(p.Feeds), totalEntries, exportedMarkdownCount, string(scope), len(assetList),
	)
	if err := writeZipFile(zw, "README.txt", []byte(readme)); err != nil {
		return err
	}

	return zw.Close()
}

func (p *PreparedArchive) forEachEntryBatch(ctx context.Context, ids []int64, batchSize int, fn func([]db.Entry) error) error {
	for start := 0; start < len(ids); start += batchSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := start + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		batch, err := p.store.GetEntriesByIDsForUser(ctx, p.userID, ids[start:end])
		if err != nil {
			return err
		}
		if err := fn(batch); err != nil {
			return err
		}
	}
	return nil
}

// BuildArchiveZIP writes a zero-lock-in archive for userID.
func BuildArchiveZIP(ctx context.Context, store *db.Store, userID int64, w io.Writer) error {
	prep, err := PrepareArchive(ctx, store, userID)
	if err != nil {
		return err
	}
	return prep.WriteZIP(w)
}

func copyFileToZip(zw *zip.Writer, zipPath, diskPath string) error {
	f, err := os.Open(diskPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()
	wEntry, err := zw.Create(zipPath)
	if err != nil {
		return err
	}
	_, err = io.Copy(wEntry, f)
	return err
}

func renderEntryMarkdown(e db.Entry, anns []db.EntryAnnotation) string {
	htmlBody := e.ContentHTML
	if e.HasFulltext && strings.TrimSpace(e.FulltextHTML) != "" {
		htmlBody = e.FulltextHTML
	}
	htmlBody = strings.ReplaceAll(htmlBody, "/api/media/asset/", "../assets/")

	mdBody, err := htmltomarkdown.ConvertString(htmlBody)
	if err != nil || strings.TrimSpace(mdBody) == "" {
		mdBody = e.Summary
	}

	var tagNames []string
	for _, t := range e.Tags {
		tagNames = append(tagNames, fmt.Sprintf("%q", t.Name))
	}

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString(fmt.Sprintf("title: %q\n", e.Title))
	b.WriteString(fmt.Sprintf("source: %q\n", e.FeedTitle))
	if e.Author != "" {
		b.WriteString(fmt.Sprintf("author: %q\n", e.Author))
	}
	if e.URL != "" {
		b.WriteString(fmt.Sprintf("url: %q\n", e.URL))
	}
	b.WriteString(fmt.Sprintf("published_at: %q\n", e.PublishedAt.UTC().Format(time.RFC3339)))
	b.WriteString(fmt.Sprintf("read_later: %t\n", e.IsReadLater))
	b.WriteString(fmt.Sprintf("has_fulltext: %t\n", e.HasFulltext))
	b.WriteString(fmt.Sprintf("tags: [%s]\n", strings.Join(tagNames, ", ")))
	b.WriteString("---\n\n")
	b.WriteString("# " + e.Title + "\n\n")
	if e.URL != "" {
		b.WriteString(fmt.Sprintf("> 原文链接：[%s](%s)\n\n", e.URL, e.URL))
	}
	b.WriteString(strings.TrimSpace(mdBody))
	b.WriteString("\n")
	if len(anns) > 0 {
		b.WriteString("\n## 划线与笔记\n\n")
		for _, a := range anns {
			lines := strings.Split(strings.TrimSpace(a.QuoteText), "\n")
			for _, ln := range lines {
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
							b.WriteString(fmt.Sprintf("  - [%s] %s\n", c.CreatedAt.Local().Format("2006-01-02 15:04"), txt))
						}
					}
				}
			} else if note := strings.TrimSpace(a.Note); note != "" {
				b.WriteString("\n- 笔记：" + note + "\n")
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func writeZipFile(zw *zip.Writer, name string, data []byte) error {
	f, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return err
}

func sanitizeFilename(name string) string {
	s := strings.TrimSpace(name)
	s = unsafeFilenameChars.ReplaceAllString(s, "_")
	s = strings.Join(strings.Fields(s), "_")
	runes := []rune(s)
	if len(runes) > 60 {
		s = string(runes[:60])
	}
	return strings.Trim(s, "._- ")
}

func loadFolders(ctx context.Context, store *db.Store, userID int64) ([]db.Folder, error) {
	rows, err := store.DB.QueryContext(ctx, `SELECT id, user_id, name, sort_order, created_at FROM folders WHERE user_id = ? ORDER BY sort_order ASC, id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []db.Folder{}
	for rows.Next() {
		var f db.Folder
		if err := rows.Scan(&f.ID, &f.UserID, &f.Name, &f.SortOrder, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func loadFeeds(ctx context.Context, store *db.Store, userID int64) ([]db.Feed, error) {
	rows, err := store.DB.QueryContext(ctx, `
		SELECT id, user_id, folder_id, title, feed_url, site_url, description, icon_url,
		       auto_fulltext, use_proxy, default_view, margin_notes_mode, is_pinned, archived_at, refresh_interval_min,
		       last_fetched_at, next_fetch_at, last_error, error_count,
		       scraper_selector, user_agent, created_at, updated_at
		FROM feeds WHERE user_id = ? AND unsubscribed_at IS NULL ORDER BY id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []db.Feed{}
	for rows.Next() {
		var f db.Feed
		var autoFT, useProxy, isPinned int
		var folderID sql.NullInt64
		if err := rows.Scan(
			&f.ID, &f.UserID, &folderID, &f.Title, &f.FeedURL, &f.SiteURL, &f.Description, &f.IconURL,
			&autoFT, &useProxy, &f.DefaultView, &f.MarginNotesMode, &isPinned, &f.ArchivedAt, &f.RefreshIntervalMin,
			&f.LastFetchedAt, &f.NextFetchAt, &f.LastError, &f.ErrorCount,
			&f.ScraperSelector, &f.UserAgent, &f.CreatedAt, &f.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if folderID.Valid {
			v := folderID.Int64
			f.FolderID = &v
		}
		f.AutoFulltext = autoFT != 0
		f.UseProxy = useProxy != 0
		f.IsArchived = f.ArchivedAt != nil
		f.IsPinned = isPinned != 0 && !f.IsArchived
		out = append(out, f)
	}
	return out, rows.Err()
}

func loadTags(ctx context.Context, store *db.Store, userID int64) ([]db.Tag, error) {
	rows, err := store.DB.QueryContext(ctx, `SELECT id, user_id, name, color, created_at FROM tags WHERE user_id = ? ORDER BY id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []db.Tag{}
	for rows.Next() {
		var t db.Tag
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
