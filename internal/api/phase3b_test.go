package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/webdav"
)

func TestWebDAVDualTrackAPIRBACAndFullRestore(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, bobTok, _ := setupTwoUsersForPhaseD(t)

	var (
		davMu    sync.Mutex
		davFiles = make(map[string][]byte)
	)
	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleanPath := "/" + strings.Trim(path.Clean("/"+r.URL.Path), "/")
		switch r.Method {
		case "OPTIONS":
			w.WriteHeader(http.StatusOK)
		case "MKCOL":
			w.WriteHeader(http.StatusCreated)
		case "PROPFIND":
			if cleanPath == "/dav" {
				w.WriteHeader(http.StatusMultiStatus)
				return
			}
			davMu.Lock()
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
			for p, data := range davFiles {
				if strings.HasPrefix(p, "/dav/FeedWeir/") {
					b.WriteString(fmt.Sprintf(`<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>%d</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, p, len(data)))
				}
			}
			b.WriteString(`</D:multistatus>`)
			davMu.Unlock()
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(b.String()))
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			davMu.Lock()
			davFiles[cleanPath] = body
			davMu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			davMu.Lock()
			data, ok := davFiles[cleanPath]
			davMu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			davMu.Lock()
			delete(davFiles, cleanPath)
			davMu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer davSrv.Close()

	// Non-admin RBAC checks on db mode + valid asset_scope
	resp := doBearerJSON(t, http.MethodPut, srv.URL+"/api/webdav/config", bobTok, map[string]any{"mode": "db"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected non-admin PUT mode=db 403, got %d", resp.StatusCode)
	}
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/webdav/backup", bobTok, map[string]any{"mode": "db"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected non-admin POST backup mode=db 403, got %d", resp.StatusCode)
	}
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/webdav/config", bobTok, map[string]any{"asset_scope": "bad-scope"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected invalid asset_scope 400, got %d", resp.StatusCode)
	}
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/webdav/config", bobTok, map[string]any{"asset_scope": "none"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected valid asset_scope=none 200, got %d", resp.StatusCode)
	}

	// Admin export archive query param validation
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/export/archive?assets=invalid", adminTok, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected invalid ?assets= query 400, got %d", resp.StatusCode)
	}
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/export/archive?assets=none", adminTok, nil)
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected ?assets=none 200, got %d", resp.StatusCode)
	}

	// Seed admin data with protected entry, annotation+comment, and local asset
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'APIBlog', 'https://example.com/apiblog.xml')`, adminID)
	feedID, _ := fRes.LastInsertId()
	assetRel := db.BuildFeedAssetDir(feedID, "APIBlog") + "/" + strings.Repeat("c", 64) + ".png"
	assetPath := filepath.Join(store.AssetsDir, filepath.FromSlash(assetRel))
	_ = os.MkdirAll(filepath.Dir(assetPath), 0o755)
	_ = os.WriteFile(assetPath, []byte("API-ASSET"), 0o644)

	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read_later, is_media_archived)
		VALUES (?, ?, 'api-g1', 'APIProtectedArticle', ?, 1, 1)
	`, adminID, feedID, `<p>Quote me.</p><img src="/api/media/asset/`+assetRel+`">`)
	entryID, _ := eRes.LastInsertId()
	ann, err := store.CreateEntryAnnotation(ctx, adminID, entryID, db.EntryAnnotation{
		ViewMode:  "feed",
		QuoteText: "Quote me.",
		Note:      "note 1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateAnnotationComment(ctx, adminID, ann.ID, "note 2"); err != nil {
		t.Fatal(err)
	}

	// Admin configures WebDAV and creates full backup
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/webdav/config", adminTok, map[string]any{
		"enabled":     true,
		"url":         davSrv.URL + "/dav",
		"username":    "u",
		"password":    "p",
		"path":        "/FeedWeir",
		"mode":        "full",
		"asset_scope": "protected",
		"keep_count":  10,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin PUT /api/webdav/config failed: %d", resp.StatusCode)
	}
	var cfgResp struct {
		Config webdav.ConfigView `json:"config"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&cfgResp)
	resp.Body.Close()
	if cfgResp.Config.AssetScope != "protected" || cfgResp.Config.Mode != "full" {
		t.Fatalf("unexpected config view: %+v", cfgResp.Config)
	}

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/webdav/backup", adminTok, map[string]any{
		"mode":        "full",
		"asset_scope": "protected",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin POST full backup failed: %d", resp.StatusCode)
	}
	var fullBak webdav.BackupResult
	_ = json.NewDecoder(resp.Body).Decode(&fullBak)
	resp.Body.Close()

	// Delete entry, annotations, and asset locally, then restore via API!
	_, _ = store.DB.ExecContext(ctx, `DELETE FROM entry_annotations WHERE user_id = ?`, adminID)
	_, _ = store.DB.ExecContext(ctx, `DELETE FROM entries WHERE user_id = ?`, adminID)
	_ = os.Remove(assetPath)

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/webdav/restore", adminTok, map[string]string{
		"filename": fullBak.Filename,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin POST full restore failed: %d", resp.StatusCode)
	}
	var fullSum webdav.RestoreSummary
	_ = json.NewDecoder(resp.Body).Decode(&fullSum)
	resp.Body.Close()
	if fullSum.RestoredEntries != 1 || fullSum.RestoredAnnotations != 1 || fullSum.RestoredAssets != 1 {
		t.Fatalf("unexpected full restore summary: %+v", fullSum)
	}
	if _, statErr := os.Stat(assetPath); statErr != nil {
		t.Fatalf("expected restored asset on disk: %v", statErr)
	}

	// Track B: admin creates db snapshot backup, lists, and stages restore
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/webdav/backup", adminTok, map[string]any{"mode": "db"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin POST db backup failed: %d", resp.StatusCode)
	}
	var dbBak webdav.BackupResult
	_ = json.NewDecoder(resp.Body).Decode(&dbBak)
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/webdav/restore", bobTok, map[string]string{
		"filename": dbBak.Filename,
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected non-admin db restore 403, got %d", resp.StatusCode)
	}

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/webdav/restore", adminTok, map[string]string{
		"filename": dbBak.Filename,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin POST db restore failed: %d", resp.StatusCode)
	}
	var dbSum webdav.RestoreSummary
	_ = json.NewDecoder(resp.Body).Decode(&dbSum)
	resp.Body.Close()
	if !dbSum.RestartRequired || dbSum.Mode != "db" || dbSum.StagedPath != db.PendingRestoreFilename {
		t.Fatalf("unexpected db restore summary: %+v", dbSum)
	}
}

