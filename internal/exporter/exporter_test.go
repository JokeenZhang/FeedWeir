package exporter

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

func TestBuildArchiveZIP(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url, site_url) VALUES (1, 'Blog', 'https://example.com/rss', 'https://example.com')`)
	feedID, _ := fRes.LastInsertId()

	_, _ = store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, url, author, content_html, fulltext_html, has_fulltext, is_read_later, published_at)
		VALUES (1, ?, 'e1', '保存测试文章', 'https://example.com/post-1', 'Alice', '<p>summary</p>', '<h2>正文标题</h2><p>详细内容保留。</p>', 1, 1, ?)
	`, feedID, time.Now().UTC())

	var buf bytes.Buffer
	if err := BuildArchiveZIP(ctx, store, 1, &buf); err != nil {
		t.Fatalf("build archive zip: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}

	files := make(map[string]string)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(b)
	}

	if _, ok := files["subscriptions.opml"]; !ok {
		t.Fatalf("missing subscriptions.opml")
	}
	if _, ok := files["metadata.json"]; !ok {
		t.Fatalf("missing metadata.json")
	}
	if _, ok := files["README.txt"]; !ok {
		t.Fatalf("missing README.txt")
	}

	foundMD := false
	for name, content := range files {
		if strings.HasPrefix(name, "saved/") && strings.HasSuffix(name, ".md") {
			foundMD = true
			if !strings.Contains(content, "title: \"保存测试文章\"") || !strings.Contains(content, "详细内容保留") {
				t.Fatalf("unexpected markdown content in %s:\n%s", name, content)
			}
		}
	}
	if !foundMD {
		t.Fatalf("expected saved markdown file in zip")
	}
}

func TestMultiUserArchiveIsolationAndMediaOnlyProtected(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h1', 'admin'), (2, 'alice', 'h2', 'user')`)
	f1Res, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'AdminOnlyFeed', 'https://example.com/a.xml')`)
	f1ID, _ := f1Res.LastInsertId()
	f2Res, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (2, 'AliceFeed', 'https://example.com/b.xml')`)
	f2ID, _ := f2Res.LastInsertId()

	adminAssetRel := "aa/" + strings.Repeat("1", 64) + ".png"
	aliceAssetRel := "bb/" + strings.Repeat("2", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, "aa"), 0o755)
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, "bb"), 0o755)
	_ = os.WriteFile(filepath.Join(store.AssetsDir, adminAssetRel), []byte("admin-img"), 0o644)
	_ = os.WriteFile(filepath.Join(store.AssetsDir, aliceAssetRel), []byte("alice-img"), 0o644)

	_, _ = store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read_later, is_media_archived, published_at)
		VALUES (1, ?, 'a1', 'AdminSecretTitle', ?, 1, 1, ?)
	`, f1ID, `<img src="/api/media/asset/`+adminAssetRel+`">`, time.Now().UTC())

	// Alice entry ONLY has is_media_pinned = 1 (explicit permanent archive; not read_later, no fulltext, no tags)
	_, _ = store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read_later, has_fulltext, is_media_archived, is_media_pinned, published_at)
		VALUES (2, ?, 'b1', 'AliceMediaProtectedTitle', ?, 0, 0, 1, 1, ?)
	`, f2ID, `<p>Body with image <img src="/api/media/asset/`+aliceAssetRel+`"></p>`, time.Now().UTC())

	var buf bytes.Buffer
	if err := BuildArchiveZIP(ctx, store, 2, &buf); err != nil {
		t.Fatalf("build alice archive: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("open alice zip: %v", err)
	}

	files := make(map[string]string)
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(b)
	}

	if _, ok := files["assets/"+aliceAssetRel]; !ok {
		t.Fatalf("expected alice asset in zip")
	}
	if _, ok := files["assets/"+adminAssetRel]; ok {
		t.Fatalf("admin asset leaked into alice zip")
	}
	if strings.Contains(files["subscriptions.opml"], "AdminOnlyFeed") || strings.Contains(files["metadata.json"], "AdminSecretTitle") {
		t.Fatalf("admin data leaked into alice OPML/metadata")
	}
	foundMediaSavedMD := false
	for name, body := range files {
		if strings.HasPrefix(name, "saved/") && strings.Contains(body, "AliceMediaProtectedTitle") {
			foundMediaSavedMD = true
		}
	}
	if !foundMediaSavedMD {
		t.Fatalf("expected saved/*.md for media-archived-only protected entry")
	}
}

