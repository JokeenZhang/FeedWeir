package fetcher

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/mmcdole/gofeed"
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

func TestBoundedMediaArchivePoolDedupeAndCap(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	svc := NewService(store, "", true)
	svc.SetMediaService(media.NewService(store))

	// Hold workers busy with an active worker count while inspecting queue dedupe and cap.
	svc.mediaMu.Lock()
	svc.mediaWorkers = mediaArchiveWorkers // simulate saturated workers without launching goroutines yet
	for i := int64(1); i <= mediaArchiveQueueCap+25; i++ {
		svc.mediaMu.Unlock()
		svc.enqueueMediaArchive(i, false)
		// Enqueue duplicate ID to verify dedupe.
		svc.enqueueMediaArchive(1, false)
		svc.mediaMu.Lock()
	}
	qLen := len(svc.mediaQueue)
	pLen := len(svc.mediaPending)
	svc.mediaWorkers = 0
	svc.mediaMu.Unlock()

	if qLen != mediaArchiveQueueCap || pLen != mediaArchiveQueueCap {
		t.Fatalf("expected bounded deduped queue len=%d pending=%d, got q=%d pending=%d", mediaArchiveQueueCap, mediaArchiveQueueCap, qLen, pLen)
	}

	// Cancel background context so draining clears pending entries cleanly and Wait returns without hanging.
	cancelCtx, cancel := context.WithCancel(ctx)
	svc.StartScheduler(cancelCtx)
	cancel()
	svc.enqueueMediaArchive(9999, false)
	svc.Wait()

	// Spin up workers manually on remaining queue items and confirm they drain cleanly under Wait().
	svc.mediaMu.Lock()
	for i := 0; i < mediaArchiveWorkers && len(svc.mediaQueue) > 0; i++ {
		svc.mediaWorkers++
		svc.mediaWG.Add(1)
		go svc.runMediaWorker()
	}
	svc.mediaMu.Unlock()
	svc.Wait()

	svc.mediaMu.Lock()
	if len(svc.mediaQueue) != 0 || len(svc.mediaPending) != 0 || svc.mediaWorkers != 0 {
		svc.mediaMu.Unlock()
		t.Fatalf("expected clean drain after Wait, got q=%d pending=%d workers=%d", len(svc.mediaQueue), len(svc.mediaPending), svc.mediaWorkers)
	}
	svc.mediaMu.Unlock()

	// Exercise live worker spawning from enqueueMediaArchive, concurrency bound, archive execution, and re-enqueue cleanup.
	svcLive := NewService(store, "", true)
	svcLive.SetMediaService(media.NewService(store))

	var imgActive atomic.Int32
	var imgPeak atomic.Int32
	var imgHits atomic.Int32
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := imgActive.Add(1)
		for {
			prev := imgPeak.Load()
			if cur <= prev || imgPeak.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer imgActive.Add(-1)
		imgHits.Add(1)
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0})
	}))
	defer imgSrv.Close()

	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'LiveMedia', 'https://example.com/live.xml')`)
	feedID, _ := fRes.LastInsertId()
	entryIDs := make([]int64, 8)
	for i := 0; i < len(entryIDs); i++ {
		res, err := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, content_html)
			VALUES (1, ?, ?, ?, ?)
		`, feedID, fmt.Sprintf("live-%d", i), fmt.Sprintf("Live %d", i), fmt.Sprintf(`<img src="%s/pic-%d.png">`, imgSrv.URL, i))
		if err != nil {
			t.Fatal(err)
		}
		entryIDs[i], _ = res.LastInsertId()
	}

	for _, id := range entryIDs {
		svcLive.enqueueMediaArchive(id, false)
		svcLive.enqueueMediaArchive(id, false) // duplicate enqueue while active/queued
	}
	svcLive.Wait()

	if imgHits.Load() != int32(len(entryIDs)) {
		t.Fatalf("expected %d image downloads across deduped enqueue, got %d", len(entryIDs), imgHits.Load())
	}
	if imgPeak.Load() > mediaArchiveWorkers {
		t.Fatalf("expected worker concurrency <= %d, got peak %d", mediaArchiveWorkers, imgPeak.Load())
	}
	// Verify pending map was cleared so finished entry ID can be re-enqueued cleanly and Wait drains.
	svcLive.enqueueMediaArchive(entryIDs[0], false)
	svcLive.Wait()
	// Exercise refreshDueFeeds -> releaseIdleMemory path.
	svcLive.refreshDueFeeds(ctx)
}

