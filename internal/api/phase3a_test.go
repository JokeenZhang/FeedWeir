package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/opml"
)

func TestOPMLDeferredUnsubscribedAndBatchResubscribe(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, bobTok, bobID := setupTwoUsersForPhaseD(t)

	// Create 3 feeds and unsubscribe each with a different cleanup mode (none, unprotected, all).
	var feedIDs []int64
	modes := []struct {
		title   string
		url     string
		cleanup string
	}{
		{"UnsubNone", "https://example.com/unsub-none.xml", "none"},
		{"UnsubUnprotected", "https://example.com/unsub-unprot.xml", "unprotected"},
		{"UnsubAll", "https://example.com/unsub-all.xml", "all"},
	}
	for _, m := range modes {
		fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, ?, ?)`, adminID, m.title, m.url)
		if err != nil {
			t.Fatal(err)
		}
		fid, _ := fRes.LastInsertId()
		feedIDs = append(feedIDs, fid)
		resp := doBearerJSON(t, http.MethodDelete, fmt.Sprintf("%s/api/feeds/%d?cleanup=%s", srv.URL, fid, m.cleanup), adminTok, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("delete feed cleanup=%s failed: %d", m.cleanup, resp.StatusCode)
		}
	}

	hist, err := store.ListUnsubscribedFeedHistory(ctx, adminID)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 3 {
		t.Fatalf("expected 3 unsubscribed history records, got %+v", hist)
	}
	// Cross-user isolation: Bob has zero unsubscribed history from admin.
	bobHist, err := store.ListUnsubscribedFeedHistory(ctx, bobID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bobHist) != 0 {
		t.Fatalf("expected empty unsubscribed history for bob, got %+v", bobHist)
	}

	// OPML import skips non-http(s) xmlUrl cleanly and preserves valid ones.
	opmlDoc := `<?xml version="1.0" encoding="UTF-8"?>
<opml version="2.0">
  <head><title>Test</title></head>
  <body>
    <outline text="Tech" title="Tech">
      <outline type="rss" text="BadScheme" title="BadScheme" xmlUrl="javascript:alert(1)" />
      <outline type="rss" text="FreshOne" title="FreshOne" xmlUrl="https://example.com/fresh.xml" htmlUrl="https://example.com" />
      <outline type="rss" text="UnsubNone" title="UnsubNone" xmlUrl="HTTPS://EXAMPLE.COM/unsub-none.xml/" htmlUrl="javascript:alert(2)" />
      <outline type="rss" text="UnsubUnprotected" title="UnsubUnprotected" xmlUrl="https://example.com/unsub-unprot.xml" />
      <outline type="rss" text="UnsubAll" title="UnsubAll" xmlUrl="https://example.com/unsub-all.xml" />
    </outline>
  </body>
</opml>`

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/opml/import?defer_unsubscribed=true", strings.NewReader(opmlDoc))
	req.Header.Set("Authorization", "Bearer "+adminTok)
	req.Header.Set("Content-Type", "application/xml")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var importRes opml.ImportResult
	_ = json.NewDecoder(resp.Body).Decode(&importRes)
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK || importRes.ImportedFeeds != 1 || importRes.RestoredFeeds != 0 || importRes.SkippedFeeds != 1 || len(importRes.UnsubscribedCandidates) != 3 {
		t.Fatalf("expected 1 imported, 1 skipped bad scheme & 3 deferred candidates, got status=%d %+v", resp.StatusCode, importRes)
	}
	if importRes.UnsubscribedCandidates[0].SiteURL != "" {
		t.Fatalf("expected javascript: htmlUrl stripped from candidate site_url, got %q", importRes.UnsubscribedCandidates[0].SiteURL)
	}

	// Confirm the soft-unsubscribed feed ("UnsubNone") stayed unsubscribed before user confirmation.
	var unsubCount int
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE id = ? AND unsubscribed_at IS NOT NULL`, feedIDs[0]).Scan(&unsubCount); err != nil || unsubCount != 1 {
		t.Fatalf("expected UnsubNone feed to remain unsubscribed, count=%d err=%v", unsubCount, err)
	}

	// Atomic rollback: batch resubscribe containing a valid item + an invalid URL must commit zero changes.
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/feeds/resubscribe-batch", bobTok, map[string]any{
		"items": []map[string]any{
			{"feed_url": "https://bob-atomic.example/rss", "title": "ShouldRollback", "folder_name": "RollbackFolder"},
			{"feed_url": "not-a-valid-url"},
		},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid feed_url in resubscribe-batch, got %d", resp.StatusCode)
	}
	var bobFeedCount, bobFolderCount int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE user_id = ?`, bobID).Scan(&bobFeedCount)
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM folders WHERE user_id = ? AND name = 'RollbackFolder'`, bobID).Scan(&bobFolderCount)
	if bobFeedCount != 0 || bobFolderCount != 0 {
		t.Fatalf("expected atomic rollback for bob, got feeds=%d folders=%d", bobFeedCount, bobFolderCount)
	}

	// User chooses to resubscribe 2 of the 3 deferred feeds (UnsubNone + UnsubAll).
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/feeds/resubscribe-batch", adminTok, map[string]any{
		"items": []opml.UnsubscribedCandidate{
			importRes.UnsubscribedCandidates[0],
			importRes.UnsubscribedCandidates[2],
		},
	})
	var batchRes struct {
		ImportedFeeds int     `json:"imported_feeds"`
		RestoredFeeds int     `json:"restored_feeds"`
		SkippedFeeds  int     `json:"skipped_feeds"`
		FeedIDs       []int64 `json:"feed_ids"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&batchRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || batchRes.RestoredFeeds != 1 || batchRes.ImportedFeeds != 1 || len(batchRes.FeedIDs) != 2 {
		t.Fatalf("expected 1 restored + 1 imported from batch resubscribe, got status=%d %+v", resp.StatusCode, batchRes)
	}

	// Only UnsubUnprotected should remain in unsubscribed_feed_history.
	histAfter, err := store.ListUnsubscribedFeedHistory(ctx, adminID)
	if err != nil {
		t.Fatal(err)
	}
	if len(histAfter) != 1 {
		t.Fatalf("expected 1 remaining unsubscribed history record, got %+v", histAfter)
	}
}

func TestRefreshStatusAndInitialFetchMaxEntries(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, bobTok, _ := setupTwoUsersForPhaseD(t)

	// RSS server serving 4 items on first fetch, 5 items on second fetch.
	var fetchRound atomic.Int32
	rssSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round := fetchRound.Add(1)
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		extraItem := ""
		if round >= 2 {
			extraItem = `<item><title>Item 5</title><guid>g-5</guid><link>https://example.com/5</link><pubDate>Fri, 18 Dec 2026 12:00:00 GMT</pubDate></item>`
		}
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>CapFeed</title><link>https://example.com</link>
%s
<item><title>Item 1 Oldest</title><guid>g-1</guid><link>https://example.com/1</link><pubDate>Mon, 14 Dec 2026 12:00:00 GMT</pubDate></item>
<item><title>Item 4 Newest</title><guid>g-4</guid><link>https://example.com/4</link><pubDate>Thu, 17 Dec 2026 12:00:00 GMT</pubDate></item>
<item><title>Item 2</title><guid>g-2</guid><link>https://example.com/2</link><pubDate>Tue, 15 Dec 2026 12:00:00 GMT</pubDate></item>
<item><title>Item 3</title><guid>g-3</guid><link>https://example.com/3</link><pubDate>Wed, 16 Dec 2026 12:00:00 GMT</pubDate></item>
</channel></rss>`, extraItem)
	}))
	defer rssSrv.Close()

	// Non-admin cannot change global initial_fetch_max_entries.
	resp := doBearerJSON(t, http.MethodPut, srv.URL+"/api/settings", bobTok, map[string]any{
		"settings": map[string]string{"initial_fetch_max_entries": "5"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin initial_fetch_max_entries update, got %d", resp.StatusCode)
	}

	// Set initial_fetch_max_entries = 2.
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/settings", adminTok, map[string]any{
		"settings": map[string]string{"initial_fetch_max_entries": "2"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set initial_fetch_max_entries=2 failed: %d", resp.StatusCode)
	}
	// Reject out-of-range values.
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/settings", adminTok, map[string]any{
		"settings": map[string]string{"initial_fetch_max_entries": "9999"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range initial_fetch_max_entries, got %d", resp.StatusCode)
	}

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'CapFeed', ?)`, adminID, rssSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	// Start async refresh-all and wait for GET /api/feeds/refresh-status to complete.
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/feeds/refresh-all", adminTok, nil)
	var refreshStart struct {
		Queued int `json:"queued"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&refreshStart)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || refreshStart.Queued != 1 {
		t.Fatalf("expected queued=1 from refresh-all, got status=%d %+v", resp.StatusCode, refreshStart)
	}

	deadline := time.Now().Add(5 * time.Second)
	var finalStatus struct {
		Running    bool `json:"running"`
		Total      int  `json:"total"`
		Completed  int  `json:"completed"`
		Succeeded  int  `json:"succeeded"`
		Failed     int  `json:"failed"`
		NewEntries int  `json:"new_entries"`
	}
	for time.Now().Before(deadline) {
		r := doBearerJSON(t, http.MethodGet, srv.URL+"/api/feeds/refresh-status", adminTok, nil)
		_ = json.NewDecoder(r.Body).Decode(&finalStatus)
		r.Body.Close()
		if !finalStatus.Running && finalStatus.Completed == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if finalStatus.Running || finalStatus.Completed != 1 || finalStatus.Succeeded != 1 || finalStatus.NewEntries != 2 {
		t.Fatalf("expected initial fetch capped at 2 newest entries, got status=%+v", finalStatus)
	}

	// Admin refresh status must stay isolated from Bob.
	rBobStatus := doBearerJSON(t, http.MethodGet, srv.URL+"/api/feeds/refresh-status", bobTok, nil)
	var bobStatus struct {
		Running bool `json:"running"`
		Total   int  `json:"total"`
	}
	_ = json.NewDecoder(rBobStatus.Body).Decode(&bobStatus)
	rBobStatus.Body.Close()
	if rBobStatus.StatusCode != http.StatusOK || bobStatus.Running || bobStatus.Total != 0 {
		t.Fatalf("expected idle zero refresh status for bob, got %+v", bobStatus)
	}

	// Verify the 2 inserted items are specifically Item 3 and Item 4 (newest by date).
	rows, err := store.DB.QueryContext(ctx, `SELECT guid FROM entries WHERE feed_id = ? ORDER BY guid ASC`, feedID)
	if err != nil {
		t.Fatal(err)
	}
	var guids []string
	for rows.Next() {
		var g string
		_ = rows.Scan(&g)
		guids = append(guids, g)
	}
	rows.Close()
	if len(guids) != 2 || guids[0] != "g-3" || guids[1] != "g-4" {
		t.Fatalf("expected newest guids [g-3 g-4], got %+v", guids)
	}

	// Subsequent refresh (now last_fetched_at != NULL) must NOT cap historical remaining items + Item 5 -> +3 entries = 5 total.
	resp = doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/feeds/%d/refresh", srv.URL, feedID), adminTok, nil)
	var singleRes struct {
		Inserted int `json:"inserted"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&singleRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || singleRes.Inserted != 3 {
		t.Fatalf("expected subsequent refresh to insert remaining 3 items, got status=%d %+v", resp.StatusCode, singleRes)
	}
}

