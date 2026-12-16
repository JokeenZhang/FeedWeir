package opml

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/feedweir/feedweir/internal/db"
)

func TestOPMLImportExportRoundTrip(t *testing.T) {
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

	sample := `<?xml version="1.0" encoding="UTF-8"?>
<opml version="2.0">
  <head><title>RSS Reader Export</title></head>
  <body>
    <outline text="技术" title="技术">
      <outline text="少数派" title="少数派" type="rss" xmlUrl="https://sspai.com/feed" htmlUrl="https://sspai.com"/>
    </outline>
    <outline text="独立博客" title="独立博客" type="rss" xmlUrl="https://example.com/feed.xml" htmlUrl="https://example.com"/>
  </body>
</opml>`

	res, err := Import(ctx, store, 1, strings.NewReader(sample))
	if err != nil {
		t.Fatalf("import opml: %v", err)
	}
	if res.ImportedFeeds != 2 || res.CreatedFolders != 1 {
		t.Fatalf("unexpected import result: %+v", res)
	}

	// Re-importing same OPML must deduplicate
	res2, err := Import(ctx, store, 1, strings.NewReader(sample))
	if err != nil {
		t.Fatalf("reimport opml: %v", err)
	}
	if res2.ImportedFeeds != 0 || res2.SkippedFeeds != 2 {
		t.Fatalf("expected deduplication, got %+v", res2)
	}

	out, err := Export(ctx, store, 1)
	if err != nil {
		t.Fatalf("export opml: %v", err)
	}
	xmlStr := string(out)
	if !strings.Contains(xmlStr, `text="技术"`) || !strings.Contains(xmlStr, `https://sspai.com/feed`) || !strings.Contains(xmlStr, `https://example.com/feed.xml`) {
		t.Fatalf("exported OPML missing expected entries:\n%s", xmlStr)
	}
}

func TestOPMLCanonicalDedupAndRestoreUnsubscribed(t *testing.T) {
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

	if got := CanonicalFeedURLKey("https://Example.COM:443/rss/#frag"); got != "https://example.com/rss" {
		t.Fatalf("unexpected canonical URL: %q", got)
	}

	// OPML containing duplicate URLs differing only in case / default port / trailing slash
	opmlDup := `<?xml version="1.0" encoding="UTF-8"?>
<opml version="2.0">
  <body>
    <outline text="Tech" title="Tech">
      <outline text="Blog A" title="Blog A" type="rss" xmlUrl="https://example.com/feed/" />
      <outline text="Blog A dup" title="Blog A dup" type="rss" xmlUrl="HTTPS://EXAMPLE.COM:443/feed#anchor" />
    </outline>
  </body>
</opml>`
	res1, err := Import(ctx, store, 1, strings.NewReader(opmlDup))
	if err != nil {
		t.Fatal(err)
	}
	if res1.ImportedFeeds != 1 || res1.SkippedFeeds != 1 || res1.RestoredFeeds != 0 {
		t.Fatalf("expected 1 imported & 1 intra-OPML dupe skipped, got %+v", res1)
	}
	feedID := res1.NewFeedIDs[0]
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title) VALUES (1, ?, 'g-hist', 'HistoricalPost')`, feedID)

	// Soft-unsubscribe feed -> Export omits it
	if err := store.UnsubscribeFeedKeepData(ctx, 1, feedID); err != nil {
		t.Fatal(err)
	}
	expOut, err := Export(ctx, store, 1)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(expOut), "example.com/feed") {
		t.Fatalf("expected unsubscribed feed omitted from OPML export, got:\n%s", string(expOut))
	}

	// Re-import canonical-matching OPML -> restores original feedID without duplicating entries
	res2, err := Import(ctx, store, 1, strings.NewReader(`<?xml version="1.0"?><opml version="2.0"><body><outline text="Blog A" xmlUrl="https://example.com/feed"/></body></opml>`))
	if err != nil {
		t.Fatal(err)
	}
	if res2.RestoredFeeds != 1 || res2.ImportedFeeds != 0 || len(res2.NewFeedIDs) != 1 || res2.NewFeedIDs[0] != feedID {
		t.Fatalf("expected in-place restore of feed %d, got %+v", feedID, res2)
	}
	entries, total, err := store.ListEntries(ctx, db.EntryFilter{UserID: 1, Scope: "feed", TargetID: feedID})
	if err != nil || total != 1 || entries[0].Title != "HistoricalPost" {
		t.Fatalf("expected preserved historical entry after OPML restore, got total=%d entries=%+v err=%v", total, entries, err)
	}
}
