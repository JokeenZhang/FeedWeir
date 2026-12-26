package fetcher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
)

func TestCrossFeedURLDedupScenarios(t *testing.T) {
	var mu sync.Mutex
	rssByPath := make(map[string]string)
	var webhooks []map[string]any
	var fulltextHits int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/hook":
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			webhooks = append(webhooks, p)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case strings.HasPrefix(r.URL.Path, "/article/"):
			mu.Lock()
			fulltextHits++
			mu.Unlock()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, `<html><body><article><h1>Full</h1><p>Extracted fulltext body content for verification purposes.</p></article></body></html>`)
		default:
			mu.Lock()
			body := rssByPath[r.URL.Path]
			mu.Unlock()
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			_, _ = fmt.Fprint(w, body)
		}
	}))
	defer srv.Close()

	setRSS := func(path string, items string) {
		mu.Lock()
		rssByPath[path] = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>%s</title><link>%s</link>%s</channel></rss>`, path, srv.URL, items)
		mu.Unlock()
	}

	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var logBuf bytes.Buffer
	applog.Init("info", "json", &logBuf)
	t.Cleanup(func() {
		applog.Init("info", "text", os.Stderr)
	})

	if _, err := store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'alice', 'h', 'admin'), (2, 'bob', 'h', 'user')`); err != nil {
		t.Fatal(err)
	}
	insertFeed := func(userID int64, title, path string, autoFT int, archived bool, unsub bool) int64 {
		var archArg, unsubArg any
		if archived {
			archArg = time.Now().UTC()
		}
		if unsub {
			unsubArg = time.Now().UTC()
		}
		res, e := store.DB.ExecContext(ctx, `
			INSERT INTO feeds(user_id, title, feed_url, auto_fulltext, archived_at, unsubscribed_at)
			VALUES (?, ?, ?, ?, ?, ?)
		`, userID, title, srv.URL+path, autoFT, archArg, unsubArg)
		if e != nil {
			t.Fatal(e)
		}
		id, _ := res.LastInsertId()
		return id
	}

	feedA := insertFeed(1, "FeedA", "/a.xml", 0, false, false)
	feedB := insertFeed(1, "FeedB", "/b.xml", 1, false, false)
	feedArchived := insertFeed(1, "FeedLowNoise", "/low.xml", 0, true, false)
	feedUnsub := insertFeed(1, "FeedUnsub", "/unsub.xml", 0, false, true)
	feedBob := insertFeed(2, "BobFeed", "/bob.xml", 0, false, false)
	clipperID, err := store.EnsureClipperFeed(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}

	svc := NewService(store, "", true)

	// Scenario 9 (D3=A): toggle OFF -> A ingests article (hash must still be stored) -> turn ON -> B immediately hits.
	setRSS("/a.xml", `<item><guid>a-toggle</guid><title>After Toggle</title><link>http://example.com:80/toggle/?b=2&amp;a=1&amp;utm_source=a#sec1</link><description>d</description></item>`)
	if _, err := svc.FetchFeed(ctx, feedA); err != nil {
		t.Fatal(err)
	}
	var toggleHash string
	if err := store.DB.QueryRowContext(ctx, `SELECT canonical_url_hash FROM entries WHERE feed_id = ? AND guid = 'a-toggle'`, feedA).Scan(&toggleHash); err != nil || toggleHash == "" {
		t.Fatalf("expected hash stored while toggle OFF (D3=A), got %q err=%v", toggleHash, err)
	}
	if err := store.UpdateSettingsForUser(ctx, 1, true, map[string]string{"cross_feed_dedup_enabled": "true"}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSettingsForUser(ctx, 2, false, map[string]string{"cross_feed_dedup_enabled": "true"}); err != nil {
		t.Fatal(err)
	}

	// Seed exclusions (scenario 6) + old window (scenario 4) + RFC3339 'T' within window + single-param query.
	now := time.Now().UTC()
	seedEntry := func(userID int64, feedID any, guid, rawURL string, createdAt string, pubAt time.Time, archived bool) {
		var archArg any
		if archived {
			archArg = now
		}
		_, e := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, url, canonical_url_hash, created_at, published_at, archived_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, userID, feedID, guid, guid, rawURL, db.CanonicalEntryDedupHash(rawURL), createdAt, pubAt, archArg)
		if e != nil {
			t.Fatal(e)
		}
	}
	recentRFC := now.Add(-2 * 24 * time.Hour).Format(time.RFC3339)
	oldSQL := now.Add(-8 * 24 * time.Hour).Format("2006-01-02 15:04:05")
	seedEntry(1, feedArchived, "ex-low", "https://example.com/from-low", recentRFC, now, false)
	seedEntry(1, feedUnsub, "ex-unsub", "https://example.com/from-unsub", recentRFC, now, false)
	seedEntry(1, clipperID, "ex-clip", "https://example.com/from-clip", recentRFC, now, false)
	seedEntry(1, feedA, "ex-folded", "https://example.com/from-folded", recentRFC, now, true)
	seedEntry(1, nil, "ex-orphan", "https://example.com/from-orphan", recentRFC, now, false)
	seedEntry(1, feedA, "win-old", "https://example.com/window-old", oldSQL, now, false)
	seedEntry(1, feedA, "win-rfc-oldpub", "https://example.com/window-in", recentRFC, now.Add(-15*24*time.Hour), false)
	seedEntry(1, feedA, "q-enc", "https://example.com/search?q=a%20b", recentRFC, now, false)
	seedEntry(1, feedA, "home-a", "https://example.com/", recentRFC, now, false)
	seedEntry(1, feedA, "spa-a", "https://example.com/#/post-1", recentRFC, now, false)
	seedEntry(1, feedA, "gh-a", "https://github.com/org/repo/blob/Main/README.md", recentRFC, now, false)
	seedEntry(1, feedA, "id-a", "https://news.ycombinator.com/item?id=1", recentRFC, now, false)
	seedEntry(1, feedA, "prot-a", "https://example.com/protected-rule", recentRFC, now, false)
	seedEntry(1, feedA, "shared-u", "https://example.com/shared-user", recentRFC, now, false)
	seedEntry(1, feedA, "side-fx", srv.URL+"/article/dup-fx?utm_source=a", recentRFC, now, false)

	// Add ingest rule protecting "PROTECTED_MATCH" with ReadLater + Tags + Webhook.
	if _, err := store.CreateIngestRule(ctx, 1, db.IngestRule{
		Name:            "Protect dup",
		ScopeType:       "feed",
		ScopeID:         feedB,
		MatchField:      "title",
		MatchType:       "contains",
		Pattern:         "PROTECTED_MATCH",
		ActionReadLater: true,
		ActionPinMedia:  true,
		ActionTags:      []string{"必读"},
		WebhookURL:      srv.URL + "/hook",
		WebhookFormat:   "json",
		Enabled:         true,
	}); err != nil {
		t.Fatal(err)
	}

	// Secret query param token must never appear in dedup logs.
	secretQueryTok := "SECRET_DEDUP_QUERY_TOKEN_999"
	setRSS("/b.xml", strings.Join([]string{
		fmt.Sprintf(`<item><guid>b-toggle</guid><title>B Toggle</title><link>https://example.com:443/toggle?a=1&amp;fbclid=%s&amp;b=2#h2</link><description>d</description></item>`, secretQueryTok),
		`<item><guid>b-qenc</guid><title>B QEnc</title><link>https://example.com/search?q=a+b&amp;utm_medium=rss</link><description>d</description></item>`,
		`<item><guid>b-win-in</guid><title>B Win In</title><link>https://example.com/window-in</link><description>d</description></item>`,
		`<item><guid>b-win-old</guid><title>B Win Old</title><link>https://example.com/window-old</link><description>d</description></item>`,
		`<item><guid>b-ex-low</guid><title>B Low</title><link>https://example.com/from-low</link><description>d</description></item>`,
		`<item><guid>b-ex-unsub</guid><title>B Unsub</title><link>https://example.com/from-unsub</link><description>d</description></item>`,
		`<item><guid>b-ex-clip</guid><title>B Clip</title><link>https://example.com/from-clip</link><description>d</description></item>`,
		`<item><guid>b-ex-folded</guid><title>B Folded</title><link>https://example.com/from-folded</link><description>d</description></item>`,
		`<item><guid>b-ex-orphan</guid><title>B Orphan</title><link>https://example.com/from-orphan</link><description>d</description></item>`,
		`<item><guid>b-home</guid><title>B Home</title><link>https://example.com?utm_source=hn</link><description>d</description></item>`,
		`<item><guid>b-spa</guid><title>B SPA</title><link>https://example.com/#/post-2</link><description>d</description></item>`,
		`<item><guid>b-gh</guid><title>B GH</title><link>https://github.com/org/repo/blob/main/README.md</link><description>d</description></item>`,
		`<item><guid>b-id</guid><title>B ID</title><link>https://news.ycombinator.com/item?id=2</link><description>d</description></item>`,
		`<item><guid>b-prot</guid><title>PROTECTED_MATCH Article</title><link>https://example.com/protected-rule</link><description>d</description></item>`,
		fmt.Sprintf(`<item><guid>b-fx</guid><title>B FX</title><link>%s/article/dup-fx?fbclid=z</link><description>d</description></item>`, srv.URL),
	}, "\n"))

	if _, err := svc.FetchFeed(ctx, feedB); err != nil {
		t.Fatal(err)
	}
	svc.Wait()

	assertRead := func(feedID int64, guid string, wantRead int) {
		t.Helper()
		var got int
		var readUpdatedAt any
		if err := store.DB.QueryRowContext(ctx, `SELECT is_read, read_updated_at FROM entries WHERE feed_id = ? AND guid = ?`, feedID, guid).Scan(&got, &readUpdatedAt); err != nil {
			t.Fatalf("query %s: %v", guid, err)
		}
		if got != wantRead {
			t.Fatalf("entry %s: is_read=%d, want %d", guid, got, wantRead)
		}
		if wantRead == 1 && readUpdatedAt == nil {
			t.Fatalf("entry %s: expected read_updated_at set", guid)
		}
	}

	// Hits
	assertRead(feedB, "b-toggle", 1)
	assertRead(feedB, "b-qenc", 1)
	assertRead(feedB, "b-win-in", 1)
	assertRead(feedB, "b-fx", 1)

	// Non-hits (window, exclusions, bare home/SPA/case/id, protected rule)
	for _, guid := range []string{
		"b-win-old", "b-ex-low", "b-ex-unsub", "b-ex-clip", "b-ex-folded", "b-ex-orphan",
		"b-home", "b-spa", "b-gh", "b-id", "b-prot",
	} {
		assertRead(feedB, guid, 0)
	}

	// Verify auto_fulltext still ran on b-fx and webhook ran on b-prot.
	mu.Lock()
	ftCount := fulltextHits
	whCount := len(webhooks)
	mu.Unlock()
	if ftCount == 0 {
		t.Fatalf("expected auto_fulltext preserved for duplicate entry b-fx")
	}
	if whCount != 1 {
		t.Fatalf("expected webhook preserved for b-prot, got %d", whCount)
	}

	// Verify retention asymmetry (D2=A): read=7d, unread=180d -> duplicate b-fx (read) with old published_at is pruned, b-prot stays.
	if err := store.UpdateSettingsForUser(ctx, 1, true, map[string]string{
		"user_retention_days":        "7",
		"user_unread_retention_days": "180",
	}); err != nil {
		t.Fatal(err)
	}
	_, _ = store.DB.ExecContext(ctx, `UPDATE entries SET published_at = ? WHERE feed_id = ? AND guid IN ('b-fx', 'b-prot')`, now.Add(-10*24*time.Hour), feedB)
	if _, _, err := store.PruneOldEntriesForUser(ctx, 1, 7, 180); err != nil {
		t.Fatal(err)
	}
	var prunedFx, keptProt int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE feed_id = ? AND guid = 'b-fx'`, feedB).Scan(&prunedFx)
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE feed_id = ? AND guid = 'b-prot'`, feedB).Scan(&keptProt)
	if prunedFx != 0 || keptProt != 1 {
		t.Fatalf("expected unprotected read duplicate pruned (0) and protected kept (1), got %d/%d", prunedFx, keptProt)
	}

	// Scenario 6 (reverse): low-noise feed ingesting an active feed's URL must NOT be marked read.
	setRSS("/low.xml", `<item><guid>low-new</guid><title>Low Noise New</title><link>https://example.com/shared-user</link><description>d</description></item>`)
	if _, err := svc.FetchFeed(ctx, feedArchived); err != nil {
		t.Fatal(err)
	}
	assertRead(feedArchived, "low-new", 0)

	// Scenario 7: multi-user strict isolation (Bob must remain unread).
	setRSS("/bob.xml", `<item><guid>bob-new</guid><title>Bob Entry</title><link>https://example.com/shared-user</link><description>d</description></item>`)
	if _, err := svc.FetchFeed(ctx, feedBob); err != nil {
		t.Fatal(err)
	}
	assertRead(feedBob, "bob-new", 0)

	// Scenario 8: INSERT OR IGNORE conflict (existing unread GUID) must not change state, sync_seq, or emit fake log.
	var seqBefore int64
	_ = store.DB.QueryRowContext(ctx, `SELECT sync_seq FROM entries WHERE feed_id = ? AND guid = 'b-ex-low'`, feedB).Scan(&seqBefore)
	logsBefore := logBuf.String()
	if _, err := svc.FetchFeedWithOptions(ctx, feedB, FetchOptions{IgnoreCache: true}); err != nil {
		t.Fatal(err)
	}
	var seqAfter int64
	_ = store.DB.QueryRowContext(ctx, `SELECT sync_seq FROM entries WHERE feed_id = ? AND guid = 'b-ex-low'`, feedB).Scan(&seqAfter)
	if seqAfter != seqBefore {
		t.Fatalf("expected sync_seq unchanged on INSERT OR IGNORE conflict, before=%d after=%d", seqBefore, seqAfter)
	}
	assertRead(feedB, "b-ex-low", 0)
	if strings.Contains(logBuf.String()[len(logsBefore):], "cross-feed duplicate marked read") {
		t.Fatalf("unexpected fake dedup log on INSERT OR IGNORE conflict")
	}

	// Scenario 5: concurrent dual-feed fetch via RefreshFeedsConcurrent (1 unread + 1 read, no deadlock).
	setRSS("/a.xml", `<item><guid>race-a</guid><title>Race</title><link>https://example.com/race-item</link><description>d</description></item>`)
	setRSS("/b.xml", `<item><guid>race-b</guid><title>Race</title><link>https://example.com/race-item?utm_source=b</link><description>d</description></item>`)
	svc.RefreshFeedsConcurrent(ctx, []int64{feedA, feedB}, 2)
	var readSum, rowCnt int
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(is_read), 0) FROM entries WHERE user_id = 1 AND guid IN ('race-a', 'race-b')`).Scan(&rowCnt, &readSum); err != nil {
		t.Fatal(err)
	}
	if rowCnt != 2 || readSum != 1 {
		t.Fatalf("expected exactly 2 entries with 1 unread + 1 read after concurrent fetch, got count=%d readSum=%d", rowCnt, readSum)
	}

	// Scenario 10: logs must never leak raw URL query tokens.
	if strings.Contains(logBuf.String(), secretQueryTok) {
		t.Fatalf("fetcher log leaked raw query token %q", secretQueryTok)
	}
}