func TestFeedBackfillFulltext(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, bobTok, _ := setupTwoUsersForPhaseD(t)

	articleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><title>Article</title></head><body><article><h1>Loaded Heading</h1><p>This is a full extracted article body for %s with enough content to satisfy readability extraction cleanly and reliably across runs.</p><p>Second paragraph provides additional readable prose so readability extracts the full article body without falling short.</p></article></body></html>`, r.URL.Path)
	}))
	defer articleSrv.Close()

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'BackfillFeed', 'https://example.com/bf.xml')`, adminID)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	// Entry 1: unread, no fulltext -> SHOULD be backfilled.
	e1Res, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, url, is_read, has_fulltext) VALUES (?, ?, 'bf-1', 'Unread1', ?, 0, 0)`, adminID, feedID, articleSrv.URL+"/a1")
	e1ID, _ := e1Res.LastInsertId()
	// Entry 2: already read, no fulltext -> should NOT be queued.
	e2Res, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, url, is_read, has_fulltext) VALUES (?, ?, 'bf-2', 'Read2', ?, 1, 0)`, adminID, feedID, articleSrv.URL+"/a2")
	e2ID, _ := e2Res.LastInsertId()
	// Entry 3: unread, already has_fulltext -> should NOT be queued.
	e3Res, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, url, is_read, has_fulltext, fulltext_html) VALUES (?, ?, 'bf-3', 'Done3', ?, 0, 1, '<p>existing</p>')`, adminID, feedID, articleSrv.URL+"/a3")
	e3ID, _ := e3Res.LastInsertId()

	// Cross-user isolation: Bob gets 404; invalid limit gets 400.
	rBob := doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/feeds/%d/backfill-fulltext?limit=5", srv.URL, feedID), bobTok, nil)
	rBob.Body.Close()
	if rBob.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for bob on backfill-fulltext, got %d", rBob.StatusCode)
	}
	rBadLim := doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/feeds/%d/backfill-fulltext?limit=0", srv.URL, feedID), adminTok, nil)
	rBadLim.Body.Close()
	if rBadLim.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for limit=0 on backfill-fulltext, got %d", rBadLim.StatusCode)
	}

	// Admin queues backfill.
	resp := doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/feeds/%d/backfill-fulltext?limit=5", srv.URL, feedID), adminTok, nil)
	var bfRes struct {
		Queued         int  `json:"queued"`
		AlreadyRunning bool `json:"already_running"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&bfRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || bfRes.Queued != 1 || bfRes.AlreadyRunning {
		t.Fatalf("expected queued=1 from backfill-fulltext, got status=%d %+v", resp.StatusCode, bfRes)
	}

	// Wait for Entry 1 has_fulltext = 1.
	deadline := time.Now().Add(5 * time.Second)
	var hasFT1 int
	var ftHTML1 string
	for time.Now().Before(deadline) {
		_ = store.DB.QueryRowContext(ctx, `SELECT has_fulltext, fulltext_html FROM entries WHERE id = ?`, e1ID).Scan(&hasFT1, &ftHTML1)
		if hasFT1 == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if hasFT1 != 1 || !strings.Contains(ftHTML1, "full extracted article body") {
		t.Fatalf("expected e1 backfilled with extracted fulltext, got has_fulltext=%d html=%q", hasFT1, ftHTML1)
	}

	var hasFT2, hasFT3 int
	var ftHTML3 string
	_ = store.DB.QueryRowContext(ctx, `SELECT has_fulltext FROM entries WHERE id = ?`, e2ID).Scan(&hasFT2)
	_ = store.DB.QueryRowContext(ctx, `SELECT has_fulltext, fulltext_html FROM entries WHERE id = ?`, e3ID).Scan(&hasFT3, &ftHTML3)
	if hasFT2 != 0 || hasFT3 != 1 || ftHTML3 != "<p>existing</p>" {
		t.Fatalf("expected e2 untouched (0) and e3 untouched (<p>existing</p>), got e2=%d e3=%d (%q)", hasFT2, hasFT3, ftHTML3)
	}

	// Wait for the background worker to exit its pacing sleep, then verify
	// no remaining unread entries without fulltext -> 200 {queued: 0, already_running: false}.
	var (
		emptyStatus int
		emptyRes    struct {
			Queued         int  `json:"queued"`
			AlreadyRunning bool `json:"already_running"`
		}
	)
	emptyDeadline := time.Now().Add(3 * time.Second)
	for {
		emptyRes = struct {
			Queued         int  `json:"queued"`
			AlreadyRunning bool `json:"already_running"`
		}{}
		rEmpty := doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/feeds/%d/backfill-fulltext?limit=5", srv.URL, feedID), adminTok, nil)
		emptyStatus = rEmpty.StatusCode
		_ = json.NewDecoder(rEmpty.Body).Decode(&emptyRes)
		rEmpty.Body.Close()
		if emptyStatus != http.StatusAccepted || !emptyRes.AlreadyRunning || time.Now().After(emptyDeadline) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if emptyStatus != http.StatusOK || emptyRes.AlreadyRunning || emptyRes.Queued != 0 {
		t.Fatalf("expected 200 queued=0 already_running=false when no pending unread entries remain, got status=%d %+v", emptyStatus, emptyRes)
	}
}
