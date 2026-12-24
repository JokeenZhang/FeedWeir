package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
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

func TestAssetURLCacheHitAnd304Revalidation(t *testing.T) {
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

	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x01, 0x02}
	pngBytesV2 := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x01, 0x99}
	var netHits, cond304Hits int
	serveV2NoETag := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		netHits++
		if serveV2NoETag {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytesV2)
			return
		}
		if r.Header.Get("If-None-Match") == `"v1-etag"` {
			cond304Hits++
			// Deliberately omit ETag on 304 to verify preserved validator
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("ETag", `"v1-etag"`)
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'ImgCache', 'https://example.com/rss')`)
	feedID, _ := fRes.LastInsertId()
	imgURL := srv.URL + "/shared.png"
	eRes1, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'c1', 'C1', ?)`,
		feedID, fmt.Sprintf(`<img src="%s">`, imgURL))
	eID1, _ := eRes1.LastInsertId()
	eRes2, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'c2', 'C2', ?)`,
		feedID, fmt.Sprintf(`<img src="%s">`, imgURL))
	eID2, _ := eRes2.LastInsertId()
	eRes3, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'c3', 'C3', ?)`,
		feedID, fmt.Sprintf(`<img src="%s">`, imgURL))
	eID3, _ := eRes3.LastInsertId()

	svc := NewService(store)
	// 1. First entry hits origin once and populates asset_url_cache
	n1, err := svc.ArchiveEntryMedia(ctx, eID1, "", true)
	if err != nil || n1 != 1 || netHits != 1 {
		t.Fatalf("expected 1 download + 1 hit, got n=%d hits=%d err=%v", n1, netHits, err)
	}
	// 2. Second entry within 7d TTL reuses cached asset with 0 HTTP hits
	n2, err := svc.ArchiveEntryMedia(ctx, eID2, "", true)
	if err != nil || n2 != 1 || netHits != 1 {
		t.Fatalf("expected cache hit with netHits remaining 1, got n=%d hits=%d err=%v", n2, netHits, err)
	}

	// 3. Age cache record past 7d TTL -> third entry sends If-None-Match and handles 304
	oldVerified := time.Now().UTC().Add(-10 * 24 * time.Hour)
	_, _ = store.DB.ExecContext(ctx, `UPDATE asset_url_cache SET verified_at = ? WHERE source_url = ?`, oldVerified, imgURL)
	n3, err := svc.ArchiveEntryMedia(ctx, eID3, "", true)
	if err != nil || n3 != 1 || netHits != 2 || cond304Hits != 1 {
		t.Fatalf("expected conditional 304 revalidation, got n=%d hits=%d 304s=%d err=%v", n3, netHits, cond304Hits, err)
	}
	if after304, _ := store.GetAssetURLCache(ctx, imgURL); after304 == nil || after304.ETag != `"v1-etag"` {
		t.Fatalf("expected 304 without ETag header to preserve existing v1 ETag, got %+v", after304)
	}

	// 4. Deleting asset file invalidates cache row and forces fresh download
	cached, err := store.GetAssetURLCache(ctx, imgURL)
	if err != nil || cached == nil {
		t.Fatalf("expected cache row present: %v", err)
	}
	rel := strings.TrimPrefix(cached.AssetPath, "/api/media/asset/")
	_ = os.Remove(filepath.Join(store.AssetsDir, filepath.FromSlash(rel)))
	eRes4, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'c4', 'C4', ?)`,
		feedID, fmt.Sprintf(`<img src="%s">`, imgURL))
	eID4, _ := eRes4.LastInsertId()
	n4, err := svc.ArchiveEntryMedia(ctx, eID4, "", true)
	if err != nil || n4 != 1 || netHits != 3 {
		t.Fatalf("expected re-download after missing file, got n=%d hits=%d err=%v", n4, netHits, err)
	}

	// Verify 200 with changed bytes & empty ETag clears old ETag
	if afterRefetch, _ := store.GetAssetURLCache(ctx, imgURL); afterRefetch == nil || afterRefetch.ETag != `"v1-etag"` {
		t.Fatalf("expected v1 ETag after re-fetch, got %+v", afterRefetch)
	}
	serveV2NoETag = true
	_, _ = store.DB.ExecContext(ctx, `UPDATE asset_url_cache SET verified_at = ? WHERE source_url = ?`, oldVerified, imgURL)
	eRes5, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'c5', 'C5', ?)`,
		feedID, fmt.Sprintf(`<img src="%s">`, imgURL))
	eID5, _ := eRes5.LastInsertId()
	n5, err := svc.ArchiveEntryMedia(ctx, eID5, "", true)
	if err != nil || n5 != 1 {
		t.Fatalf("expected 200 content change re-download: n=%d err=%v", n5, err)
	}
	if afterV2, _ := store.GetAssetURLCache(ctx, imgURL); afterV2 == nil || afterV2.ETag != "" || afterV2.AssetPath == cached.AssetPath {
		t.Fatalf("expected old ETag cleared when 200 returned different asset without ETag, got %+v (old path=%s)", afterV2, cached.AssetPath)
	}
}

