package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/feedweir/feedweir/internal/webui"
)

func TestMCPEndpointBearerAuthLifecycleAndRevocation(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	ctx := context.Background()
	alice, err := authSvc.SetupUser(ctx, "alice", "password123")
	if err != nil {
		t.Fatal(err)
	}

	resF, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'RSS', 'https://a.example.com/rss')`, alice.ID)
	fid, _ := resF.LastInsertId()
	resE, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at)
		VALUES (?, ?, 'RSS', 'g1', 'MCP 协议入门', 'https://a.example.com/1', 'sum', '<p>hello mcp</p>', ?)
	`, alice.ID, fid, time.Now().UTC())
	eid, _ := resE.LastInsertId()
	_ = store.SyncEntryFTS(ctx, eid, "MCP 协议入门", "sum", "hello mcp", "")

	// 1. Unauthenticated POST /api/mcp must return 401.
	respUnauth, err := http.Post(appSrv.URL+"/api/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if err != nil || respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated /api/mcp, got %v %v", err, respUnauth)
	}
	respUnauth.Body.Close()

	// 2. Login via Cookie and mint a dedicated client_type="mcp" Bearer token.
	jar, _ := cookiejar.New(nil)
	webClient := &http.Client{Jar: jar}
	respLogin, err := webClient.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"alice","password":"password123"}`))
	if err != nil || respLogin.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %v %v", err, respLogin)
	}
	respLogin.Body.Close()

	respTok, err := webClient.Post(appSrv.URL+"/api/auth/tokens", "application/json", strings.NewReader(`{"client_type":"mcp","client_name":"Cursor Local"}`))
	if err != nil || respTok.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/auth/tokens client_type=mcp failed: %v %v", err, respTok)
	}
	var tokOut struct {
		Session auth.SessionInfo `json:"session"`
		Token   string           `json:"token"`
	}
	_ = json.NewDecoder(respTok.Body).Decode(&tokOut)
	respTok.Body.Close()
	if tokOut.Token == "" || tokOut.Session.ClientType != "mcp" {
		t.Fatalf("unexpected token response: %+v", tokOut)
	}

	mcpClient := &http.Client{}
	doMCP := func(method, body string) *http.Response {
		req, _ := http.NewRequest(method, appSrv.URL+"/api/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tokOut.Token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		r, reqErr := mcpClient.Do(req)
		if reqErr != nil {
			t.Fatalf("mcp %s failed: %v", method, reqErr)
		}
		return r
	}

	// 3. GET -> 405, DELETE -> 204, notification -> 202.
	rGet := doMCP(http.MethodGet, "")
	if rGet.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on GET /api/mcp, got %d", rGet.StatusCode)
	}
	rGet.Body.Close()

	rDel := doMCP(http.MethodDelete, "")
	if rDel.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 on DELETE /api/mcp, got %d", rDel.StatusCode)
	}
	rDel.Body.Close()

	rNotif := doMCP(http.MethodPost, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if rNotif.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 on notification, got %d", rNotif.StatusCode)
	}
	rNotif.Body.Close()

	// Invalid JSON-RPC payloads without id (such as {}, null, []) must return -32600, NOT 202.
	for _, invalidPayload := range []string{`{}`, `null`, `[]`} {
		rInv := doMCP(http.MethodPost, invalidPayload)
		var invResp struct {
			Error *struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		_ = json.NewDecoder(rInv.Body).Decode(&invResp)
		rInv.Body.Close()
		if rInv.StatusCode == http.StatusAccepted || invResp.Error == nil || invResp.Error.Code != -32600 {
			t.Fatalf("payload %s: expected -32600 error, got status=%d resp=%+v", invalidPayload, rInv.StatusCode, invResp)
		}
	}

	// MCP-scoped token MUST be blocked (403) from calling regular REST / settings / admin routes (prevent privilege escalation).
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPut, "/api/settings", `{"settings":{"mcp_write_enabled":"true"}}`},
		{http.MethodGet, "/api/feeds", ""},
		{http.MethodDelete, fmt.Sprintf("/api/feeds/%d", fid), ""},
		{http.MethodGet, "/api/admin/users", ""},
	} {
		req, _ := http.NewRequest(tc.method, appSrv.URL+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+tokOut.Token)
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		r, reqErr := mcpClient.Do(req)
		if reqErr != nil {
			t.Fatalf("restricted route check %s %s failed: %v", tc.method, tc.path, reqErr)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for MCP token on %s %s, got %d", tc.method, tc.path, r.StatusCode)
		}
	}
	// Media proxy must also reject MCP-scoped tokens.
	reqMedia, _ := http.NewRequest(http.MethodGet, appSrv.URL+"/api/media/proxy?url=https://example.com/a.png", nil)
	reqMedia.Header.Set("Authorization", "Bearer "+tokOut.Token)
	rMedia, _ := mcpClient.Do(reqMedia)
	if rMedia.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for MCP token on /api/media/proxy, got %d", rMedia.StatusCode)
	}
	rMedia.Body.Close()

	// 4. POST initialize & search_entries succeed with Bearer token.
	rInit := doMCP(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if rInit.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on initialize, got %d", rInit.StatusCode)
	}
	rInit.Body.Close()

	rSearch := doMCP(http.MethodPost, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_entries","arguments":{"query":"MCP"}}}`)
	if rSearch.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on search_entries, got %d", rSearch.StatusCode)
	}
	var rpcOut map[string]any
	_ = json.NewDecoder(rSearch.Body).Decode(&rpcOut)
	rSearch.Body.Close()
	rawText, _ := json.Marshal(rpcOut)
	if !strings.Contains(string(rawText), "MCP 协议入门") {
		t.Fatalf("expected entry title in MCP search result, got %s", string(rawText))
	}

	// 5. Revoke MCP token -> immediate 401 on /api/mcp.
	reqRevoke, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/auth/tokens/%d", appSrv.URL, tokOut.Session.ID), nil)
	respRevoke, err := webClient.Do(reqRevoke)
	if err != nil || respRevoke.StatusCode != http.StatusOK {
		t.Fatalf("revoke mcp token failed: %v %v", err, respRevoke)
	}
	respRevoke.Body.Close()

	rAfterRevoke := doMCP(http.MethodPost, `{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	if rAfterRevoke.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after MCP token revoked, got %d", rAfterRevoke.StatusCode)
	}
	rAfterRevoke.Body.Close()
}
