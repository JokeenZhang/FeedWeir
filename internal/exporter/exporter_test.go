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

func TestRenderEntryMarkdownZipRelativeRegression(t *testing.T) {
	pub := time.Date(2026, 12, 20, 8, 30, 0, 0, time.UTC)
	commentTime := time.Date(2026, 12, 21, 9, 15, 0, 0, time.UTC)
	e := db.Entry{
		ID:           42,
		Title:        "ZIP Regression Entry",
		FeedTitle:    "Legacy Feed",
		Author:       "Bob",
		URL:          "https://example.com/legacy",
		PublishedAt:  pub,
		IsReadLater:  true,
		HasFulltext:  false,
		ContentHTML:  `<p>Hello <img src="/api/media/asset/aa/img.png" alt="pic"></p>`,
		Summary:      "fallback",
		Tags:         []db.Tag{{Name: "Go"}},
	}
	anns := []db.EntryAnnotation{
		{
			ViewMode:  "feed",
			QuoteText: "Legacy quote",
			Comments: []db.AnnotationComment{
				{Content: "First note", CreatedAt: commentTime},
				{Content: "Second note", CreatedAt: commentTime.Add(time.Minute)},
			},
		},
	}

	got := RenderEntryMarkdown(e, anns, MarkdownOptions{
		AssetMode: AssetModeZipRelative,
		Mode:      MarkdownModeFull,
		UseUTC:    false,
	})
	wantLegacy := renderEntryMarkdownZipLegacy(e, anns)
	if got != wantLegacy {
		t.Fatalf("zip_relative output regressed:\nGOT:\n%s\nWANT:\n%s", got, wantLegacy)
	}
	if !strings.Contains(got, "../assets/aa/img.png") {
		t.Fatalf("expected ../assets/aa/img.png rewrite in zip_relative mode, got:\n%s", got)
	}
	if !strings.Contains(got, commentTime.Local().Format("2006-01-02 15:04")) {
		t.Fatalf("expected legacy .Local() timestamp format in zip_relative mode, got:\n%s", got)
	}
}

