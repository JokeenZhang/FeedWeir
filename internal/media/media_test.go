package media

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

func TestProxyImageBlocksSSRF(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	svc := NewService(store)

	for _, target := range []string{
		"http://127.0.0.1:8080/secret.png",
		"http://localhost/test.png",
		"http://192.168.1.10/a.jpg",
		"http://10.0.0.5/a.jpg",
		"http://169.254.169.254/latest/meta-data/",
		"file:///etc/passwd",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/media/proxy?url="+target, nil)
		rec := httptest.NewRecorder()
		svc.ProxyImage(rec, req, "")
		if rec.Code != http.StatusForbidden && rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400/403 SSRF block for %s, got %d", target, rec.Code)
		}
	}
}

func TestArchiveEntryMediaRewritesHTML(t *testing.T) {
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

	// Mock PNG server
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	res, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url) VALUES ('ImgFeed', 'https://example.com/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := res.LastInsertId()

	imgURL := srv.URL + "/cover.png"
	eRes, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(feed_id, guid, title, url, content_html, thumbnail_url)
		VALUES (?, 'img1', 'Image Post', ?, ?, ?)
	`, feedID, srv.URL+"/post", fmt.Sprintf(`<p>Hello <img src="%s" alt="pic"/></p>`, imgURL), imgURL)
	if err != nil {
		t.Fatal(err)
	}
	entryID, _ := eRes.LastInsertId()

	svc := NewService(store)
	n, err := svc.ArchiveEntryMedia(ctx, entryID, "", true)
	if err != nil || n < 1 {
		t.Fatalf("expected archived media >=1, got %d err=%v", n, err)
	}

	updated, err := store.GetEntry(ctx, entryID)
	if err != nil || !updated.IsMediaArchived {
		t.Fatalf("expected IsMediaArchived=true, got %+v err=%v", updated, err)
	}
	if !strings.Contains(updated.ContentHTML, "/api/media/asset/") || strings.Contains(updated.ContentHTML, srv.URL) {
		t.Fatalf("expected rewritten asset URL in content, got %s", updated.ContentHTML)
	}
	if !strings.HasPrefix(updated.ThumbnailURL, "/api/media/asset/") {
		t.Fatalf("expected rewritten thumbnail URL, got %s", updated.ThumbnailURL)
	}
}

func TestArchiveRejectsNonImageHTMLOrSVG(t *testing.T) {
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

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/xss.svg" {
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><script>alert(1)</script></html>`))
	}))
	defer srv.Close()

	res, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url) VALUES ('BadImg', 'https://example.com/rss')`)
	feedID, _ := res.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(feed_id, guid, title, url, content_html)
		VALUES (?, 'bad1', 'BadImg', ?, ?)
	`, feedID, srv.URL+"/post", fmt.Sprintf(`<img src="%s/xss.svg"/><img src="%s/evil.html"/>`, srv.URL, srv.URL))
	entryID, _ := eRes.LastInsertId()

	svc := NewService(store)
	n, err := svc.ArchiveEntryMedia(ctx, entryID, "", true)
	if err != nil || n != 0 {
		t.Fatalf("expected 0 archived files for svg/html, got n=%d err=%v", n, err)
	}
}

func TestArchiveEntryMediaAvoidsFulltextLostUpdate(t *testing.T) {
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

	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	var srv *httptest.Server
	var entryID int64
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Simulate concurrent fulltext write happening mid-download!
		_, _ = store.DB.ExecContext(ctx, `UPDATE entries SET fulltext_html = '<p>Concurrent Fulltext</p>', has_fulltext = 1 WHERE id = ?`, entryID)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	res, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url) VALUES ('RaceFeed', 'https://example.com/rss')`)
	feedID, _ := res.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(feed_id, guid, title, url, content_html)
		VALUES (?, 'race1', 'Race', ?, ?)
	`, feedID, srv.URL+"/post", fmt.Sprintf(`<img src="%s/a.png"/>`, srv.URL))
	entryID, _ = eRes.LastInsertId()

	svc := NewService(store)
	n, err := svc.ArchiveEntryMedia(ctx, entryID, "", true)
	if err != nil || n != 1 {
		t.Fatalf("expected 1 archived image, got n=%d err=%v", n, err)
	}

	updated, _ := store.GetEntry(ctx, entryID)
	if !updated.HasFulltext || updated.FulltextHTML != "<p>Concurrent Fulltext</p>" {
		t.Fatalf("lost update occurred on fulltext_html: %+v", updated)
	}
}