func TestPerFeedAssetArchiveAndUnicodeSignedURL(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'hash', 'admin')`)

	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x01, 0x02}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, '中文测试 / Feed', 'https://example.com/cn.xml')`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()
	expectedDir := db.BuildFeedAssetDir(feedID, "中文测试 / Feed")

	eRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'cn1', 'CN', ?)`,
		feedID, fmt.Sprintf(`<img src="%s/pic.png">`, srv.URL))
	entryID, _ := eRes.LastInsertId()

	svc := NewService(store)
	archived, err := svc.ArchiveEntryMedia(ctx, entryID, "", true)
	if err != nil || archived != 1 {
		t.Fatalf("ArchiveEntryMedia failed: n=%d err=%v", archived, err)
	}

	var savedHTML string
	if err := store.DB.QueryRowContext(ctx, `SELECT content_html FROM entries WHERE id = ?`, entryID).Scan(&savedHTML); err != nil {
		t.Fatal(err)
	}
	expectedPrefix := "/api/media/asset/" + expectedDir + "/"
	if !strings.Contains(savedHTML, expectedPrefix) {
		t.Fatalf("expected archived HTML to reference %q, got %q", expectedPrefix, savedHTML)
	}

	// Verify file exists on disk under readable feed dir
	relPaths := db.ExtractAssetRelPaths(savedHTML)
	if len(relPaths) != 1 || !strings.HasPrefix(relPaths[0], expectedDir+"/") {
		t.Fatalf("expected extracted asset rel path under %q, got %+v", expectedDir, relPaths)
	}
	if _, err := os.Stat(filepath.Join(store.AssetsDir, filepath.FromSlash(relPaths[0]))); err != nil {
		t.Fatalf("expected archived file on disk: %v", err)
	}

	// SignMediaPath & VerifyMediaRequest round-trip with Unicode Chinese directory path
	rawAssetPath := "/api/media/asset/" + relPaths[0]
	signed, _, err := svc.SignMediaPath(ctx, 1, rawAssetPath, time.Hour)
	if err != nil {
		t.Fatalf("SignMediaPath: %v", err)
	}
	if !strings.Contains(signed, "%E4%B8%AD%E6%96%87") {
		t.Fatalf("expected EscapedPath for Unicode directory, got %q", signed)
	}
	req := httptest.NewRequest(http.MethodGet, signed, nil)
	uid, ok := svc.VerifyMediaRequest(ctx, req)
	if !ok || uid != 1 {
		t.Fatalf("expected VerifyMediaRequest to succeed for Unicode signed path %q (parsed Path=%q), got uid=%d ok=%v", signed, req.URL.Path, uid, ok)
	}
}

func makeTestPNG(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	var state uint32 = 0x12345678
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(state), G: uint8(state >> 8), B: uint8(state >> 16), A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func makeTestAnimatedGIF(w, h, frames int) []byte {
	pal := color.Palette{
		color.Black,
		color.White,
		color.RGBA{R: 220, G: 40, B: 40, A: 255},
		color.RGBA{R: 40, G: 180, B: 140, A: 255},
		color.RGBA{R: 40, G: 90, B: 210, A: 255},
		color.RGBA{R: 230, G: 190, B: 40, A: 255},
	}
	g := &gif.GIF{}
	var state uint32 = 0xCAFEBABE
	for f := 0; f < frames; f++ {
		img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				state ^= state << 13
				state ^= state >> 17
				state ^= state << 5
				img.SetColorIndex(x, y, uint8(state%uint32(len(pal))))
			}
		}
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, 5)
	}
	var buf bytes.Buffer
	_ = gif.EncodeAll(&buf, g)
	return buf.Bytes()
}

func TestThumbnailDownsamplingServeAssetAndProxy(t *testing.T) {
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

	// 1. Large PNG asset: ?thumb=1 scales down to width <= 240 and leaves non-thumb intact.
	largePNG := makeTestPNG(800, 600)
	feedSub := "feed-11_TestFeed"
	assetName := strings.Repeat("a", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, feedSub), 0o755)
	if err := os.WriteFile(filepath.Join(store.AssetsDir, feedSub, assetName), largePNG, 0o644); err != nil {
		t.Fatal(err)
	}

	reqFull := httptest.NewRequest(http.MethodGet, "/api/media/asset/"+feedSub+"/"+assetName, nil)
	recFull := httptest.NewRecorder()
	svc.ServeAsset(recFull, reqFull, feedSub, assetName)
	if recFull.Code != http.StatusOK || recFull.Body.Len() != len(largePNG) {
		t.Fatalf("expected untouched full asset (%d bytes), got code=%d len=%d", len(largePNG), recFull.Code, recFull.Body.Len())
	}

	reqThumb := httptest.NewRequest(http.MethodGet, "/api/media/asset/"+feedSub+"/"+assetName+"?thumb=1", nil)
	recThumb := httptest.NewRecorder()
	svc.ServeAsset(recThumb, reqThumb, feedSub, assetName)
	if recThumb.Code != http.StatusOK {
		t.Fatalf("expected 200 on asset thumb, got %d", recThumb.Code)
	}
	cfg, _, decErr := image.DecodeConfig(bytes.NewReader(recThumb.Body.Bytes()))
	if decErr != nil {
		t.Fatalf("decode asset thumb: %v", decErr)
	}
	if cfg.Width != thumbMaxWidth || recThumb.Body.Len() >= len(largePNG) {
		t.Fatalf("expected resized asset thumb w=%d smaller than %d, got w=%d len=%d", thumbMaxWidth, len(largePNG), cfg.Width, recThumb.Body.Len())
	}

	// 2. ProxyImage?thumb=1 with custom http handler on buildThumbnail + thumbLRU path + ServeAsset GIF path
	animGIF := makeTestAnimatedGIF(480, 320, 6)
	gifThumb, gifThumbCT, ok := buildThumbnail(animGIF, "image/gif", thumbMaxWidth)
	if !ok || gifThumbCT != "image/jpeg" {
		t.Fatalf("expected buildThumbnail GIF->JPEG, got ok=%v ct=%s", ok, gifThumbCT)
	}
	gifCfg, gifFmt, err := image.DecodeConfig(bytes.NewReader(gifThumb))
	if err != nil || gifFmt != "jpeg" || gifCfg.Width != thumbMaxWidth {
		t.Fatalf("unexpected GIF thumb output: fmt=%s cfg=%+v err=%v", gifFmt, gifCfg, err)
	}
	if len(gifThumb) >= len(animGIF) {
		t.Fatalf("expected GIF thumb (%d) smaller than animated GIF (%d)", len(gifThumb), len(animGIF))
	}

	// Verify ServeAsset serves GIF ?thumb=1 and caches it in thumbCache (second request still succeeds even if file removed)
	gifAssetName := strings.Repeat("b", 64) + ".gif"
	gifAssetFile := filepath.Join(store.AssetsDir, feedSub, gifAssetName)
	if err := os.WriteFile(gifAssetFile, animGIF, 0o644); err != nil {
		t.Fatal(err)
	}
	reqGif := httptest.NewRequest(http.MethodGet, "/api/media/asset/"+feedSub+"/"+gifAssetName+"?thumb=1", nil)
	recGif := httptest.NewRecorder()
	svc.ServeAsset(recGif, reqGif, feedSub, gifAssetName)
	if recGif.Code != http.StatusOK || recGif.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("expected GIF thumb converted to image/jpeg, got code=%d ct=%s", recGif.Code, recGif.Header().Get("Content-Type"))
	}
	_ = os.Remove(gifAssetFile)
	recGif2 := httptest.NewRecorder()
	svc.ServeAsset(recGif2, reqGif, feedSub, gifAssetName)
	if recGif2.Code != http.StatusOK || recGif2.Body.Len() != recGif.Body.Len() {
		t.Fatalf("expected second GIF thumb request to hit in-memory LRU cache, got code=%d len=%d", recGif2.Code, recGif2.Body.Len())
	}

	// 3. ProxyImage?thumb=1 caches key in thumbCache and returns cached thumb without re-hitting upstream
	var proxyHits int
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits++
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(largePNG)
	}))
	defer proxySrv.Close()
	svc.thumbCache.Set("proxy:https://example.com/cached.png", gifThumb, "image/jpeg")
	reqCachedProxy := httptest.NewRequest(http.MethodGet, "/api/media/proxy?url=https%3A%2F%2Fexample.com%2Fcached.png&thumb=1", nil)
	recCachedProxy := httptest.NewRecorder()
	svc.ProxyImage(recCachedProxy, reqCachedProxy, "")
	if recCachedProxy.Code != http.StatusOK || recCachedProxy.Header().Get("Content-Type") != "image/jpeg" || recCachedProxy.Body.Len() != len(gifThumb) || proxyHits != 0 {
		t.Fatalf("expected ProxyImage?thumb=1 cache hit, got code=%d ct=%s len=%d hits=%d", recCachedProxy.Code, recCachedProxy.Header().Get("Content-Type"), recCachedProxy.Body.Len(), proxyHits)
	}
}

func TestThumbnailSingleFlightConcurrencyLimitAndCacheBudget(t *testing.T) {
	svc := NewService(nil)
	largePNG := makeTestPNG(640, 480)

	// 1. Same-key concurrent requests deduplicate into a single decode.
	var sameKeyLoads atomic.Int32
	gate := make(chan struct{})
	const callers = 12
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, ct, ok := svc.getOrBuildThumbnail(context.Background(), "same-key", func() ([]byte, string, bool) {
				sameKeyLoads.Add(1)
				<-gate
				return largePNG, "image/png", true
			})
			if !ok || ct == "" || len(b) == 0 {
				errs <- fmt.Errorf("unexpected thumb failure ok=%v ct=%q len=%d", ok, ct, len(b))
			}
		}()
	}
	// Give goroutines a moment to coalesce on same-key before releasing.
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if sameKeyLoads.Load() != 1 {
		t.Fatalf("expected single-flight to invoke loader once for same key, got %d", sameKeyLoads.Load())
	}

	// 2. Distinct keys respect thumbDecodeConcurrency semaphore bound.
	var active atomic.Int32
	var maxActive atomic.Int32
	const distinctKeys = 10
	wg = sync.WaitGroup{}
	for i := 0; i < distinctKeys; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := fmt.Sprintf("distinct-%d", idx)
			_, _, ok := svc.getOrBuildThumbnail(context.Background(), key, func() ([]byte, string, bool) {
				cur := active.Add(1)
				for {
					prev := maxActive.Load()
					if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
						break
					}
				}
				time.Sleep(25 * time.Millisecond)
				active.Add(-1)
				return largePNG, "image/png", true
			})
			if !ok {
				t.Errorf("expected distinct key %d thumb success", idx)
			}
		}(i)
	}
	wg.Wait()
	if maxActive.Load() > thumbDecodeConcurrency {
		t.Fatalf("expected concurrent decodes <= %d, got peak %d", thumbDecodeConcurrency, maxActive.Load())
	}

	// 3. Cache budget = 0 clears and disables caching; clamping limits negative/huge values.
	if _, _, ok := svc.thumbCache.Get("same-key"); !ok {
		t.Fatalf("expected same-key cached before budget reset")
	}
	svc.SetThumbCacheMaxMB(0)
	if _, _, ok := svc.thumbCache.Get("same-key"); ok {
		t.Fatalf("expected cache cleared when SetThumbCacheMaxMB(0)")
	}
	svc.thumbCache.Set("should-skip", []byte("abc"), "image/jpeg")
	if _, _, ok := svc.thumbCache.Get("should-skip"); ok {
		t.Fatalf("expected cache writes ignored when SetThumbCacheMaxMB(0)")
	}
	svc.SetThumbCacheMaxMB(128)
	if svc.thumbCache.maxBytes != thumbCacheMaxAllowedMB*1024*1024 {
		t.Fatalf("expected clamped maxBytes=%d, got %d", thumbCacheMaxAllowedMB*1024*1024, svc.thumbCache.maxBytes)
	}

	// 4. Truncated upstream body read fails cleanly and never builds/caches partial thumbnail.
	brokenReader := io.MultiReader(bytes.NewReader([]byte{0x01, 0x02}), iotest.ErrReader(errors.New("upstream reset")))
	if _, err := readBoundedImageBytes(largePNG[:16], brokenReader, maxImageBytes); err == nil {
		t.Fatalf("expected error from readBoundedImageBytes on broken stream")
	}

	// 5. LRU eviction respects maxBytes without losing curBytes accounting; downsample preserves opaque colors.
	smallCache := newThumbLRU(40, 10)
	smallCache.Set("k1", bytes.Repeat([]byte{'a'}, 25), "image/jpeg")
	smallCache.Set("k2", bytes.Repeat([]byte{'b'}, 25), "image/jpeg")
	if _, _, ok := smallCache.Get("k1"); ok {
		t.Fatalf("expected k1 evicted to respect 40-byte LRU budget")
	}
	if got, _, ok := smallCache.Get("k2"); !ok || len(got) != 25 || smallCache.curBytes != 25 {
		t.Fatalf("expected k2 retained with curBytes=25, got ok=%v len=%d curBytes=%d", ok, len(got), smallCache.curBytes)
	}
	src := image.NewNRGBA(image.Rect(0, 0, 100, 50))
	for y := 0; y < 50; y++ {
		for x := 0; x < 100; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 220, G: 80, B: 40, A: 255})
		}
	}
	down := downsampleNRGBA(src, 20, 10)
	px := down.NRGBAAt(10, 5)
	if px.R != 220 || px.G != 80 || px.B != 40 || px.A != 255 {
		t.Fatalf("unexpected downsampleNRGBA pixel: %+v", px)
	}

	// 6. Leader context cancellation allows active follower to promote and succeed cleanly.
	leaderCtx, leaderCancel := context.WithCancel(context.Background())
	leaderAtGate := make(chan struct{})
	var promotedCalls atomic.Int32
	var leaderOK bool
	var leaderWG sync.WaitGroup
	for i := 0; i < thumbDecodeConcurrency; i++ {
		svc.thumbSem <- struct{}{}
	}
	leaderWG.Add(1)
	go func() {
		defer leaderWG.Done()
		close(leaderAtGate)
		_, _, leaderOK = svc.getOrBuildThumbnail(leaderCtx, "leader-cancel-key", func() ([]byte, string, bool) {
			promotedCalls.Add(1)
			return largePNG, "image/png", true
		})
	}()
	<-leaderAtGate
	time.Sleep(15 * time.Millisecond)
	followerDone := make(chan bool, 1)
	go func() {
		b, ct, ok := svc.getOrBuildThumbnail(context.Background(), "leader-cancel-key", func() ([]byte, string, bool) {
			promotedCalls.Add(1)
			return largePNG, "image/png", true
		})
		followerDone <- (ok && ct != "" && len(b) > 0)
	}()
	time.Sleep(15 * time.Millisecond)
	leaderCancel()
	for i := 0; i < thumbDecodeConcurrency; i++ {
		<-svc.thumbSem
	}
	leaderWG.Wait()
	followerOK := <-followerDone
	if leaderOK {
		t.Fatalf("expected canceled leader to fail")
	}
	if !followerOK || promotedCalls.Load() != 1 {
		t.Fatalf("expected active follower to promote after leader cancellation, followerOK=%v calls=%d", followerOK, promotedCalls.Load())
	}
}

func TestArchiveEntryMediaConcurrentSerialization(t *testing.T) {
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
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'MedFeed', 'https://example.com/med.xml')`)
	feedID, _ := fRes.LastInsertId()

	var imgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	for y := 0; y < 10; y++ {
		for x := 0; x < 10; x++ {
			img.Set(x, y, color.RGBA{R: 10, G: 120, B: 200, A: 255})
		}
	}
	if err := png.Encode(&imgBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := imgBuf.Bytes()

	var reqCount atomic.Int32
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer imgSrv.Close()

	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html)
		VALUES (1, ?, 'med-g1', 'Concurrent Media Entry', ?)
	`, feedID, fmt.Sprintf(`<p>pic</p><img src="%s/pic.png">`, imgSrv.URL))
	entryID, _ := eRes.LastInsertId()

	svc := NewService(store)

	// Verify canceled context aborts lock wait cleanly
	unlockHold, err := svc.acquireEntryLock(ctx, entryID)
	if err != nil {
		t.Fatal(err)
	}
	cCtx, cCancel := context.WithCancel(ctx)
	cCancel()
	if _, err := svc.ArchiveEntryMediaWithFallback(cCtx, entryID, "", "", true); !errors.Is(err, context.Canceled) {
		unlockHold()
		t.Fatalf("expected context.Canceled while lock held, got %v", err)
	}
	unlockHold()

	// Run 4 concurrent archival calls on the same entry
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, aErr := svc.ArchiveEntryMediaWithFallback(ctx, entryID, "", "", true)
			errs <- aErr
		}()
	}
	wg.Wait()
	close(errs)
	for aErr := range errs {
		if aErr != nil {
			t.Fatalf("concurrent ArchiveEntryMediaWithFallback failed: %v", aErr)
		}
	}

	got, err := store.GetEntry(ctx, entryID)
	if err != nil || got == nil || !strings.Contains(got.ContentHTML, "/api/media/asset/") {
		t.Fatalf("expected rewritten /api/media/asset/ in ContentHTML, got %+v err=%v", got, err)
	}
	if reqCount.Load() != 1 {
		t.Fatalf("expected serialized workers to download upstream image only once, got %d requests", reqCount.Load())
	}
	svc.entryLockMu.Lock()
	leftLocks := len(svc.entryLocks)
	svc.entryLockMu.Unlock()
	if leftLocks != 0 {
		t.Fatalf("expected entryLocks map cleaned up after releases, got %d", leftLocks)
	}
}

func TestStreamingDownloadLimitsAndCleanup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)

	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 30, G: 160, B: 80, A: 255})
		}
	}
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	validPNG := pngBuf.Bytes()

	// Oversized payload with valid PNG magic header to exercise streaming size limit.
	pngHeader := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok1.png", "/ok2.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(validPNG)
		case "/huge.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngHeader)
			chunk := bytes.Repeat([]byte{0x01}, 64*1024)
			for written := len(pngHeader); written < maxImageBytes+128*1024; written += len(chunk) {
				if _, wErr := w.Write(chunk); wErr != nil {
					return
				}
			}
		case "/bad.html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>not an image</html>"))
		}
	}))
	defer srv.Close()

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'StreamFeed', 'https://example.com/stream.xml')`)
	feedID, _ := fRes.LastInsertId()

	htmlBody := fmt.Sprintf(`<img src="%s/ok1.png"/><img src="%s/ok2.png"/><img src="%s/huge.png"/><img src="%s/bad.html"/>`,
		srv.URL, srv.URL, srv.URL, srv.URL)
	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html)
		VALUES (1, ?, 'stream-1', 'Stream Entry', ?)
	`, feedID, htmlBody)
	entryID, _ := eRes.LastInsertId()

	svc := NewService(store)
	n, err := svc.ArchiveEntryMedia(ctx, entryID, "", true)
	if err != nil {
		t.Fatalf("ArchiveEntryMedia failed: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 rewritten local refs (ok1 + ok2), got %d", n)
	}

	// Ensure deduplicated content maps to exactly 1 final asset and 0 leftover .tmp-* files.
	var assetCount, tmpCount int
	_ = filepath.WalkDir(store.AssetsDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".tmp-") {
			tmpCount++
		} else {
			assetCount++
		}
		return nil
	})
	if tmpCount != 0 {
		t.Fatalf("expected 0 leftover .tmp-* files, got %d", tmpCount)
	}
	if assetCount != 1 {
		t.Fatalf("expected 1 deduplicated asset file on disk, got %d", assetCount)
	}
}

func TestDownsampleNRGBADirectFastPaths(t *testing.T) {
	const srcW, srcH, dstW, dstH = 400, 300, 100, 75

	// 1. YCbCr (JPEG)
	rgbaForJPEG := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
	for y := 0; y < srcH; y++ {
		for x := 0; x < srcW; x++ {
			rgbaForJPEG.SetRGBA(x, y, color.RGBA{R: 200, G: 80, B: 40, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, rgbaForJPEG, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	jpgImg, _, err := image.Decode(bytes.NewReader(jpgBuf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := jpgImg.(*image.YCbCr); !ok {
		t.Fatalf("expected *image.YCbCr from JPEG decode, got %T", jpgImg)
	}
	dstYCbCr := downsampleNRGBA(jpgImg, dstW, dstH)
	if dstYCbCr.Bounds().Dx() != dstW || dstYCbCr.Bounds().Dy() != dstH {
		t.Fatalf("unexpected YCbCr bounds: %v", dstYCbCr.Bounds())
	}
	c := dstYCbCr.NRGBAAt(dstW/2, dstH/2)
	if c.R < 180 || c.G > 100 || c.B > 60 || c.A != 255 {
		t.Fatalf("unexpected YCbCr center pixel: %+v", c)
	}

	// 2. NRGBA with transparency
	nrgba := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
	for y := 0; y < srcH; y++ {
		for x := 0; x < srcW; x++ {
			if x < srcW/2 {
				nrgba.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 128})
			} else {
				nrgba.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
			}
		}
	}
	dstNRGBA := downsampleNRGBA(nrgba, dstW, dstH)
	left := dstNRGBA.NRGBAAt(10, dstH/2)
	right := dstNRGBA.NRGBAAt(dstW-10, dstH/2)
	if left.R != 255 || left.G != 0 || left.B != 0 || left.A != 128 {
		t.Fatalf("unexpected NRGBA left pixel: %+v", left)
	}
	if right.A != 0 {
		t.Fatalf("expected transparent NRGBA right pixel, got %+v", right)
	}

	// 3. Premultiplied RGBA
	rgba := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
	for y := 0; y < srcH; y++ {
		for x := 0; x < srcW; x++ {
			rgba.SetRGBA(x, y, color.RGBA{R: 0, G: 128, B: 0, A: 128})
		}
	}
	dstRGBA := downsampleNRGBA(rgba, dstW, dstH)
	rc := dstRGBA.NRGBAAt(dstW/2, dstH/2)
	if rc.G < 254 || rc.R != 0 || rc.B != 0 || rc.A != 128 {
		t.Fatalf("unexpected RGBA center pixel (expected unpremultiplied green): %+v", rc)
	}

	// 4. Gray
	gray := image.NewGray(image.Rect(0, 0, srcW, srcH))
	for y := 0; y < srcH; y++ {
		for x := 0; x < srcW; x++ {
			gray.SetGray(x, y, color.Gray{Y: 180})
		}
	}
	dstGray := downsampleNRGBA(gray, dstW, dstH)
	gc := dstGray.NRGBAAt(dstW/2, dstH/2)
	if gc.R != 180 || gc.G != 180 || gc.B != 180 || gc.A != 255 {
		t.Fatalf("unexpected Gray center pixel: %+v", gc)
	}
}

func TestDetectSafeRasterImage(t *testing.T) {
	avifMagic := []byte{0x00, 0x00, 0x00, 0x1c, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f', 0x00, 0x00, 0x00, 0x00}
	pngMagic := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x01}
	bmpMagic := []byte{'B', 'M', 0x36, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	htmlBytes := []byte("<html><body>error</body></html>")
	svgBytes := []byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>")

	if m, ext := detectSafeRasterImage(avifMagic, "application/octet-stream"); m != "image/avif" || ext != "avif" {
		t.Fatalf("expected AVIF detected from magic bytes, got %q %q", m, ext)
	}
	if m, ext := detectSafeRasterImage(pngMagic, "binary/octet-stream"); m != "image/png" || ext != "png" {
		t.Fatalf("expected PNG detected under binary/octet-stream, got %q %q", m, ext)
	}
	if m, ext := detectSafeRasterImage(pngMagic, "text/plain"); m != "image/png" || ext != "png" {
		t.Fatalf("expected PNG detected under text/plain, got %q %q", m, ext)
	}
	if m, ext := detectSafeRasterImage(pngMagic, "image/x-png"); m != "image/png" || ext != "png" {
		t.Fatalf("expected PNG normalized under image/x-png, got %q %q", m, ext)
	}
	if m, ext := detectSafeRasterImage(bmpMagic, "image/bmp"); m != "image/bmp" || ext != "bmp" {
		t.Fatalf("expected BMP accepted, got %q %q", m, ext)
	}
	if m, ext := detectSafeRasterImage(htmlBytes, "image/png"); m != "" || ext != "" {
		t.Fatalf("expected HTML rejected even with image/png header, got %q %q", m, ext)
	}
	if m, ext := detectSafeRasterImage(pngMagic, "text/html"); m != "" || ext != "" {
		t.Fatalf("expected text/html header rejected, got %q %q", m, ext)
	}
	if m, ext := detectSafeRasterImage(svgBytes, "image/svg+xml"); m != "" || ext != "" {
		t.Fatalf("expected SVG rejected, got %q %q", m, ext)
	}
	if m, ext := detectSafeRasterImage(pngMagic, "text/html; charset="); m != "" || ext != "" {
		t.Fatalf("expected malformed text/html header rejected, got %q %q", m, ext)
	}
}

func TestDoImageRequestMultiRefererRetry(t *testing.T) {
	pngMagic := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x01, 0x02}
	var seenRefs []string
	var mu sync.Mutex
	var imgSrvURL string
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ref := r.Header.Get("Referer")
		mu.Lock()
		seenRefs = append(seenRefs, ref)
		mu.Unlock()
		if ref != imgSrvURL+"/" {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		w.Header().Set("Content-Type", "binary/octet-stream")
		_, _ = w.Write(pngMagic)
	}))
	defer imgSrv.Close()
	imgSrvURL = imgSrv.URL

	parsed, err := http.NewRequest(http.MethodGet, imgSrv.URL+"/pic.png", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := doImageRequestWithRetry(context.Background(), imgSrv.Client(), parsed.URL, "https://article.example.com/post", "ua", "image/*", "", "")
	if err != nil {
		t.Fatalf("doImageRequestWithRetry failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on 3rd fallback Referer, got %d (refs=%v)", resp.StatusCode, seenRefs)
	}
	if len(seenRefs) != 3 || seenRefs[0] != "https://article.example.com/post" || seenRefs[1] != "" || seenRefs[2] != imgSrv.URL+"/" {
		t.Fatalf("unexpected Referer retry sequence: %v", seenRefs)
	}

	// Verify detectSafeRasterImage accepts the response bytes with binary/octet-stream header.
	body, _ := io.ReadAll(resp.Body)
	if m, _ := detectSafeRasterImage(body, resp.Header.Get("Content-Type")); m != "image/png" {
		t.Fatalf("expected image/png, got %q", m)
	}
}