func TestRenderEntryMarkdownPortableStripAndSafety(t *testing.T) {
	pub := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	e := db.Entry{
		ID:        9,
		Title:     "Line1\nLine2 \"quoted\"\x00\u202E",
		FeedTitle: "Feed: \"Alpha\"\nBeta",
		Author:    "Alice\tSmith",
		URL:       "https://example.com/post_(1)[2]",
		PublishedAt: pub,
		ContentHTML: strings.Join([]string{
			`<p>Local img: <img src="/api/media/asset/%E4%B8%AD%E6%96%87/pic.png" alt="流程图" srcset="/api/media/proxy?url=https://evil.example/a.png 2x"></p>`,
			`<p>Proxy img: <img src="/api/media/proxy?url=https://example.com/b.png"></p>`,
			`<p>Signed img: <img src="https://cdn.example.com/a.png?uid=1&amp;exp=999&amp;sig=deadbeef" alt="签名图"></p>`,
			`<p>Signed upper img: <img src="https://cdn.example.com/b.png?UID=1&amp;EXP=999" alt="大写签名"></p>`,
			`<p>Signed SIG img: <img src="https://cdn.example.com/c.png?SIG=deadbeef" alt="大写SIG"></p>`,
			`<p>Double encoded: <img src="%252fapi%252fmedia%252fasset%252faa%252fpic.png" alt="双重编码"></p>`,
			`<p>Private img: <img src="http://192.168.1.10/x.png"></p>`,
			`<p>Localhost img: <img src="http://nas.local:8080/y.png"></p>`,
			`<p>Bad schemes: <img src="data:image/png;base64,AAA"><a href="javascript:alert(1)">js</a><a href="feedweir-media://abc">fm</a><a href="/relative/path">rel</a></p>`,
			`<p>Public img: <img src="https://images.example.com/ok.png" alt="公网图"></p>`,
			`<video poster="/api/media/asset/aa/poster.jpg" src="http://127.0.0.1/v.mp4"></video>`,
			`<pre><code>const u = "/api/media/asset/keep-in-code.png";</code></pre>`,
			`<p>Inline code: <code>http://127.0.0.1:8080/keep</code> and plain http://10.0.0.5/drop</p>`,
		}, "\n"),
		Tags: []db.Tag{{Name: "Tag\n\"One\""}},
	}
	anns := []db.EntryAnnotation{
		{
			ViewMode:  "fulltext",
			QuoteText: "Ref [[entry:7|目标文章]] and http://127.0.0.1/secret",
			Note:      "First line\nSecond line with [[entry:8|]]\n\nFourth line",
		},
	}

	md := RenderEntryMarkdown(e, anns, MarkdownOptions{
		AssetMode: AssetModePortableStrip,
		Mode:      MarkdownModeFull,
		UseUTC:    true,
	})

	// YAML 1.2 escaping & single-line folding checks.
	if !strings.Contains(md, `title: "Line1 Line2 \"quoted\""`) {
		t.Fatalf("expected escaped single-line title in frontmatter:\n%s", md)
	}
	if !strings.Contains(md, `# Line1 Line2 "quoted"`) {
		t.Fatalf("expected single-line H1 title:\n%s", md)
	}
	if !strings.Contains(md, "https://example.com/post_%281%29%5B2%5D") {
		t.Fatalf("expected Markdown-safe encoded external URL:\n%s", md)
	}

	// Stripped disallowed media and links.
	for _, forbidden := range []string{
		"/api/media/asset/%E4%B8%AD%E6%96%87/pic.png",
		"/api/media/proxy",
		"sig=deadbeef",
		"UID=1",
		"SIG=deadbeef",
		"%252fapi%252fmedia%252fasset",
		"192.168.1.10",
		"nas.local",
		"data:image/png",
		"javascript:alert",
		"feedweir-media://",
		"(/relative/path)",
		"poster.jpg",
		"http://10.0.0.5/drop",
		"http://127.0.0.1/secret",
	} {
		if strings.Contains(md, forbidden) {
			t.Fatalf("portable export leaked forbidden string %q:\n%s", forbidden, md)
		}
	}

	// Preserved placeholders, public images, and code blocks.
	for _, want := range []string{
		"[图片：流程图]",
		"[图片：签名图]",
		"[图片：大写签名]",
		"[图片：大写SIG]",
		"[图片：双重编码]",
		"[图片：离线图片，见原文或便携归档 .zip]",
		"https://images.example.com/ok.png",
		`const u = "/api/media/asset/keep-in-code.png";`,
		"`http://127.0.0.1:8080/keep`",
		"[提取全文]",
		"「目标文章」",
		"「文章 #8」",
		"- 笔记：First line\n  Second line with 「文章 #8」\n  \n  Fourth line",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("portable export missing expected substring %q:\n%s", want, md)
		}
	}

	// Verify e.Summary fallback also strips disallowed URLs (including schemaless data:/javascript:) when HTML body is empty.
	summaryOnly := RenderEntryMarkdown(db.Entry{
		Title:       "Summary Fallback",
		ContentHTML: "",
		Summary:     "Read at http://192.168.0.2/admin and data:image/png;base64,AAA and javascript:alert(1) and https://example.com/ok",
	}, nil, MarkdownOptions{
		AssetMode: AssetModePortableStrip,
		Mode:      MarkdownModeFull,
		UseUTC:    true,
	})
	if strings.Contains(summaryOnly, "192.168.0.2") || strings.Contains(summaryOnly, "data:image/png") || strings.Contains(summaryOnly, "javascript:alert") || !strings.Contains(summaryOnly, "[已省略站内/私网链接]") {
		t.Fatalf("expected summary fallback URL stripping, got:\n%s", summaryOnly)
	}
	if !strings.Contains(summaryOnly, "https://example.com/ok") {
		t.Fatalf("expected public URL kept in summary fallback, got:\n%s", summaryOnly)
	}

	// Mention helper single-line + empty fallback + control char fold check.
	if got := db.FormatEntryMentionsReadable("A [[entry:12|第一行\t第二行]] B [[entry:13|   ]]"); got != "A 「第一行 第二行」 B 「文章 #13」" {
		t.Fatalf("unexpected FormatEntryMentionsReadable output: %q", got)
	}
	// Multi-line malformed mention must not be matched across lines.
	if raw := "A [[entry:14|跨行\n文本]]"; db.FormatEntryMentionsReadable(raw) != raw {
		t.Fatalf("expected multi-line mention left intact, got %q", db.FormatEntryMentionsReadable(raw))
	}
}

