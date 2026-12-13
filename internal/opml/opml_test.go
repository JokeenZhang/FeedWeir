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