func TestShouldRetryWithProxyAndStrictSSRFProxyFallback(t *testing.T) {
	// 1. Wrapped safeDialContext errors should trigger proxy fallback, while ErrBlockedHost must not.
	for _, err := range []error{
		fmt.Errorf("failed to connect to example.com:443: %w", errors.New("dial tcp 1.2.3.4:443: i/o timeout")),
		fmt.Errorf("failed to connect to example.com:443: %w", errors.New("connect: connection refused")),
		fmt.Errorf("failed to connect to example.com:443: %w", errors.New("connect: network is unreachable")),
		fmt.Errorf("failed to connect to example.com:443: %w", errors.New("connect: no route to host")),
		errors.New("net/http: TLS handshake timeout"),
	} {
		if !ShouldRetryWithProxy(err, 0) {
			t.Fatalf("expected ShouldRetryWithProxy=true for %v", err)
		}
	}
	if ShouldRetryWithProxy(fmt.Errorf("wrap: %w", httputil.ErrBlockedHost), 0) {
		t.Fatalf("expected ShouldRetryWithProxy=false for ErrBlockedHost")
	}
	if ShouldRetryWithProxy(fmt.Errorf("wrap: %w", httputil.ErrBlockedHost), http.StatusForbidden) {
		t.Fatalf("expected ShouldRetryWithProxy=false when ErrBlockedHost is present even with 403")
	}

	// 2. End-to-end FetchFeed with allowPrivate=false + proxy_url:
	//    unresolvable public FQDN falls back to proxy and ingests items, while loopback remains blocked.
	ctx := context.Background()
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)

	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>RemoteResolved</title><link>https://blocked-local-dns.invalid</link><item><guid>rr1</guid><title>Via Proxy</title><link>https://blocked-local-dns.invalid/post1</link></item></channel></rss>`)
	}))
	defer proxySrv.Close()

	_ = store.UpdateSettingsForUser(ctx, 1, true, map[string]string{"proxy_url": proxySrv.URL})
	svc := NewService(store, "", false)

	rValid, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url, use_proxy) VALUES ('RemoteDNS', 'http://blocked-local-dns.invalid/feed.xml', 0)`)
	if err != nil {
		t.Fatal(err)
	}
	validID, _ := rValid.LastInsertId()
	n, err := svc.FetchFeed(ctx, validID)
	if err != nil || n != 1 || proxyHits.Load() != 1 {
		t.Fatalf("expected unresolvable FQDN to fallback to proxy under allowPrivate=false, n=%d hits=%d err=%v", n, proxyHits.Load(), err)
	}

	rLoopback, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url, use_proxy) VALUES ('Loopback', 'http://127.0.0.1:8080/feed.xml', 1)`)
	if err != nil {
		t.Fatal(err)
	}
	loopbackID, _ := rLoopback.LastInsertId()
	if _, err := svc.FetchFeed(ctx, loopbackID); !errors.Is(err, httputil.ErrBlockedHost) {
		t.Fatalf("expected ErrBlockedHost for 127.0.0.1 even with use_proxy=1, got %v", err)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected loopback feed never to reach proxy, got proxyHits=%d", proxyHits.Load())
	}
}