func TestAdminProxyDiagnosticsAndSettingsNormalization(t *testing.T) {
	srv, _, adminTok, _, bobTok, _ := setupTwoUsersForPhaseD(t)

	// Non-admin blocked
	resp := doBearerJSON(t, http.MethodPost, srv.URL+"/api/admin/proxy/test", bobTok, map[string]any{})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected non-admin POST /api/admin/proxy/test 403, got %d", resp.StatusCode)
	}

	// Empty proxy fails with 400
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/admin/proxy/test", adminTok, map[string]any{})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected empty proxy 400, got %d", resp.StatusCode)
	}

	// Invalid test_url scheme returns 400
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/admin/proxy/test", adminTok, map[string]any{
		"proxy_url": "http://127.0.0.1:7890",
		"test_url":  "ftp://example.com/file",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected invalid test_url 400, got %d", resp.StatusCode)
	}

	// Invalid proxy_url in PUT /api/settings returns 400
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/settings", adminTok, map[string]any{
		"settings": map[string]string{"proxy_url": "ftp://127.0.0.1:21"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected invalid proxy_url setting 400, got %d", resp.StatusCode)
	}

	// Mock HTTP proxy server
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxySrv.Close()

	// Save bare host:port without scheme -> normalized to http://...
	bareHostPort := strings.TrimPrefix(proxySrv.URL, "http://")
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/settings", adminTok, map[string]any{
		"settings": map[string]string{"proxy_url": bareHostPort},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT settings proxy_url failed: %d", resp.StatusCode)
	}
	var setRes struct {
		Settings map[string]string `json:"settings"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&setRes)
	resp.Body.Close()
	if setRes.Settings["proxy_url"] != "http://"+bareHostPort {
		t.Fatalf("expected normalized proxy_url %q, got %q", "http://"+bareHostPort, setRes.Settings["proxy_url"])
	}

	// Diagnostics endpoint succeeds against mock proxy (reading saved proxy_url)
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/admin/proxy/test", adminTok, map[string]any{
		"test_url": "http://example.com/generate_204",
	})
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("POST /api/admin/proxy/test failed: %d %s", resp.StatusCode, string(b))
	}
	var diag struct {
		OK         bool   `json:"ok"`
		StatusCode int    `json:"status_code"`
		LatencyMs  int64  `json:"latency_ms"`
		TestURL    string `json:"test_url"`
		ProxyURL   string `json:"proxy_url"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&diag)
	resp.Body.Close()
	if !diag.OK || diag.StatusCode != http.StatusNoContent || diag.TestURL != "http://example.com/generate_204" {
		t.Fatalf("unexpected proxy test result: %+v", diag)
	}
}
