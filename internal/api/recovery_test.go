package api

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func makeTinyPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 15, G: 118, B: 110, A: 255})
	var buf strings.Builder
	var raw []byte
	pw := httptest.NewRecorder()
	if err := png.Encode(pw, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	_ = buf
	raw = pw.Body.Bytes()
	return raw
}

func TestUnifiedRecoveryIgnoreCacheAndNonPinningMediaBackfill(t *testing.T) {
	srv, store := newTestServerForLogging(t)
	h := srv.Handler()

	user, err := srv.auth.SetupUser(context.Background(), "admin", "adminpass123")
	if err != nil {
		t.Fatalf("SetupUser failed: %v", err)
	}
	_, tok, _, err := srv.auth.LoginWithClient(context.Background(), user.Username, "adminpass123", "desktop", "Test Mac")
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	pngBytes := makeTinyPNGBytes(t)
	var sawIfNoneMatch atomic.Bool
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed.xml":
			upstreamHits.Add(1)
			if r.Header.Get("If-None-Match") != "" {
				sawIfNoneMatch.Store(true)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Content-Type", "application/rss+xml")
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>Demo</title><link>http://example.com</link><item><guid>new-1</guid><title>Recovered Article</title><link>http://example.com/1</link><description><![CDATA[<p>hello</p>]]></description></item></channel></rss>`))
		case "/pic.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	// Seed a feed in backoff with an ETag and a recent entry with an unarchived external image.
	futureBackoff := time.Now().UTC().Add(12 * time.Hour)
	res, err := store.DB.Exec(`
		INSERT INTO feeds(user_id, title, feed_url, etag, error_count, last_error, next_fetch_at)
		VALUES (?, 'Demo Feed', ?, '"v1"', 2, 'temporary wifi error', ?)
	`, user.ID, upstream.URL+"/feed.xml", futureBackoff)
	if err != nil {
		t.Fatalf("insert feed failed: %v", err)
	}
	feedID, _ := res.LastInsertId()

	entryRes, err := store.DB.Exec(`
		INSERT INTO entries(user_id, feed_id, guid, title, url, content_html, is_media_archived, is_media_pinned, published_at)
		VALUES (?, ?, 'old-1', 'Broken Img Entry', ?, ?, 1, 0, CURRENT_TIMESTAMP)
	`, user.ID, feedID, upstream.URL+"/post/1", `<p><img src="`+upstream.URL+`/pic.png" /></p>`)
	if err != nil {
		t.Fatalf("insert entry failed: %v", err)
	}
	entryID, _ := entryRes.LastInsertId()

	// Validation: empty operation selection returns 400.
	badReq := httptest.NewRequest(http.MethodPost, "/api/recovery/run", strings.NewReader(`{"refresh_feeds":false,"backfill_media":false,"backfill_fulltext":false}`))
	badReq.Header.Set("Authorization", "Bearer "+tok)
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when all ops disabled, got %d", badRec.Code)
	}

	// Trigger unified recovery with ignore_cache=true.
	runReq := httptest.NewRequest(http.MethodPost, "/api/recovery/run", strings.NewReader(`{"window":"24h","feed_scope":"failed","refresh_feeds":true,"ignore_cache":true,"backfill_media":true,"backfill_fulltext":false}`))
	runReq.Header.Set("Authorization", "Bearer "+tok)
	runReq.Header.Set("Content-Type", "application/json")
	runRec := httptest.NewRecorder()
	h.ServeHTTP(runRec, runReq)
	if runRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 from /api/recovery/run, got %d: %s", runRec.Code, runRec.Body.String())
	}

	// Poll until finished.
	var final userRecoveryStatus
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		stReq := httptest.NewRequest(http.MethodGet, "/api/recovery/status", nil)
		stReq.Header.Set("Authorization", "Bearer "+tok)
		stRec := httptest.NewRecorder()
		h.ServeHTTP(stRec, stReq)
		if stRec.Code != http.StatusOK {
			t.Fatalf("status failed: %d", stRec.Code)
		}
		if err := json.Unmarshal(stRec.Body.Bytes(), &final); err != nil {
			t.Fatalf("decode status failed: %v", err)
		}
		if !final.Running {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	if final.Phase != "done" {
		t.Fatalf("expected phase=done, got %+v", final)
	}
	if sawIfNoneMatch.Load() {
		t.Fatalf("expected ignore_cache=true to omit If-None-Match header")
	}
	if upstreamHits.Load() < 1 || final.NewEntries != 1 {
		t.Fatalf("expected 1 new recovered entry, got hits=%d status=%+v", upstreamHits.Load(), final)
	}
	if final.MediaImagesDownloaded != 1 || final.MediaEntriesRecovered != 1 {
		t.Fatalf("expected 1 recovered image, got %+v", final)
	}

	// Verify HTML was rewritten to /api/media/asset/ AND is_media_pinned stayed 0!
	var updatedHTML string
	var pinned int
	if err := store.DB.QueryRow(`SELECT content_html, is_media_pinned FROM entries WHERE id = ?`, entryID).Scan(&updatedHTML, &pinned); err != nil {
		t.Fatalf("query entry failed: %v", err)
	}
	if !strings.Contains(updatedHTML, "/api/media/asset/") {
		t.Fatalf("expected localized asset path in HTML, got: %s", updatedHTML)
	}
	if pinned != 0 {
		t.Fatalf("expected bulk recovery NOT to set is_media_pinned=1, got %d", pinned)
	}
}