func TestFetchFeedAtomicFTSAndMaintenanceRecovery(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)

	feedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>FTSFeed</title><link>https://example.com</link><item><guid>fts1</guid><title>AtomicFTSTitle</title><link>https://example.com/fts1</link><description><![CDATA[<p>AtomicFTSBodyUniqueWord</p>]]></description></item></channel></rss>`)
	}))
	defer feedSrv.Close()

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'FTSFeed', ?)`, feedSrv.URL)
	feedID, _ := fRes.LastInsertId()

	svc := NewService(store, "", true)
	n, err := svc.FetchFeed(ctx, feedID)
	if err != nil || n != 1 {
		t.Fatalf("FetchFeed: n=%d err=%v", n, err)
	}

	var ftsCount int
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'AtomicFTSBodyUniqueWord'`).Scan(&ftsCount); err != nil || ftsCount != 1 {
		t.Fatalf("expected atomic FTS5 row after FetchFeed, got count=%d err=%v", ftsCount, err)
	}

	var callbacks atomic.Int32
	okCnt, errCnt, inserted := svc.RefreshFeedsConcurrentWithProgress(ctx, []int64{feedID, 999999}, 2, func(_ int64, _ int, _ error) {
		callbacks.Add(1)
	})
	if okCnt != 1 || errCnt != 1 || inserted != 0 || callbacks.Load() != 2 {
		t.Fatalf("unexpected concurrent progress stats: ok=%d err=%d ins=%d cb=%d", okCnt, errCnt, inserted, callbacks.Load())
	}

	_ = store.UpdateSettingsForUser(ctx, 1, true, map[string]string{"backup_hour": "0"})
	var mState maintenanceState
	svc.runDailyMaintenanceTick(ctx, time.Now(), &mState)
	if mState.lastPruneDay == "" || mState.lastBackupDay == "" || mState.lastWebDAVDay == "" {
		t.Fatalf("expected daily maintenance tick to advance all completion markers, got %+v", mState)
	}
}

func TestDiscoverFeedDynamicRouteAll(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>RoutedFeed</title><link>https://routed.example.com</link></channel></rss>`)
	}))
	defer proxySrv.Close()

	svc := NewService(store, "", false)
	svc.SetDynamicProxy(func() string { return proxySrv.URL })
	svc.SetDynamicRouteAll(func() bool { return true })

	// Even with useProxy=false, dynamic routeAll routes straight through the proxy without hitting direct failure.
	feeds, err := svc.DiscoverFeed(ctx, "http://routed.example.invalid/rss.xml", false)
	if err != nil {
		t.Fatalf("DiscoverFeed with dynamic routeAll failed: %v", err)
	}
	if len(feeds) != 1 || feeds[0].Title != "RoutedFeed" || proxyHits.Load() != 1 {
		t.Fatalf("expected direct route via proxy once, got feeds=%+v hits=%d", feeds, proxyHits.Load())
	}
}

func TestFetchFeedPolicyAndDynamicMediaProxy(t *testing.T) {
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

	var proxy1Hits, proxy2Hits atomic.Int32
	proxy1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy1Hits.Add(1)
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>ViaProxy1</title><link>https://routed.example.com</link></channel></rss>`)
	}))
	defer proxy1.Close()

	proxy2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy2Hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0})
	}))
	defer proxy2.Close()

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url, use_proxy) VALUES (1, 'PolicyFeed', 'http://routed.example.invalid/rss.xml', 0)`)
	feedID, _ := fRes.LastInsertId()

	var curPolicy atomic.Value
	curPolicy.Store(ProxyPolicy{ProxyURL: proxy1.URL, RouteAll: true})

	svc := NewService(store, "", false)
	svc.SetMediaService(media.NewService(store))
	svc.SetDynamicProxyPolicy(func() ProxyPolicy { return curPolicy.Load().(ProxyPolicy) })

	// 1. RouteAll=true routes FetchFeed straight through proxy1 even though use_proxy=0.
	if _, err := svc.FetchFeed(ctx, feedID); err != nil {
		t.Fatalf("FetchFeed RouteAll=true failed: %v", err)
	}
	if proxy1Hits.Load() != 1 {
		t.Fatalf("expected 1 hit on proxy1, got %d", proxy1Hits.Load())
	}

	// 2. DirectOverride=true suppresses fallback to DB proxy_url / proxy1 on direct failure.
	_ = store.UpdateSettingsForUser(ctx, 1, true, map[string]string{"proxy_url": proxy1.URL})
	curPolicy.Store(ProxyPolicy{ProxyURL: "", RouteAll: false, DirectOverride: true})
	_, _ = svc.FetchFeed(ctx, feedID)
	if proxy1Hits.Load() != 1 {
		t.Fatalf("expected DirectOverride=true to skip fallback proxy, proxy1Hits=%d", proxy1Hits.Load())
	}

	// 3. Queued media job resolves updated proxy2 dynamically when worker runs (not stale snapshot).
	eRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'dyn-img', 'DynImg', '<img src="http://routed.example.invalid/pic.png">')`, feedID)
	entryID, _ := eRes.LastInsertId()

	svc.mediaMu.Lock()
	svc.mediaWorkers = mediaArchiveWorkers // Hold enqueue before workers run
	svc.mediaMu.Unlock()
	svc.enqueueMediaArchive(entryID, false)

	// Switch active proxy to proxy2 BEFORE workers spin up.
	curPolicy.Store(ProxyPolicy{ProxyURL: proxy2.URL, RouteAll: true})
	svc.mediaMu.Lock()
	svc.mediaWorkers = 1
	svc.mediaWG.Add(1)
	go svc.runMediaWorker()
	svc.mediaMu.Unlock()
	svc.Wait()

	if proxy2Hits.Load() != 1 || proxy1Hits.Load() != 1 {
		t.Fatalf("expected queued media job to resolve updated proxy2 dynamically, proxy1=%d proxy2=%d", proxy1Hits.Load(), proxy2Hits.Load())
	}
}

