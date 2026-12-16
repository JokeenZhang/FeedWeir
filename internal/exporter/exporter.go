package exporter

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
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

var unsafeFilenameChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)

type archiveMetadataHeader struct {
	ExportedAt  string               `json:"exported_at"`
	App         string               `json:"app"`
	UserID      int64                `json:"user_id"`
	Folders     []db.Folder          `json:"folders"`
	Feeds       []db.Feed            `json:"feeds"`
	Tags        []db.Tag             `json:"tags"`
	Settings    map[string]string    `json:"settings"`
	Entries     []db.Entry           `json:"entries"`
	Annotations []db.EntryAnnotation `json:"annotations"`
}

// PreparedArchive holds all validated user-scoped snapshot data ready to stream into a ZIP writer.
type PreparedArchive struct {
	OPMLBytes []byte
	Meta      archiveMetadataHeader
	AssetsDir string
	AssetList []string
}

// PrepareArchive queries and validates all export data owned by userID before any HTTP headers are written.
func PrepareArchive(ctx context.Context, store *db.Store, userID int64) (*PreparedArchive, error) {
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
	delete(settings, "webdav_password")
	entries, err := store.ListAllEntriesForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	annotations, err := store.ListAllAnnotationsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	// Only package offline assets actually referenced by this user's entries to prevent cross-user leakage.
	seenAssets := make(map[string]bool)
	var assetList []string
	collectAssets := func(e db.Entry) {
		for _, m := range db.ExtractAssetRelPaths(e.ContentHTML, e.FulltextHTML, e.ThumbnailURL) {
			rel := filepath.FromSlash(m)
			if !seenAssets[rel] {
				full := filepath.Join(store.AssetsDir, rel)
				if info, statErr := os.Stat(full); statErr == nil && !info.IsDir() {
					seenAssets[rel] = true
					assetList = append(assetList, rel)
				}
			}
		}
	}
	for _, e := range entries {
		collectAssets(e)
	}

	return &PreparedArchive{
		OPMLBytes: opmlBytes,
		Meta: archiveMetadataHeader{
			ExportedAt:  time.Now().UTC().Format(time.RFC3339),
			App:         "FeedWeir (讯堰)",
			UserID:      userID,
			Folders:     folders,
			Feeds:       feeds,
			Tags:        tags,
			Settings:    settings,
			Entries:     entries,
			Annotations: annotations,
		},
		AssetsDir: store.AssetsDir,
		AssetList: assetList,
	}, nil
}

// WriteZIP writes a PreparedArchive to w.
func (p *PreparedArchive) WriteZIP(w io.Writer) error {
	zw := zip.NewWriter(w)

	if err := writeZipFile(zw, "subscriptions.opml", p.OPMLBytes); err != nil {
		_ = zw.Close()
		return err
	}

	metaFile, err := zw.Create("metadata.json")
	if err != nil {
		_ = zw.Close()
		return err
	}
	enc := json.NewEncoder(metaFile)
	enc.SetIndent("", "  ")
	if err := enc.Encode(p.Meta); err != nil {
		_ = zw.Close()
		return err
	}

	annByEntry := make(map[int64][]db.EntryAnnotation)
	for _, a := range p.Meta.Annotations {
		annByEntry[a.EntryID] = append(annByEntry[a.EntryID], a)
	}

	exportedMarkdownCount := 0
	for _, e := range p.Meta.Entries {
		entryAnns := annByEntry[e.ID]
		if !e.IsReadLater && !e.IsMediaPinned && len(e.Tags) == 0 && len(entryAnns) == 0 {
			continue
		}
		md := renderEntryMarkdown(e, entryAnns)
		datePrefix := e.PublishedAt.Format("2006-01-02")
		safeTitle := sanitizeFilename(e.Title)
		if safeTitle == "" {
			safeTitle = "untitled"
		}
		name := fmt.Sprintf("saved/%s-%s-%d.md", datePrefix, safeTitle, e.ID)
		if err := writeZipFile(zw, name, []byte(md)); err != nil {
			_ = zw.Close()
			return err
		}
		exportedMarkdownCount++
	}

	for _, rel := range p.AssetList {
		fullPath := filepath.Join(p.AssetsDir, rel)
		zipPath := filepath.ToSlash(filepath.Join("assets", rel))
		if err := copyFileToZip(zw, zipPath, fullPath); err != nil {
			_ = zw.Close()
			return err
		}
	}

	readme := fmt.Sprintf(
		"讯堰 (FeedWeir) 个人全量便携归档\n导出时间 (UTC): %s\n订阅源数量: %d\n文章总数: %d\n已保存 Markdown 篇数 (稍后阅读/带标签/永久离线归档): %d\n离线图片文件数: %d\n\n文件说明:\n- subscriptions.opml: 标准 OPML 2.0 订阅文件，可导入任何 RSS 阅读器\n- metadata.json: 个人订阅、文件夹、标签、配置与文章结构化 JSON 数据\n- saved/*.md: 珍藏文章的独立 Markdown 副本（含 YAML Frontmatter），可直接由 Obsidian / 思源笔记打开\n- assets/*: 本地离线归档的图片附件，与 saved/*.md 相对路径自动关联\n",
		p.Meta.ExportedAt, len(p.Meta.Feeds), len(p.Meta.Entries), exportedMarkdownCount, len(p.AssetList),
	)
	if err := writeZipFile(zw, "README.txt", []byte(readme)); err != nil {
		_ = zw.Close()
		return err
	}

	return zw.Close()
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
			if note := strings.TrimSpace(a.Note); note != "" {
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
		       auto_fulltext, use_proxy, default_view, is_pinned, refresh_interval_min,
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
			&autoFT, &useProxy, &f.DefaultView, &isPinned, &f.RefreshIntervalMin,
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
		f.IsPinned = isPinned != 0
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