func TestRenderEntryMarkdownHighlightsAndEmptyState(t *testing.T) {
	e := db.Entry{
		Title:       "Highlight Target",
		FeedTitle:   "Deep Feed",
		URL:         "https://example.com/deep",
		ContentHTML: "<p>Should not appear in highlights mode.</p>",
	}

	emptyMD := RenderEntryMarkdown(e, nil, MarkdownOptions{
		AssetMode: AssetModePortableStrip,
		Mode:      MarkdownModeHighlights,
		UseUTC:    true,
	})
	if !strings.Contains(emptyMD, "> 暂无划线或笔记") || strings.Contains(emptyMD, "Should not appear") {
		t.Fatalf("unexpected empty highlights markdown:\n%s", emptyMD)
	}

	anns := []db.EntryAnnotation{
		{ViewMode: "feed", QuoteText: "RSS quote", Note: "RSS note"},
		{ViewMode: "fulltext", QuoteText: "Fulltext quote", Note: "Fulltext note"},
	}
	md := RenderEntryMarkdown(e, anns, MarkdownOptions{
		AssetMode: AssetModePortableStrip,
		Mode:      MarkdownModeHighlights,
		UseUTC:    true,
	})
	if strings.Contains(md, "Should not appear") {
		t.Fatalf("highlights mode leaked article body:\n%s", md)
	}
	if !strings.Contains(md, "[RSS原文]") || !strings.Contains(md, "[提取全文]") {
		t.Fatalf("highlights mode missing view badges:\n%s", md)
	}
}

func TestRenderAnnotationsDigestMarkdown(t *testing.T) {
	t1 := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 21, 2, 0, 0, 0, time.UTC)
	items := []db.EntryAnnotationItem{
		{
			EntryTitle: "Older Entry",
			FeedTitle:  "Feed A",
			EntryURL:   "https://example.com/old",
			EntryAnnotation: db.EntryAnnotation{
				EntryID:   1,
				ViewMode:  "feed",
				QuoteText: "old quote",
				UpdatedAt: t1,
			},
		},
		{
			EntryTitle: "Newer Entry",
			FeedTitle:  "Feed B",
			EntryURL:   "http://10.0.0.1/private",
			EntryAnnotation: db.EntryAnnotation{
				EntryID:   2,
				ViewMode:  "fulltext",
				QuoteText: "new quote",
				UpdatedAt: t2,
			},
		},
	}

	md := RenderAnnotationsDigestMarkdown(items, "", true, 2000)
	idxNew := strings.Index(md, "## Newer Entry")
	idxOld := strings.Index(md, "## Older Entry")
	if idxNew < 0 || idxOld < 0 || idxNew > idxOld {
		t.Fatalf("expected Newer Entry ordered before Older Entry:\n%s", md)
	}
	if strings.Contains(md, "10.0.0.1") {
		t.Fatalf("private URL leaked into annotations digest:\n%s", md)
	}
	if !strings.Contains(md, "truncated: true") || !strings.Contains(md, "最多 2000 条") {
		t.Fatalf("missing truncation notice in annotations digest:\n%s", md)
	}
}

func TestSanitizeDownloadFilenameAndDisposition(t *testing.T) {
	if got := SanitizeDownloadFilename("CON", "fallback"); got != "_CON.md" {
		t.Fatalf("expected Windows reserved name prefixed, got %q", got)
	}
	if got := SanitizeDownloadFilename("a/b\\c:d*e?\u202Etxt", "fallback"); got != "a_b_c_d_e_txt.md" {
		t.Fatalf("unexpected sanitized filename: %q", got)
	}
	disp := FormatAttachmentDisposition("feedweir-entry-7.md", "中文 标题/测试")
	if !strings.Contains(disp, `filename="feedweir-entry-7.md"`) || !strings.Contains(disp, `filename*=UTF-8''`) {
		t.Fatalf("expected dual filename and filename* in Content-Disposition, got %q", disp)
	}
	if strings.Contains(disp, "\u202E") {
		t.Fatalf("unexpected bidi char in Content-Disposition: %q", disp)
	}
}
