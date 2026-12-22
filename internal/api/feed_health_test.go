package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/feedweir/feedweir/internal/webui"
)

func TestFeedHealthAPIAndOpenedTracking(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	ctx := context.Background()
	alice, err := authSvc.SetupUser(ctx, "alice", "password123")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := authSvc.CreateUser(ctx, "bob", "password123", "user")
	if err != nil {
		t.Fatal(err)
	}

	// Unauthenticated request must return 401.
	resp, err := http.Get(appSrv.URL + "/api/feeds/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated health request, got %d", resp.StatusCode)
	}

	login := func(username string) *http.Client {
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		r, pErr := c.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":"password123"}`, username)))
		if pErr != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("login %s failed: %v %v", username, pErr, r)
		}
		r.Body.Close()
		return c
	}
	aliceClient := login("alice")
	bobClient := login("bob")

	// Seed one feed for alice and one for bob.
	res, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url, error_count, last_error) VALUES (?, 'Alice Feed', 'https://alice.example.com/rss', 2, '502 Bad Gateway')`, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	aliceFeedID, _ := res.LastInsertId()

	if _, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'Bob Feed', 'https://bob.example.com/rss')`, bob.ID); err != nil {
		t.Fatal(err)
	}

	eRes, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, published_at, created_at, is_read, sync_seq)
		VALUES (?, ?, 'e-1', 'Entry 1', ?, ?, 0, 5)
	`, alice.ID, aliceFeedID, time.Now().UTC(), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	entryID, _ := eRes.LastInsertId()

	// Invalid query params must return 400.
	for _, qs := range []string{"?window_days=3", "?window_days=999", "?stale_days=10", "?include_archived=maybe"} {
		r, gErr := aliceClient.Get(appSrv.URL + "/api/feeds/health" + qs)
		if gErr != nil {
			t.Fatal(gErr)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d", qs, r.StatusCode)
		}
	}

	// Alice health report must only contain Alice's feed.
	r, err := aliceClient.Get(appSrv.URL + "/api/feeds/health?window_days=30&stale_days=90")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from alice health report, got %d", r.StatusCode)
	}
	var aliceReport db.FeedHealthReport
	if err := json.NewDecoder(r.Body).Decode(&aliceReport); err != nil {
		t.Fatal(err)
	}
	if aliceReport.Summary.TotalFeeds != 1 || aliceReport.Items[0].Title != "Alice Feed" || aliceReport.Summary.ErrorCount != 1 {
		t.Fatalf("unexpected alice health report: %+v", aliceReport)
	}

	// Bob health report must only contain Bob's feed.
	rb, err := bobClient.Get(appSrv.URL + "/api/feeds/health")
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Body.Close()
	var bobReport db.FeedHealthReport
	if err := json.NewDecoder(rb.Body).Decode(&bobReport); err != nil {
		t.Fatal(err)
	}
	if bobReport.Summary.TotalFeeds != 1 || bobReport.Items[0].Title != "Bob Feed" {
		t.Fatalf("unexpected bob health report: %+v", bobReport)
	}

	// PATCH /api/entries/{id} with opened=true must record opened_at WITHOUT changing is_read or bumping sync_seq.
	req, err := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/entries/%d", appSrv.URL, entryID), strings.NewReader(`{"opened":true}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	pr, err := aliceClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	pr.Body.Close()
	if pr.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from opened patch, got %d", pr.StatusCode)
	}

	var isRead int
	var syncSeq int64
	var openedAt sql.NullTime
	if err := store.DB.QueryRowContext(ctx, `SELECT is_read, sync_seq, opened_at FROM entries WHERE id = ?`, entryID).Scan(&isRead, &syncSeq, &openedAt); err != nil {
		t.Fatal(err)
	}
	if isRead != 0 {
		t.Fatalf("expected is_read to remain 0, got %d", isRead)
	}
	if syncSeq != 5 {
		t.Fatalf("expected sync_seq to remain 5 when only recording opened_at, got %d", syncSeq)
	}
	if !openedAt.Valid {
		t.Fatal("expected opened_at to be recorded")
	}

	// Subsequent opened=true must preserve original opened_at timestamp (COALESCE).
	firstOpened := openedAt.Time
	time.Sleep(20 * time.Millisecond)
	req2, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/entries/%d", appSrv.URL, entryID), strings.NewReader(`{"opened":true}`))
	req2.Header.Set("Content-Type", "application/json")
	pr2, err := aliceClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	pr2.Body.Close()
	var openedAt2 sql.NullTime
	if err := store.DB.QueryRowContext(ctx, `SELECT opened_at FROM entries WHERE id = ?`, entryID).Scan(&openedAt2); err != nil {
		t.Fatal(err)
	}
	if !openedAt2.Time.Equal(firstOpened) {
		t.Fatalf("expected opened_at to be preserved (%v), got %v", firstOpened, openedAt2.Time)
	}
}
