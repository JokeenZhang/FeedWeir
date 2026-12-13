package fetcher

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

func TestDiscoverAndFetchWithETagAndAutoFulltext(t *testing.T) {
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

	var fetchCalls atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>My Site</title><link rel="alternate" type="application/rss+xml" title="My RSS" href="/feed.xml"></head><body>hi</body></html>`)
		case "/feed.xml":
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			fetchCalls.Add(1)
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			w.Header().Set("ETag", `"v1"`)
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>My RSS</title><link>%s</link>
<item><guid>p1</guid><title>Podcast Episode</title><link>%s/post1</link><description>Short intro</description>
<enclosure url="%s/ep1.mp3" type="audio/mpeg" length="12345"/></item>
</channel></rss>`, srvURL, srvURL, srvURL)
		case "/post1":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<html><head><title>Podcast Episode</title></head><body><article><h1>Podcast Episode</h1><p>This is a full article paragraph extracted cleanly by readability engine with sufficient text length for detection.</p><p>Second paragraph ensures readability accepts this main content container reliably.</p></article></body></html>`)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	svc := NewService(store, "", true)

	// 1. Discover from homepage
	discovered, err := svc.DiscoverFeed(ctx, srv.URL, false)
	if err != nil || len(discovered) != 1 || discovered[0].FeedURL != srv.URL+"/feed.xml" {
		t.Fatalf("discover failed: %+v err=%v", discovered, err)
	}

	// 2. Insert feed with auto_fulltext=1 and fetch
	res, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url, auto_fulltext) VALUES (?, ?, 1)`, discovered[0].Title, discovered[0].FeedURL)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := res.LastInsertId()

	n, err := svc.FetchFeed(ctx, feedID)
	if err != nil || n != 1 {
		t.Fatalf("first fetch failed: n=%d err=%v", n, err)
	}

	// 3. Second fetch should hit 304 Not Modified
	n2, err := svc.FetchFeed(ctx, feedID)
	if err != nil || n2 != 0 || fetchCalls.Load() != 1 {
		t.Fatalf("expected 304 skip, n2=%d calls=%d err=%v", n2, fetchCalls.Load(), err)
	}

	entries, total, err := store.ListEntries(ctx, db.EntryFilter{UserID: 1, Scope: "feed", TargetID: feedID})
	if err != nil || total != 1 {
		t.Fatalf("expected 1 entry, got %d err=%v", total, err)
	}
	if !entries[0].HasFulltext || entries[0].EnclosureType != "audio/mpeg" {
		t.Fatalf("expected auto fulltext and enclosure preserved, got %+v", entries[0])
	}
}

func TestProxyFallbackExponentialBackoffAndCustomHeaders(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)

	var srvURL string
	// Simulated proxy that forwards request to upstream with an indicator header
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>ProxiedFeed</title><link>%s</link><item><guid>px1</guid><title>From Proxy</title><link>%s/p</link></item></channel></rss>`, srvURL, srvURL)
	}))
	defer proxySrv.Close()

	var directCount atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/blocked.xml":
			directCount.Add(1)
			w.WriteHeader(http.StatusForbidden)
		case "/ratelimited.xml":
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/custom.xml":
			if r.Header.Get("User-Agent") != "CustomAgent/9.9" || r.Header.Get("Cookie") != "sid=secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>CustomFeed</title><link>%s</link><item><guid>c1</guid><title>Custom Item</title><link>%s/post</link></item></channel></rss>`, srvURL, srvURL)
		}
	}))
	defer upstream.Close()
	srvURL = upstream.URL

	_ = store.UpdateSettingsForUser(ctx, 1, true, map[string]string{"proxy_url": proxySrv.URL})
	svc := NewService(store, "", true)

	// 1. Direct HTTP 403 without use_proxy=true automatically falls back to global proxy_url
	rBlocked, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url, use_proxy) VALUES ('Blocked', ?, 0)`, upstream.URL+"/blocked.xml")
	blockedID, _ := rBlocked.LastInsertId()
	n, err := svc.FetchFeed(ctx, blockedID)
	if err != nil || n != 1 || directCount.Load() != 1 || proxyHits.Load() < 1 {
		t.Fatalf("expected direct 403 to auto-fallback to global proxy, n=%d direct=%d proxy=%d err=%v", n, directCount.Load(), proxyHits.Load(), err)
	}

	// 2. Backoff + Retry-After when feed fails even after retry (temporarily clear proxy_url)
	_ = store.UpdateSettingsForUser(ctx, 1, true, map[string]string{"proxy_url": ""})
	rRL, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url, refresh_interval_min) VALUES ('RL', ?, 10)`, upstream.URL+"/ratelimited.xml")
	rlID, _ := rRL.LastInsertId()
	if _, err := svc.FetchFeed(ctx, rlID); err == nil {
		t.Fatalf("expected 429 error on /ratelimited.xml")
	}
	var nextFetch *time.Time
	var errCount int
	_ = store.DB.QueryRowContext(ctx, `SELECT next_fetch_at, error_count FROM feeds WHERE id = ?`, rlID).Scan(&nextFetch, &errCount)
	if errCount != 1 || nextFetch == nil || nextFetch.Sub(time.Now().UTC()) < 9*time.Minute {
		t.Fatalf("expected error_count=1 and next_fetch_at >= ~10m backoff, got count=%d next=%v", errCount, nextFetch)
	}

	// 3. Custom User-Agent & same-host Cookie
	rCustom, _ := store.DB.ExecContext(ctx, `
		INSERT INTO feeds(title, feed_url, user_agent, request_cookie)
		VALUES ('Custom', ?, 'CustomAgent/9.9', 'sid=secret')
	`, upstream.URL+"/custom.xml")
	customID, _ := rCustom.LastInsertId()
	nCustom, err := svc.FetchFeed(ctx, customID)
	if err != nil || nCustom != 1 {
		t.Fatalf("expected custom UA & Cookie feed fetch success, got n=%d err=%v", nCustom, err)
	}
}