func TestAnnotationsAndSecretExclusionInExport(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)
	_ = store.SetUserSecret(ctx, 1, db.SecretWebDAVPassword, "never-export-secret-token")

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'NotesFeed', 'https://example.com/rss')`)
	feedID, _ := fRes.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read_later, is_media_pinned, published_at)
		VALUES (1, ?, 'ann-only', 'AnnotatedOnlyEntry', '<p>Line one.</p><p>Quote target here.</p>', 0, 0, ?)
	`, feedID, time.Now().UTC())
	entryID, _ := eRes.LastInsertId()

	if _, err := store.CreateEntryAnnotation(ctx, 1, entryID, db.EntryAnnotation{
		ViewMode:  "feed",
		QuoteText: "Quote target here.",
		Color:     "yellow",
		Note:      "Very insightful line",
	}); err != nil {
		t.Fatalf("CreateEntryAnnotation: %v", err)
	}

	var buf bytes.Buffer
	if err := BuildArchiveZIP(ctx, store, 1, &buf); err != nil {
		t.Fatalf("BuildArchiveZIP: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string)
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(b)
	}

	meta := files["metadata.json"]
	if !strings.Contains(meta, "Very insightful line") || !strings.Contains(meta, "Quote target here.") {
		t.Fatalf("expected annotations exported in metadata.json, got:\n%s", meta)
	}
	if strings.Contains(meta, "never-export-secret-token") || strings.Contains(meta, "webdav_password") {
		t.Fatalf("WebDAV secret password leaked into metadata.json")
	}

	foundAnnotatedMD := false
	for name, body := range files {
		if strings.HasPrefix(name, "saved/") && strings.Contains(body, "AnnotatedOnlyEntry") {
			foundAnnotatedMD = true
			if !strings.Contains(body, "## 划线与笔记") || !strings.Contains(body, "> Quote target here.") || !strings.Contains(body, "- 笔记：Very insightful line") {
				t.Fatalf("expected annotations section in saved markdown %s, got:\n%s", name, body)
			}
		}
	}
	if !foundAnnotatedMD {
		t.Fatalf("expected annotated-only entry exported as saved/*.md")
	}
}

