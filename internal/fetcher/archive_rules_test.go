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

	"github.com/feedweir/feedweir/internal/db"
)

func TestFetchFeedAutoArchiveRulesSkipFulltext(t *testing.T) {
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

	var normalPostHits atomic.Int32
	var noisePostHits atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed.xml":
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Rule Test Feed</title><link>%s</link>
<item><guid>noise-1</guid><title>[Sponsored] Buy Widgets Now</title><link>%s/noise</link><description>Short ad copy.</description></item>
<item><guid>good-1</guid><title>Deep Dive into SQLite</title><link>%s/good</link><description>Technical article intro.</description></item>
</channel></rss>`, srvURL, srvURL, srvURL)
		case "/noise":
			noisePostHits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<html><body><article><h1>Sponsored</h1><p>This fulltext page should NOT be fetched automatically when archived by rule.</p></article></body></html>`)
		case "/good":
			normalPostHits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<html><body><article><h1>Deep Dive into SQLite</h1><p>This is a full article paragraph extracted cleanly by readability engine with sufficient text length for detection.</p><p>Second paragraph ensures readability accepts this main content container reliably.</p></article></body></html>`)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	res, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url, auto_fulltext) VALUES (1, 'Rule Test Feed', ?, 1)`, srv.URL+"/feed.xml")
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := res.LastInsertId()

	_, err = store.CreateFeedArchiveRule(ctx, 1, feedID, db.FeedArchiveRule{
		Name:       "Skip Sponsored",
		MatchField: "title",
		MatchType:  "keywords",
		Pattern:    "sponsored",
		MarkRead:   true,
		Enabled:    true,
	})
	if err != nil {
		t.Fatal(err)
	}

	svc := NewService(store, "", true)
	inserted, err := svc.FetchFeed(ctx, feedID)
	if err != nil {
		t.Fatalf("FetchFeed failed: %v", err)
	}
	if inserted != 2 {
		t.Fatalf("expected 2 inserted entries, got %d", inserted)
	}
	if noisePostHits.Load() != 0 {
		t.Fatalf("expected auto-archived entry to skip auto-fulltext, got %d HTTP hits", noisePostHits.Load())
	}
	if normalPostHits.Load() != 1 {
		t.Fatalf("expected normal entry to fetch auto-fulltext once, got %d HTTP hits", normalPostHits.Load())
	}

	active, activeTotal, err := store.ListEntries(ctx, db.EntryFilter{UserID: 1, Scope: "feed", TargetID: feedID})
	if err != nil || activeTotal != 1 || len(active) != 1 || active[0].GUID != "good-1" || !active[0].HasFulltext || active[0].IsRead {
		t.Fatalf("unexpected active entries: total=%d entries=%+v err=%v", activeTotal, active, err)
	}

	archived, archivedTotal, err := store.ListEntries(ctx, db.EntryFilter{UserID: 1, Scope: "feed", TargetID: feedID, ArchivedOnly: true})
	if err != nil || archivedTotal != 1 || len(archived) != 1 || archived[0].GUID != "noise-1" || !archived[0].IsArchived || !archived[0].IsRead || archived[0].HasFulltext {
		t.Fatalf("unexpected archived entries: total=%d entries=%+v err=%v", archivedTotal, archived, err)
	}
}
