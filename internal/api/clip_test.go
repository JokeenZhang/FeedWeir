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
	"sync/atomic"
	"testing"

	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/feedweir/feedweir/internal/webui"
)

func TestWebClipperEndpointTokenScopeAndExclusions(t *testing.T) {
	var fetchHits atomic.Int32
	articleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := fetchHits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><title>剪藏测试文章 v%d</title></head><body><article><h1>剪藏测试文章 v%d</h1><p>这是一篇用于测试网页剪藏功能与全文索引的长文本内容，包含足够多的字符以通过正文抽取算法识别。第 %d 次抓取。</p><p>第二段继续提供稳定的技术说明和阅读材料，确保 Readability 可以完整保留正文段落结构。</p></article></body></html>`, n, n, n)
	}))
	defer articleSrv.Close()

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
	if _, err := authSvc.CreateUser(ctx, "bob", "password123", "user"); err != nil {
		t.Fatal(err)
	}

	login := func(username string) *http.Client {
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		resp, pErr := c.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":"password123"}`, username)))
		if pErr != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("login %s failed: %v %v", username, pErr, resp)
		}
		resp.Body.Close()
		return c
	}
	aliceClient := login("alice")
	bobClient := login("bob")

	// Mint least-privilege clipper token for Alice.
	respTok, err := aliceClient.Post(appSrv.URL+"/api/auth/tokens", "application/json", strings.NewReader(`{"client_type":"clipper","client_name":"ChromeBookmark"}`))
	if err != nil || respTok.StatusCode != http.StatusCreated {
		t.Fatalf("create clipper token failed: %v %v", err, respTok)
	}
	var tokOut struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(respTok.Body).Decode(&tokOut)
	respTok.Body.Close()
	if tokOut.Token == "" {
		t.Fatal("expected non-empty clipper token")
	}

	// Clipper token MUST be blocked on non-clip routes and media proxy.
	blockedChecks := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/feeds", ""},
		{http.MethodGet, "/api/entries", ""},
		{http.MethodPost, "/api/mcp", `{"jsonrpc":"2.0","id":1,"method":"ping"}`},
		{http.MethodGet, "/api/admin/users", ""},
		{http.MethodGet, "/api/media/proxy?url=https://example.com/a.png", ""},
		{http.MethodGet, "/api/clip", ""},
		{http.MethodPost, "/api/clip/", `{"url":"https://example.com/a"}`},
	}
	for _, bc := range blockedChecks {
		req, _ := http.NewRequest(bc.method, appSrv.URL+bc.path, strings.NewReader(bc.body))
		req.Header.Set("Authorization", "Bearer "+tokOut.Token)
		if bc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		r, dErr := http.DefaultClient.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden && r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected clipper token denied on %s %s, got %d", bc.method, bc.path, r.StatusCode)
		}
	}

	// Clipper token must NOT authenticate GET /api/auth/status.
	statusReq, _ := http.NewRequest(http.MethodGet, appSrv.URL+"/api/auth/status", nil)
	statusReq.Header.Set("Authorization", "Bearer "+tokOut.Token)
	statusResp, err := http.DefaultClient.Do(statusReq)
	if err != nil {
		t.Fatal(err)
	}
	var authStatus struct {
		Authenticated bool `json:"authenticated"`
	}
	_ = json.NewDecoder(statusResp.Body).Decode(&authStatus)
	statusResp.Body.Close()
	if authStatus.Authenticated {
		t.Fatal("expected clipper token not to authenticate /api/auth/status")
	}

	// Credential-less CORS preflight on /api/clip must succeed without Allow-Credentials.
	optReq, _ := http.NewRequest(http.MethodOptions, appSrv.URL+"/api/clip", nil)
	optReq.Header.Set("Origin", "https://blog.example.org")
	optResp, err := http.DefaultClient.Do(optReq)
	if err != nil {
		t.Fatal(err)
	}
	optResp.Body.Close()
	if optResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 for /api/clip CORS preflight, got %d", optResp.StatusCode)
	}
	if optResp.Header.Get("Access-Control-Allow-Origin") != "*" || optResp.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("unexpected /api/clip CORS headers: origin=%q creds=%q",
			optResp.Header.Get("Access-Control-Allow-Origin"),
			optResp.Header.Get("Access-Control-Allow-Credentials"))
	}

	// Clip via clipper Bearer token with tracking params that should be normalized.
	clipURL := articleSrv.URL + "/post?utm_source=test&id=1#top"
	clipBody := fmt.Sprintf(`{"url":%q,"tags":["精读","技术"]}`, clipURL)
	reqClip, _ := http.NewRequest(http.MethodPost, appSrv.URL+"/api/clip", strings.NewReader(clipBody))
	reqClip.Header.Set("Authorization", "Bearer "+tokOut.Token)
	reqClip.Header.Set("Content-Type", "application/json")
	respClip, err := http.DefaultClient.Do(reqClip)
	if err != nil {
		t.Fatal(err)
	}
	defer respClip.Body.Close()
	if respClip.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 from POST /api/clip, got %d", respClip.StatusCode)
	}
	var clipOut struct {
		Entry     db.Entry `json:"entry"`
		Duplicate bool     `json:"duplicate"`
	}
	if err := json.NewDecoder(respClip.Body).Decode(&clipOut); err != nil {
		t.Fatal(err)
	}
	if clipOut.Duplicate {
		t.Fatal("expected duplicate=false on first clip")
	}
	if !clipOut.Entry.IsReadLater || !clipOut.Entry.IsMediaPinned || !clipOut.Entry.HasFulltext {
		t.Fatalf("expected protected fulltext clipped entry, got %+v", clipOut.Entry)
	}
	if strings.Contains(clipOut.Entry.URL, "utm_source") || strings.Contains(clipOut.Entry.URL, "#top") {
		t.Fatalf("expected normalized URL without tracking params/fragment, got %s", clipOut.Entry.URL)
	}
	if len(clipOut.Entry.Tags) != 2 {
		t.Fatalf("expected 2 tags attached, got %+v", clipOut.Entry.Tags)
	}

	var syncSeq int64
	if err := store.DB.QueryRowContext(ctx, `SELECT sync_seq FROM entries WHERE id = ?`, clipOut.Entry.ID).Scan(&syncSeq); err != nil {
		t.Fatal(err)
	}
	if syncSeq <= 0 {
		t.Fatalf("expected clipped entry sync_seq > 0, got %d", syncSeq)
	}

	// Duplicate clip without force_refresh returns 200 duplicate=true and does not re-fetch.
	hitsBefore := fetchHits.Load()
	reqDup, _ := http.NewRequest(http.MethodPost, appSrv.URL+"/api/clip", strings.NewReader(fmt.Sprintf(`{"url":%q,"tags":["新增标签"]}`, articleSrv.URL+"/post?id=1&fbclid=xyz")))
	reqDup.Header.Set("Authorization", "Bearer "+tokOut.Token)
	reqDup.Header.Set("Content-Type", "application/json")
	respDup, err := http.DefaultClient.Do(reqDup)
	if err != nil {
		t.Fatal(err)
	}
	var dupOut struct {
		Entry     db.Entry `json:"entry"`
		Duplicate bool     `json:"duplicate"`
	}
	_ = json.NewDecoder(respDup.Body).Decode(&dupOut)
	respDup.Body.Close()
	if respDup.StatusCode != http.StatusOK || !dupOut.Duplicate || dupOut.Entry.ID != clipOut.Entry.ID {
		t.Fatalf("expected duplicate=true with same entry id, got status=%d out=%+v", respDup.StatusCode, dupOut)
	}
	if fetchHits.Load() != hitsBefore {
		t.Fatalf("expected duplicate clip not to refetch upstream")
	}
	if len(dupOut.Entry.Tags) != 3 {
		t.Fatalf("expected duplicate clip to attach new tag, got %+v", dupOut.Entry.Tags)
	}

	// force_refresh=true refetches and updates content.
	respForce, err := aliceClient.Post(appSrv.URL+"/api/clip", "application/json", strings.NewReader(fmt.Sprintf(`{"url":%q,"force_refresh":true}`, articleSrv.URL+"/post?id=1")))
	if err != nil {
		t.Fatal(err)
	}
	var forceOut struct {
		Entry     db.Entry `json:"entry"`
		Duplicate bool     `json:"duplicate"`
	}
	_ = json.NewDecoder(respForce.Body).Decode(&forceOut)
	respForce.Body.Close()
	if respForce.StatusCode != http.StatusOK || forceOut.Duplicate || !strings.Contains(forceOut.Entry.Title, "v2") {
		t.Fatalf("expected force_refresh update to v2, got status=%d out=%+v", respForce.StatusCode, forceOut)
	}

	// Bob must not see Alice's clipped entry via entries API.
	rBob, err := bobClient.Get(fmt.Sprintf("%s/api/entries/%d", appSrv.URL, clipOut.Entry.ID))
	if err != nil {
		t.Fatal(err)
	}
	rBob.Body.Close()
	if rBob.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for bob reading alice clip, got %d", rBob.StatusCode)
	}

	// Virtual clipper feed must be excluded from feed health report and OPML export.
	rHealth, err := aliceClient.Get(appSrv.URL + "/api/feeds/health")
	if err != nil {
		t.Fatal(err)
	}
	var health db.FeedHealthReport
	_ = json.NewDecoder(rHealth.Body).Decode(&health)
	rHealth.Body.Close()
	if health.Summary.TotalFeeds != 0 {
		t.Fatalf("expected virtual clipper feed excluded from health report, got %d", health.Summary.TotalFeeds)
	}

	rOpml, err := aliceClient.Get(appSrv.URL + "/api/opml/export")
	if err != nil {
		t.Fatal(err)
	}
	buf := new(strings.Builder)
	tmp := make([]byte, 4096)
	for {
		n, rErr := rOpml.Body.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
		}
		if rErr != nil {
			break
		}
	}
	rOpml.Body.Close()
	if strings.Contains(buf.String(), db.ClipperFeedURL) {
		t.Fatalf("expected virtual clipper feed excluded from OPML export")
	}
	_ = alice
}

func TestWebClipperBlocksPrivateURLWhenDisabled(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		AllowPrivateFeeds: false,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", false)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	ctx := context.Background()
	if _, err := authSvc.SetupUser(ctx, "admin", "password123"); err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	respLogin, _ := client.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	respLogin.Body.Close()

	resp, err := client.Post(appSrv.URL+"/api/clip", "application/json", strings.NewReader(`{"url":"http://127.0.0.1:8080/secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 blocking loopback clip url, got %d", resp.StatusCode)
	}
}
