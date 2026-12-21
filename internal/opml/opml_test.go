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

func TestOPMLPreviewAndImportSelected(t *testing.T) {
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

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO folders(user_id, name) VALUES (1, '科技')`)
	techFolderID, _ := fRes.LastInsertId()

	// Seed 1 active feed, 1 archived feed, 1 soft-unsubscribed feed, and 1 hard-deleted feed in history.
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, folder_id, title, feed_url) VALUES (1, ?, 'ActiveFeed', 'https://active.example.com/rss')`, techFolderID)
	archRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, folder_id, title, feed_url, archived_at) VALUES (1, ?, 'ArchivedFeed', 'https://archived.example.com/rss', CURRENT_TIMESTAMP)`, techFolderID)
	archFeedID, _ := archRes.LastInsertId()
	unsubRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'SoftUnsubFeed', 'https://soft-unsub.example.com/rss')`)
	softUnsubID, _ := unsubRes.LastInsertId()
	if err := store.UnsubscribeFeedKeepData(ctx, 1, softUnsubID); err != nil {
		t.Fatal(err)
	}
	hardRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'HardUnsubFeed', 'https://hard-unsub.example.com/rss')`)
	hardUnsubID, _ := hardRes.LastInsertId()
	if err := store.DeleteFeedAndAllEntries(ctx, 1, hardUnsubID); err != nil {
		t.Fatal(err)
	}

	rawOPML := `<?xml version="1.0" encoding="UTF-8"?>
<opml version="2.0">
  <body>
    <outline text="阅读清单" title="阅读清单">
      <outline text="ActiveFeed" xmlUrl="https://ACTIVE.example.com:443/rss/" />
      <outline text="ArchivedFeed" xmlUrl="https://archived.example.com/rss" />
      <outline text="SoftUnsubFeed" xmlUrl="https://soft-unsub.example.com/rss" />
      <outline text="HardUnsubFeed" xmlUrl="https://hard-unsub.example.com/rss" />
      <outline text="BrandNewA" xmlUrl="https://new-a.example.com/feed.xml" htmlUrl="https://new-a.example.com" />
      <outline text="BrandNewA Dup" xmlUrl="https://new-a.example.com/feed.xml#dup" />
      <outline text="BrandNewB" xmlUrl="https://new-b.example.com/feed.xml" />
      <outline text="BadScheme" xmlUrl="javascript:alert(1)" />
    </outline>
  </body>
</opml>`

	preview, err := Preview(ctx, store, 1, strings.NewReader(rawOPML))
	if err != nil {
		t.Fatalf("Preview failed: %v", err)
	}
	if preview.Summary.Total != 6 ||
		preview.Summary.NewCount != 2 ||
		preview.Summary.ActiveCount != 1 ||
		preview.Summary.ArchivedCount != 1 ||
		preview.Summary.UnsubscribedCount != 2 ||
		preview.Summary.InvalidCount != 1 ||
		preview.Summary.DuplicateInFileCount != 1 {
		t.Fatalf("unexpected preview summary: %+v", preview.Summary)
	}

	// Verify Preview did not mutate folders or feeds.
	var folderCount int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM folders WHERE user_id = 1`).Scan(&folderCount)
	if folderCount != 1 {
		t.Fatalf("expected Preview read-only with 1 folder, got %d", folderCount)
	}

	statusByURL := map[string]PreviewItem{}
	for _, item := range preview.Items {
		statusByURL[item.CanonicalURL] = item
	}
	if statusByURL["https://active.example.com/rss"].Status != PreviewStatusActive ||
		statusByURL["https://active.example.com/rss"].ExistingFolderName != "科技" {
		t.Fatalf("unexpected active item: %+v", statusByURL["https://active.example.com/rss"])
	}
	if statusByURL["https://archived.example.com/rss"].Status != PreviewStatusArchived ||
		statusByURL["https://archived.example.com/rss"].ArchivedAt == "" {
		t.Fatalf("unexpected archived item: %+v", statusByURL["https://archived.example.com/rss"])
	}
	if statusByURL["https://soft-unsub.example.com/rss"].Status != PreviewStatusUnsubscribed ||
		statusByURL["https://hard-unsub.example.com/rss"].Status != PreviewStatusUnsubscribed {
		t.Fatalf("unexpected unsubscribed items: soft=%+v hard=%+v",
			statusByURL["https://soft-unsub.example.com/rss"],
			statusByURL["https://hard-unsub.example.com/rss"])
	}

	// User confirms only BrandNewA (not BrandNewB), ArchivedFeed (unarchive), SoftUnsubFeed (restore), and accidentally sends ActiveFeed (skipped).
	impRes, err := ImportSelected(ctx, store, 1, []SelectedFeedInput{
		{FeedURL: "https://new-a.example.com/feed.xml", Title: "BrandNewA", SiteURL: "https://new-a.example.com", FolderName: "阅读清单"},
		{FeedURL: "https://archived.example.com/rss", Title: "ArchivedFeed", FolderName: "阅读清单"},
		{FeedURL: "https://soft-unsub.example.com/rss", Title: "SoftUnsubFeed", FolderName: "阅读清单"},
		{FeedURL: "https://active.example.com/rss", Title: "ActiveFeed", FolderName: "阅读清单"},
	})
	if err != nil {
		t.Fatalf("ImportSelected failed: %v", err)
	}
	if impRes.ImportedFeeds != 1 || impRes.UnarchivedFeeds != 1 || impRes.RestoredFeeds != 1 || impRes.SkippedFeeds != 1 || impRes.CreatedFolders != 1 {
		t.Fatalf("unexpected ImportSelected result: %+v", impRes)
	}

	// ArchivedFeed should be unarchived in place and retain its original folder_id (techFolderID).
	var gotFolderID int64
	var gotArchivedAt string
	err = store.DB.QueryRowContext(ctx, `SELECT folder_id, COALESCE(archived_at, '') FROM feeds WHERE id = ?`, archFeedID).Scan(&gotFolderID, &gotArchivedAt)
	if err != nil || gotFolderID != techFolderID || gotArchivedAt != "" {
		t.Fatalf("expected archived feed unarchived in place in folder %d, got folder=%d archived_at=%q err=%v", techFolderID, gotFolderID, gotArchivedAt, err)
	}
	// BrandNewB was unchecked and must NOT be imported.
	var newBCount int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE feed_url = 'https://new-b.example.com/feed.xml'`).Scan(&newBCount)
	if newBCount != 0 {
		t.Fatalf("expected unchecked BrandNewB not imported, got %d", newBCount)
	}
}