func TestPrunedEntryNoResurrectionAndTimestampHygiene(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`); err != nil {
		t.Fatal(err)
	}

	var xmlPayload atomic.Value
	oldPub := time.Now().UTC().AddDate(0, 0, -200).Format(time.RFC1123Z)
	xmlPayload.Store(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>HygieneFeed</title><link>https://example.com</link>
<item><guid>old-pruned-1</guid><title>OldPost</title><link>https://example.com/old</link><pubDate>%s</pubDate><description>Old body</description></item>
<item><guid>future-1</guid><title>FuturePost</title><link>https://example.com/future</link><pubDate>Thu, 31 Dec 2099 23:59:59 +0000</pubDate><description>Future body</description></item>
<item><guid>undated-top</guid><title>UndatedTop</title><link>https://example.com/u1</link><description>Top undated</description></item>
<item><guid>undated-second</guid><title>UndatedSecond</title><link>https://example.com/u2</link><description>Second undated</description></item>
</channel></rss>`, oldPub))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		_, _ = w.Write([]byte(xmlPayload.Load().(string)))
	}))
	defer srv.Close()

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'HygieneFeed', ?)`, srv.URL+"/rss")
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	svc := NewService(store, "", true)
	if inserted, err := svc.FetchFeed(ctx, feedID); err != nil || inserted != 4 {
		t.Fatalf("initial FetchFeed inserted=%d err=%v, want 4", inserted, err)
	}

	// Verify future timestamp clamped and undated items preserve feed top-to-bottom order
	var futurePub, u1Pub, u2Pub time.Time
	_ = store.DB.QueryRowContext(ctx, `SELECT published_at FROM entries WHERE feed_id = ? AND guid = 'future-1'`, feedID).Scan(&futurePub)
	_ = store.DB.QueryRowContext(ctx, `SELECT published_at FROM entries WHERE feed_id = ? AND guid = 'undated-top'`, feedID).Scan(&u1Pub)
	_ = store.DB.QueryRowContext(ctx, `SELECT published_at FROM entries WHERE feed_id = ? AND guid = 'undated-second'`, feedID).Scan(&u2Pub)
	if futurePub.After(time.Now().UTC().Add(10 * time.Minute)) {
		t.Fatalf("expected future pubDate clamped near now, got %s", futurePub)
	}
	if !u1Pub.After(u2Pub) {
		t.Fatalf("expected undated-top (%s) newer than undated-second (%s)", u1Pub, u2Pub)
	}

	// Mark old-pruned-1 read and prune (> 30 days)
	if _, err := store.DB.ExecContext(ctx, `UPDATE entries SET is_read = 1 WHERE feed_id = ? AND guid = 'old-pruned-1'`, feedID); err != nil {
		t.Fatal(err)
	}
	pruned, _, err := store.PruneOldEntriesForUser(ctx, 1, 30, 0)
	if err != nil || pruned != 1 {
		t.Fatalf("expected 1 pruned entry, got pruned=%d err=%v", pruned, err)
	}

	// Re-fetch with a brand new item added alongside the still-present old-pruned-1
	xmlPayload.Store(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>HygieneFeed</title><link>https://example.com</link>
<item><guid>brand-new-1</guid><title>BrandNew</title><link>https://example.com/new</link><description>New body</description></item>
<item><guid>old-pruned-1</guid><title>OldPost</title><link>https://example.com/old</link><pubDate>%s</pubDate><description>Old body</description></item>
</channel></rss>`, oldPub))

	if inserted, err := svc.FetchFeedWithOptions(ctx, feedID, FetchOptions{IgnoreCache: true}); err != nil || inserted != 1 {
		t.Fatalf("expected only brand-new-1 inserted (old-pruned-1 must not resurrect), got inserted=%d err=%v", inserted, err)
	}
	var oldExists int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE feed_id = ? AND guid = 'old-pruned-1'`, feedID).Scan(&oldExists)
	if oldExists != 0 {
		t.Fatalf("pruned entry resurrected after refetch!")
	}
}

func TestExtractEnclosurePrioritizesAudioThenVideo(t *testing.T) {
	itemAudio := &gofeed.Item{
		Enclosures: []*gofeed.Enclosure{
			{URL: "https://cdn.example.com/cover.jpg", Type: "image/jpeg", Length: "1234"},
			{URL: "https://cdn.example.com/ep1.mp3?token=1", Type: "audio/mpeg", Length: "56789"},
		},
	}
	u, typ, length := extractEnclosure(itemAudio)
	if u != "https://cdn.example.com/ep1.mp3?token=1" || typ != "audio/mpeg" || length != 56789 {
		t.Fatalf("expected audio enclosure chosen, got url=%q type=%q len=%d", u, typ, length)
	}

	itemVideo := &gofeed.Item{
		Enclosures: []*gofeed.Enclosure{
			{URL: "https://cdn.example.com/poster.png", Type: "image/png", Length: "100"},
			{URL: "https://cdn.example.com/clip.mp4", Type: "application/octet-stream", Length: "9999"},
		},
	}
	u, _, length = extractEnclosure(itemVideo)
	if u != "https://cdn.example.com/clip.mp4" || length != 9999 {
		t.Fatalf("expected video enclosure chosen over image, got url=%q len=%d", u, length)
	}

	itemImgOnly := &gofeed.Item{
		Enclosures: []*gofeed.Enclosure{
			{URL: "https://cdn.example.com/only.jpg", Type: "image/jpeg", Length: "42"},
		},
	}
	u, typ, length = extractEnclosure(itemImgOnly)
	if u != "https://cdn.example.com/only.jpg" || typ != "image/jpeg" || length != 42 {
		t.Fatalf("expected fallback image enclosure preserved, got url=%q type=%q len=%d", u, typ, length)
	}
}

func TestResolveHTMLRelativeURLsPreservesFragmentLinks(t *testing.T) {
	raw := `<p><a href="#fn1">Footnote</a> and <a href="./next">Next</a></p>`
	got := resolveHTMLRelativeURLs(raw, "https://example.com/posts/hello/")
	if !strings.Contains(got, `href="#fn1"`) {
		t.Fatalf("expected fragment-only anchor preserved, got %q", got)
	}
	if !strings.Contains(got, `href="https://example.com/posts/hello/next"`) {
		t.Fatalf("expected relative link resolved, got %q", got)
	}
}

func TestResolveHTMLRelativeURLsPreservesEmptyMediaAttrs(t *testing.T) {
	raw := `<p><img src="" data-src="https://cdn.example.com/a.jpg"><video poster="" controls></video></p>`
	got := resolveHTMLRelativeURLs(raw, "https://example.com/posts/hello/")
	if strings.Contains(got, `src="https://example.com/posts/hello/"`) {
		t.Fatalf("expected empty img src preserved instead of rewritten to article URL, got %q", got)
	}
	if strings.Contains(got, `poster="https://example.com/posts/hello/"`) {
		t.Fatalf("expected empty video poster preserved instead of rewritten to article URL, got %q", got)
	}
}