func TestStreamingMultiBatchArchiveZIP(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)
	_ = store.SetUserSecret(ctx, 1, db.SecretWebDAVPassword, "secret-must-not-leak")
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'BatchFeed', 'https://example.com/rss')`)
	feedID, _ := fRes.LastInsertId()
	tagRes, _ := store.DB.ExecContext(ctx, `INSERT INTO tags(user_id, name, color) VALUES (1, 'Go', '#00ADD8')`)
	tagID, _ := tagRes.LastInsertId()

	assetRel := "ff/" + strings.Repeat("9", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, "ff"), 0o755)
	_ = os.WriteFile(filepath.Join(store.AssetsDir, assetRel), []byte("png-payload"), 0o644)

	const totalEntries = 135 // > exportEntryBatchSize (100) and > exportSavedBatchSize (50)
	baseTime := time.Now().UTC().Add(-time.Duration(totalEntries) * time.Minute)
	expectedSaved := 0
	for i := 0; i < totalEntries; i++ {
		pubAt := baseTime.Add(time.Duration(i) * time.Minute)
		isReadLater := 0
		if i%2 == 0 {
			isReadLater = 1
			expectedSaved++
		}
		htmlBody := fmt.Sprintf(`<p>Entry %d body</p>`, i)
		if i == totalEntries-1 {
			htmlBody += `<img src="/api/media/asset/` + assetRel + `">`
		}
		eRes, err := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read_later, published_at)
			VALUES (1, ?, ?, ?, ?, ?, ?)
		`, feedID, fmt.Sprintf("guid-%d", i), fmt.Sprintf("Batch Entry %d", i), htmlBody, isReadLater, pubAt)
		if err != nil {
			t.Fatal(err)
		}
		eid, _ := eRes.LastInsertId()
		if i == 1 {
			// Tagged-only entry (odd index, not read_later) also qualifies for saved/*.md
			_, _ = store.DB.ExecContext(ctx, `INSERT INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, eid, tagID)
			expectedSaved++
		}
	}

	var buf bytes.Buffer
	if err := BuildArchiveZIP(ctx, store, 1, &buf); err != nil {
		t.Fatalf("BuildArchiveZIP: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}

	files := make(map[string]string)
	savedCount := 0
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		files[f.Name] = string(b)
		if strings.HasPrefix(f.Name, "saved/") && strings.HasSuffix(f.Name, ".md") {
			savedCount++
		}
	}

	if savedCount != expectedSaved {
		t.Fatalf("expected %d saved markdown files, got %d", expectedSaved, savedCount)
	}
	if files["assets/"+assetRel] != "png-payload" {
		t.Fatalf("expected asset %s packaged cleanly", assetRel)
	}

	var parsed struct {
		App         string               `json:"app"`
		UserID      int64                `json:"user_id"`
		Feeds       []db.Feed            `json:"feeds"`
		Tags        []db.Tag             `json:"tags"`
		Settings    map[string]string    `json:"settings"`
		Entries     []db.Entry           `json:"entries"`
		Annotations []db.EntryAnnotation `json:"annotations"`
	}
	if err := json.Unmarshal([]byte(files["metadata.json"]), &parsed); err != nil {
		t.Fatalf("metadata.json invalid JSON: %v", err)
	}
	if parsed.UserID != 1 || len(parsed.Entries) != totalEntries {
		t.Fatalf("expected userID=1 and %d entries, got user=%d entries=%d", totalEntries, parsed.UserID, len(parsed.Entries))
	}
	if _, leaked := parsed.Settings["webdav_password"]; leaked {
		t.Fatalf("webdav_password leaked into settings")
	}
	// Verify descending published_at order across batch boundary.
	if parsed.Entries[0].Title != fmt.Sprintf("Batch Entry %d", totalEntries-1) || parsed.Entries[totalEntries-1].Title != "Batch Entry 0" {
		t.Fatalf("unexpected ordering: first=%q last=%q", parsed.Entries[0].Title, parsed.Entries[totalEntries-1].Title)
	}
	// Verify tagged entry across batch retains its tag.
	taggedEntry := parsed.Entries[totalEntries-2]
	if taggedEntry.Title != "Batch Entry 1" || len(taggedEntry.Tags) != 1 || taggedEntry.Tags[0].Name != "Go" {
		t.Fatalf("expected Batch Entry 1 to retain Go tag, got %+v", taggedEntry)
	}
	if !strings.Contains(files["README.txt"], fmt.Sprintf("文章总数: %d", totalEntries)) {
		t.Fatalf("README.txt missing expected entry count:\n%s", files["README.txt"])
	}
}

func TestArchiveAssetScopes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'ScopeFeed', 'https://example.com/scope.xml')`)
	feedID, _ := fRes.LastInsertId()

	protectedRel := "aa/" + strings.Repeat("1", 64) + ".png"
	unprotectedRel := "bb/" + strings.Repeat("2", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, "aa"), 0o755)
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, "bb"), 0o755)
	_ = os.WriteFile(filepath.Join(store.AssetsDir, protectedRel), []byte("prot"), 0o644)
	_ = os.WriteFile(filepath.Join(store.AssetsDir, unprotectedRel), []byte("unprot"), 0o644)

	now := time.Now().UTC()
	_, _ = store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read_later, is_media_archived, published_at)
		VALUES (1, ?, 'p1', 'Protected', ?, 1, 1, ?)
	`, feedID, `<img src="/api/media/asset/`+protectedRel+`">`, now)
	_, _ = store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read_later, is_media_archived, published_at)
		VALUES (1, ?, 'u1', 'Unprotected', ?, 0, 1, ?)
	`, feedID, `<img src="/api/media/asset/`+unprotectedRel+`">`, now.Add(-time.Minute))

	collectZipNames := func(scope AssetScope) map[string]bool {
		prep, pErr := PrepareArchiveWithOptions(ctx, store, 1, ArchiveOptions{AssetScope: scope})
		if pErr != nil {
			t.Fatalf("PrepareArchiveWithOptions(%s): %v", scope, pErr)
		}
		var buf bytes.Buffer
		if wErr := prep.WriteZIP(&buf); wErr != nil {
			t.Fatalf("WriteZIP(%s): %v", scope, wErr)
		}
		zr, zErr := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if zErr != nil {
			t.Fatal(zErr)
		}
		names := make(map[string]bool, len(zr.File))
		for _, f := range zr.File {
			names[f.Name] = true
		}
		return names
	}

	protNames := collectZipNames(AssetScopeProtected)
	if !protNames["assets/"+protectedRel] || protNames["assets/"+unprotectedRel] {
		t.Fatalf("protected scope should bundle only protected asset, got %+v", protNames)
	}
	noneNames := collectZipNames(AssetScopeNone)
	if noneNames["assets/"+protectedRel] || noneNames["assets/"+unprotectedRel] {
		t.Fatalf("none scope should bundle no assets, got %+v", noneNames)
	}
	allNames := collectZipNames(AssetScopeAll)
	if !allNames["assets/"+protectedRel] || !allNames["assets/"+unprotectedRel] {
		t.Fatalf("all scope should bundle both assets, got %+v", allNames)
	}
}
