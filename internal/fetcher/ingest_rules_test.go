package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

func TestFetcherIngestRulesNormalizationAndWebhook(t *testing.T) {
	var mu sync.Mutex
	var received []map[string]any
	webhookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		received = append(received, payload)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer webhookSrv.Close()

	var rssBody string
	feedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		_, _ = fmt.Fprint(w, rssBody)
	}))
	defer feedSrv.Close()

	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'h', 'admin')`); err != nil {
		t.Fatal(err)
	}
	var aliceID int64
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'alice'`).Scan(&aliceID)

	res, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'TestFeed', ?)`, aliceID, feedSrv.URL+"/rss")
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := res.LastInsertId()

	if _, err := store.CreateIngestRule(ctx, aliceID, db.IngestRule{
		Name:       "Drop Spam",
		ScopeType:  "global",
		Priority:   1,
		MatchField: "title",
		MatchType:  "contains",
		Pattern:    "广告",
		ActionDrop: true,
		Enabled:    true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateIngestRule(ctx, aliceID, db.IngestRule{
		Name:            "Highlight Release",
		ScopeType:       "feed",
		ScopeID:         feedID,
		Priority:        2,
		MatchField:      "title",
		MatchType:       "contains",
		Pattern:         "release",
		ActionReadLater: true,
		ActionPinMedia:  true,
		ActionTags:      []string{"发布"},
		WebhookURL:      webhookSrv.URL + "/hook",
		WebhookFormat:   "feishu",
		Enabled:         true,
	}); err != nil {
		t.Fatal(err)
	}

	rssBody = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>TestFeed</title><link>%s</link>
<item><guid>g-spam</guid><title>每日广告精选</title><link>%s/spam</link><description>spam</description></item>
<item><guid>g-rel-1</guid><title>Go 1.27 Release Notes</title><link>%s/go127?utm_source=rss&amp;fbclid=abc</link><description>release details</description></item>
</channel></rss>`, feedSrv.URL, feedSrv.URL, feedSrv.URL)

	svc := NewService(store, "", true)
	inserted, err := svc.FetchFeed(ctx, feedID)
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()

	if inserted != 1 {
		t.Fatalf("expected 1 inserted (1 dropped), got %d", inserted)
	}

	var storedURL string
	var readLater, pinMedia int
	if err := store.DB.QueryRowContext(ctx, `SELECT url, is_read_later, is_media_pinned FROM entries WHERE user_id = ? AND feed_id = ?`, aliceID, feedID).Scan(&storedURL, &readLater, &pinMedia); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(storedURL, "utm_source") || strings.Contains(storedURL, "fbclid") {
		t.Fatalf("expected tracking params stripped on ingest, got %s", storedURL)
	}
	if readLater != 1 || pinMedia != 1 {
		t.Fatalf("expected read_later and pin_media applied, got %d %d", readLater, pinMedia)
	}

	var tagCount int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entry_tags et JOIN tags t ON t.id = et.tag_id WHERE t.name = '发布'`).Scan(&tagCount)
	if tagCount != 1 {
		t.Fatalf("expected auto-tag '发布' attached, got %d", tagCount)
	}

	mu.Lock()
	whCount := len(received)
	var whMsgType string
	if whCount > 0 {
		whMsgType, _ = received[0]["msg_type"].(string)
	}
	mu.Unlock()
	if whCount != 1 || whMsgType != "text" {
		t.Fatalf("expected 1 feishu webhook delivery, got count=%d msg_type=%q", whCount, whMsgType)
	}

	// Second fetch with new GUID but same normalized URL (rotated utm_source) must be deduplicated.
	rssBody = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>TestFeed</title><link>%s</link>
<item><guid>g-rel-2</guid><title>Go 1.27 Release Notes</title><link>%s/go127?utm_source=newsletter</link><description>release details</description></item>
</channel></rss>`, feedSrv.URL, feedSrv.URL)

	inserted2, err := svc.FetchFeedWithOptions(ctx, feedID, FetchOptions{IgnoreCache: true})
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if inserted2 != 0 {
		t.Fatalf("expected rotated tracking-param duplicate skipped, got inserted=%d", inserted2)
	}

	// Verify SSRF block when allowPrivate=false.
	strictSvc := NewService(store, "", false)
	if err := strictSvc.SendWebhook(ctx, webhookSrv.URL, "json", WebhookEntryPayload{
		Event:       "rule.test",
		Title:       "test",
		PublishedAt: time.Now().UTC(),
	}); err == nil {
		t.Fatal("expected loopback webhook blocked when allowPrivate=false")
	}

	// Verify 302 redirects are not followed on POST webhooks.
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, webhookSrv.URL+"/hook", http.StatusFound)
	}))
	defer redirSrv.Close()
	if err := svc.SendWebhook(ctx, redirSrv.URL, "json", WebhookEntryPayload{
		Event:       "rule.test",
		Title:       "test",
		PublishedAt: time.Now().UTC(),
	}); err == nil {
		t.Fatal("expected webhook POST not to follow 302 redirect")
	}
}