func TestHotlink403RetryWithoutRefererAndLazyDataSrcArchive(t *testing.T) {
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

	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		// Simulate WeChat-like CDN that returns 403 when Referer is set, 200 when Referer is empty
		if r.Header.Get("Referer") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	res, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url) VALUES ('WXFeed', 'https://example.com/rss')`)
	feedID, _ := res.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(feed_id, guid, title, url, content_html)
		VALUES (?, 'wx1', 'WeChatLazy', 'https://mp.weixin.qq.com/s/1', ?)
	`, feedID, fmt.Sprintf(`<img data-src="%s/wx.png"/>`, srv.URL))
	entryID, _ := eRes.LastInsertId()

	svc := NewService(store)
	n, err := svc.ArchiveEntryMedia(ctx, entryID, "", true)
	if err != nil || n != 1 || calls < 2 {
		t.Fatalf("expected 403->retry archive of lazy data-src image, n=%d calls=%d err=%v", n, calls, err)
	}
	updated, _ := store.GetEntry(ctx, entryID)
	if !strings.Contains(updated.ContentHTML, "/api/media/asset/") {
		t.Fatalf("expected lazy image archived and src rewritten, got %s", updated.ContentHTML)
	}
}

func TestArchiveSrcsetPictureSourcePosterAndProxyFallback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)

	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	var imgHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail.jpg" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		imgHits++
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	res, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url) VALUES ('SrcsetFeed', 'https://example.com/rss')`)
	feedID, _ := res.LastInsertId()
	rawHTML := fmt.Sprintf(`
		<picture>
			<source srcset="%s/pic.webp 1x, %s/fail.jpg 2x" type="image/webp">
			<img src="%s/main.png" srcset="%s/2x.png 2x, %s/fail.jpg 3x">
		</picture>
		<video poster="%s/poster.png" controls></video>
	`, srv.URL, srv.URL, srv.URL, srv.URL, srv.URL, srv.URL)
	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(feed_id, guid, title, url, content_html)
		VALUES (?, 'srcset1', 'RichMedia', 'https://example.com/post', ?)
	`, feedID, rawHTML)
	entryID, _ := eRes.LastInsertId()

	svc := NewService(store)
	n, err := svc.ArchiveEntryMediaWithFallback(ctx, entryID, "", "", true)
	if err != nil || n != 4 {
		t.Fatalf("expected 4 unique images localized (pic.webp, main.png, 2x.png, poster.png), got n=%d hits=%d err=%v", n, imgHits, err)
	}
	updated, _ := store.GetEntry(ctx, entryID)
	if strings.Contains(updated.ContentHTML, srv.URL) {
		t.Fatalf("expected all external URLs localized or failed fallbacks stripped, got: %s", updated.ContentHTML)
	}
	if !updated.IsMediaArchived || updated.IsMediaPinned {
		t.Fatalf("expected IsMediaArchived=true and IsMediaPinned=false for automatic archiving, got %+v", updated)
	}
}

func TestSignAndVerifyMediaPath(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	svc := NewService(store)
	signed, exp, err := svc.SignMediaPath(ctx, 42, "/api/media/proxy?url=https%3A%2F%2Fexample.com%2Fa.png&ref=https%3A%2F%2Fexample.com%2F", 0)
	if err != nil || exp <= time.Now().UTC().Unix() {
		t.Fatalf("sign proxy failed: %v exp=%d", err, exp)
	}

	req := httptest.NewRequest(http.MethodGet, signed, nil)
	uid, ok := svc.VerifyMediaRequest(ctx, req)
	if !ok || uid != 42 {
		t.Fatalf("expected valid signature for uid=42, got ok=%v uid=%d", ok, uid)
	}

	// Tampered target url must fail
	badReq := httptest.NewRequest(http.MethodGet, strings.Replace(signed, "a.png", "b.png", 1), nil)
	if _, ok := svc.VerifyMediaRequest(ctx, badReq); ok {
		t.Fatalf("expected tampered query param to fail verification")
	}

	// POST method must fail
	postReq := httptest.NewRequest(http.MethodPost, signed, nil)
	if _, ok := svc.VerifyMediaRequest(ctx, postReq); ok {
		t.Fatalf("expected POST method to fail verification")
	}

	// Expired signature must fail
	expiredSigned, _, err := svc.SignMediaPath(ctx, 42, "/api/media/proxy?url=https%3A%2F%2Fexample.com%2Fa.png", 1*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// Replace exp with 1 (definitely in the past); even if re-signed or un-resigned, test expired VerifyMediaRequest
	// Test genuine expired signature via internal computeMediaHMAC
	secret, err := store.GetOrCreateInternalSecret(ctx, mediaHMACSecretKey)
	if err != nil {
		t.Fatal(err)
	}
	pastExp := time.Now().UTC().Add(-10 * time.Second).Unix()
	pastSig := fmt.Sprintf("%x", computeMediaHMAC(secret, "/api/media/proxy", "url=https%3A%2F%2Fexample.com%2Fa.png", 42, pastExp))
	expURL := fmt.Sprintf("/api/media/proxy?url=https%%3A%%2F%%2Fexample.com%%2Fa.png&uid=42&exp=%d&sig=%s", pastExp, pastSig)
	_ = expiredSigned
	expReq := httptest.NewRequest(http.MethodGet, expURL, nil)
	if _, ok := svc.VerifyMediaRequest(ctx, expReq); ok {
		t.Fatalf("expected expired HMAC signature to fail verification")
	}
}
