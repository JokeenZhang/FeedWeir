package integrations_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
	"github.com/feedweir/feedweir/internal/integrations"
	"github.com/feedweir/feedweir/internal/readability"
	"github.com/feedweir/feedweir/internal/siyuan"
)

type stubRenderer struct {
	html string
}

func (s stubRenderer) Name() string { return "stub" }

func (s stubRenderer) RenderHTML(_ context.Context, _ string, _ bool) ([]byte, error) {
	return []byte(s.html), nil
}

func TestIntegrationInterfaceConformanceAndAdapters(t *testing.T) {
	var _ integrations.ContentRenderer = (*readability.HTTPRenderer)(nil)
	var _ integrations.ContentRenderer = stubRenderer{}
	var _ integrations.ArchiveExporter = (*integrations.DefaultArchiveExporter)(nil)
	var _ integrations.NoteSyncTarget = (*siyuan.Target)(nil)

	ctx := context.Background()

	// 1. Custom ContentRenderer plugged into readability.FetchViaContentRenderer.
	res, err := readability.FetchViaContentRenderer(
		ctx,
		stubRenderer{html: `<html><head><title>Stub Page</title></head><body><article><h1>Hello</h1><p>This is a sufficiently long article paragraph extracted through the pluggable ContentRenderer interface.</p></article></body></html>`},
		"https://example.com/post",
		readability.FetchOptions{},
	)
	if err != nil {
		t.Fatalf("FetchViaContentRenderer failed: %v", err)
	}
	if !strings.Contains(res.PlainText, "pluggable ContentRenderer") {
		t.Fatalf("unexpected extracted text: %q", res.PlainText)
	}

	// 2. DefaultArchiveExporter renders Markdown and writes a valid ZIP archive.
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	uRes, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('exp', 'hash', 'admin')`)
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	userID, _ := uRes.LastInsertId()
	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'ExpFeed', 'https://exp.example/rss')`, userID)
	if err != nil {
		t.Fatalf("seed feed: %v", err)
	}
	feedID, _ := fRes.LastInsertId()
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, content_html) VALUES (?, ?, 'ExpFeed', 'g1', 'Exp Post', '<p>hello world</p>')`, userID, feedID); err != nil {
		t.Fatalf("seed entry: %v", err)
	}

	arc := integrations.NewDefaultArchiveExporter()
	md := arc.RenderEntryMarkdown(db.Entry{Title: "T", ContentHTML: "<p>body</p>"}, nil, exporter.MarkdownOptions{AssetMode: exporter.AssetModePortableStrip, Mode: exporter.MarkdownModeFull})
	if !strings.Contains(md, "body") {
		t.Fatalf("expected body in rendered markdown: %q", md)
	}
	var buf bytes.Buffer
	if err := arc.ExportArchiveZIP(ctx, store, userID, exporter.ArchiveOptions{AssetScope: exporter.AssetScopeNone}, &buf); err != nil {
		t.Fatalf("ExportArchiveZIP failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil || len(zr.File) == 0 {
		t.Fatalf("expected non-empty valid ZIP archive, files=%d err=%v", len(zr.File), err)
	}

	// 3. SiYuan NoteSyncTarget contract via mock SiYuan HTTP server.
	mockSY := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/filetree/createDocWithMd":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": "doc-123"})
		case "/api/attr/setBlockAttrs":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": nil})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{}})
		}
	}))
	defer mockSY.Close()

	if _, err := store.SaveSiYuanConfig(ctx, userID, db.SiYuanConfig{
		Enabled:    true,
		BaseURL:    mockSY.URL,
		NotebookID: "nb-1",
		PathPrefix: "/FeedWeir",
	}); err != nil {
		t.Fatalf("SaveSiYuanConfig failed: %v", err)
	}
	if err := store.SetUserSecret(ctx, userID, db.SecretSiYuanAPIToken, "tok-test"); err != nil {
		t.Fatalf("SetUserSecret failed: %v", err)
	}
	target := siyuan.NewNoteSyncTarget(store, true)
	if target.Name() != "siyuan" {
		t.Fatalf("unexpected target name: %q", target.Name())
	}
	syncRes, err := target.SyncEntry(ctx, userID, 1, true)
	if err != nil {
		t.Fatalf("SyncEntry via NoteSyncTarget failed: %v", err)
	}
	if syncRes.DocID != "doc-123" || syncRes.Status != "created" {
		t.Fatalf("unexpected sync result: %+v", syncRes)
	}
}
