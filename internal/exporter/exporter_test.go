package exporter

import (
	"archive/zip"
	"bytes"
	"context"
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
