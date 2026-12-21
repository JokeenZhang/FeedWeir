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

func TestVectorAPIReindexSemanticSearchSimilarAndMCP(t *testing.T) {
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

	// Deterministic mock OpenAI /v1/embeddings server.
	mockEmbed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-mock-key" {
			http.Error(w, `{"error":{"message":"invalid api key"}}`, http.StatusUnauthorized)
			return
		}
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, 0, len(req.Input))
		for i, text := range req.Input {
			lower := strings.ToLower(text)
			vec := []float32{0.1, 0.1, 0.1}
			switch {
			case strings.Contains(lower, "sqlite") || strings.Contains(lower, "数据库") || strings.Contains(lower, "存储"):
				vec = []float32{1, 0.1, 0}
			case strings.Contains(lower, "go") || strings.Contains(lower, "并发"):
				vec = []float32{0.85, 0.5, 0}
			case strings.Contains(lower, "咖啡") || strings.Contains(lower, "手冲"):
				vec = []float32{0, 0, 1}
			}
			data = append(data, item{Index: i, Embedding: vec})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer mockEmbed.Close()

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
	bob, err := authSvc.CreateUser(ctx, "bob", "password123", "user")
	if err != nil {
		t.Fatal(err)
	}

	login := func(username string) *http.Client {
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		r, e := c.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":"password123"}`, username)))
		if e != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("login %s failed: %v %v", username, e, r)
		}
		r.Body.Close()
		return c
	}
	aliceClient := login("alice")
	bobClient := login("bob")

	seedEntry := func(uid int64, guid, title, body string) int64 {
		var fid int64
		_ = store.DB.QueryRowContext(ctx, `SELECT id FROM feeds WHERE user_id = ? LIMIT 1`, uid).Scan(&fid)
		if fid == 0 {
			r, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'F', ?)`, uid, fmt.Sprintf("https://u%d.example.com/rss", uid))
			fid, _ = r.LastInsertId()
		}
		r, e := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at)
			VALUES (?, ?, 'F', ?, ?, ?, 'sum', ?, ?)
		`, uid, fid, guid, title, "https://example.com/"+guid, body, time.Now().UTC())
		if e != nil {
			t.Fatal(e)
		}
		id, _ := r.LastInsertId()
		return id
	}

	eSQLite := seedEntry(alice.ID, "a1", "SQLite 嵌入式存储优化", "<p>深入理解数据库存储引擎</p>")
	eGo := seedEntry(alice.ID, "a2", "Go 并发编程实战", "<p>Go 协程与通道</p>")
	_ = seedEntry(alice.ID, "a3", "手冲咖啡风味指南", "<p>咖啡烘焙与冲煮</p>")
	eBob := seedEntry(bob.ID, "b1", "Bob 的 SQLite 笔记", "<p>私有数据库文章</p>")

	// 1. Non-admin cannot call /api/admin/embedding/test.
	respForbid, _ := bobClient.Post(appSrv.URL+"/api/admin/embedding/test", "application/json", strings.NewReader(`{}`))
	if respForbid.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin embedding test, got %d", respForbid.StatusCode)
	}
	respForbid.Body.Close()

	// 2. Admin saves embedding config and tests connectivity.
	reqSet, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(fmt.Sprintf(`{
		"settings": {
			"embedding_enabled": "true",
			"embedding_base_url": %q,
			"embedding_model": "mock-embed-v1",
			"embedding_api_key": "sk-mock-key"
		}
	}`, mockEmbed.URL+"/v1")))
	reqSet.Header.Set("Content-Type", "application/json")
	respSet, err := aliceClient.Do(reqSet)
	if err != nil || respSet.StatusCode != http.StatusOK {
		t.Fatalf("save embedding settings failed: %v %v", err, respSet)
	}
	var setOut struct {
		Settings map[string]string `json:"settings"`
	}
	_ = json.NewDecoder(respSet.Body).Decode(&setOut)
	respSet.Body.Close()
	if setOut.Settings["embedding_api_key"] != "" || setOut.Settings["embedding_has_api_key"] != "true" {
		t.Fatalf("embedding_api_key must be redacted in PUT /api/settings response: %+v", setOut.Settings)
	}

	respTest, err := aliceClient.Post(appSrv.URL+"/api/admin/embedding/test", "application/json", strings.NewReader(`{}`))
	if err != nil || respTest.StatusCode != http.StatusOK {
		t.Fatalf("admin embedding test failed: %v %v", err, respTest)
	}
	var testOut struct {
		OK         bool `json:"ok"`
		Dimensions int  `json:"dimensions"`
	}
	_ = json.NewDecoder(respTest.Body).Decode(&testOut)
	respTest.Body.Close()
	if !testOut.OK || testOut.Dimensions != 3 {
		t.Fatalf("unexpected embedding test result: %+v", testOut)
	}

	// 3. Trigger reindex for Alice and Bob, then wait for completion.
	for _, cl := range []*http.Client{aliceClient, bobClient} {
		rRe, eRe := cl.Post(appSrv.URL+"/api/vector/reindex", "application/json", strings.NewReader(`{"limit":100}`))
		if eRe != nil || rRe.StatusCode != http.StatusAccepted {
			t.Fatalf("reindex failed: %v %v", eRe, rRe)
		}
		rRe.Body.Close()
	}
	apiSrv.vector.Wait()

	// Verify vector status for Alice.
	rStat, _ := aliceClient.Get(appSrv.URL + "/api/vector/status")
	var statOut struct {
		Ready          bool `json:"ready"`
		TotalEntries   int  `json:"total_entries"`
		IndexedEntries int  `json:"indexed_entries"`
	}
	_ = json.NewDecoder(rStat.Body).Decode(&statOut)
	rStat.Body.Close()
	if !statOut.Ready || statOut.TotalEntries != 3 || statOut.IndexedEntries != 3 {
		t.Fatalf("unexpected alice vector status: %+v", statOut)
	}

	// 4. Semantic search for Alice must rank eSQLite #1, eGo #2, exclude Coffee, and NEVER return Bob's entry.
	rSearch, err := aliceClient.Get(appSrv.URL + "/api/entries/semantic-search?q=数据库存储")
	if err != nil || rSearch.StatusCode != http.StatusOK {
		t.Fatalf("semantic-search failed: %v %v", err, rSearch)
	}
	var searchOut struct {
		Entries []db.SimilarEntry `json:"entries"`
	}
	_ = json.NewDecoder(rSearch.Body).Decode(&searchOut)
	rSearch.Body.Close()
	if len(searchOut.Entries) != 2 || searchOut.Entries[0].ID != eSQLite || searchOut.Entries[1].ID != eGo {
		t.Fatalf("unexpected semantic search ranking: %+v", searchOut.Entries)
	}

	// 5. Similar entries for eSQLite returns eGo, and Bob cannot read Alice's entry similarity (404).
	rSim, err := aliceClient.Get(fmt.Sprintf("%s/api/entries/%d/similar", appSrv.URL, eSQLite))
	if err != nil || rSim.StatusCode != http.StatusOK {
		t.Fatalf("similar entries failed: %v %v", err, rSim)
	}
	var simOut struct {
		Entries []db.SimilarEntry `json:"entries"`
	}
	_ = json.NewDecoder(rSim.Body).Decode(&simOut)
	rSim.Body.Close()
	if len(simOut.Entries) != 1 || simOut.Entries[0].ID != eGo {
		t.Fatalf("unexpected similar entries: %+v", simOut.Entries)
	}

	rBobSim, _ := bobClient.Get(fmt.Sprintf("%s/api/entries/%d/similar", appSrv.URL, eSQLite))
	if rBobSim.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when Bob requests similar for Alice's entry, got %d", rBobSim.StatusCode)
	}
	rBobSim.Body.Close()

	// 6. MCP server automatically exposes semantic_search and executes it with strict user isolation.
	respTok, _ := aliceClient.Post(appSrv.URL+"/api/auth/tokens", "application/json", strings.NewReader(`{"client_type":"mcp","client_name":"VecMCP"}`))
	var tokOut struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(respTok.Body).Decode(&tokOut)
	respTok.Body.Close()

	mcpReq, _ := http.NewRequest(http.MethodPost, appSrv.URL+"/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"semantic_search","arguments":{"query":"数据库存储","limit":5}}}`))
	mcpReq.Header.Set("Authorization", "Bearer "+tokOut.Token)
	mcpReq.Header.Set("Content-Type", "application/json")
	mcpResp, err := http.DefaultClient.Do(mcpReq)
	if err != nil || mcpResp.StatusCode != http.StatusOK {
		t.Fatalf("MCP semantic_search failed: %v %v", err, mcpResp)
	}
	var mcpRaw map[string]any
	_ = json.NewDecoder(mcpResp.Body).Decode(&mcpRaw)
	mcpResp.Body.Close()
	mcpBytes, _ := json.Marshal(mcpRaw)
	if !strings.Contains(string(mcpBytes), "SQLite 嵌入式存储优化") || strings.Contains(string(mcpBytes), "Bob") || eBob == 0 {
		t.Fatalf("unexpected MCP semantic_search result: %s", string(mcpBytes))
	}

	// 7. MCP token MUST be blocked (403) on vector & admin embedding REST endpoints.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/vector/status"},
		{http.MethodPost, "/api/vector/reindex"},
		{http.MethodGet, "/api/entries/semantic-search?q=sqlite"},
		{http.MethodPost, "/api/admin/embedding/test"},
	} {
		rChk, _ := http.NewRequest(tc.method, appSrv.URL+tc.path, strings.NewReader(`{}`))
		rChk.Header.Set("Authorization", "Bearer "+tokOut.Token)
		rChk.Header.Set("Content-Type", "application/json")
		respChk, _ := http.DefaultClient.Do(rChk)
		respChk.Body.Close()
		if respChk.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for MCP token on %s %s, got %d", tc.method, tc.path, respChk.StatusCode)
		}
	}

	// 8. Admin embedding test MUST NOT leak saved API key to a different host or when clear_api_key=true.
	var receivedAuth string
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0,0]}]}`))
	}))
	defer otherSrv.Close()

	respOther, err := aliceClient.Post(appSrv.URL+"/api/admin/embedding/test", "application/json", strings.NewReader(fmt.Sprintf(`{
		"base_url": %q,
		"model": "ollama-local"
	}`, otherSrv.URL+"/v1")))
	if err != nil || respOther.StatusCode != http.StatusOK {
		t.Fatalf("cross-host test failed: %v %v", err, respOther)
	}
	respOther.Body.Close()
	if receivedAuth != "" {
		t.Fatalf("saved API key leaked to a different host! got Authorization=%q", receivedAuth)
	}

	// Explicit clear_api_key=true on same host must fail auth on mockEmbed (proving saved key was NOT sent).
	respCleared, _ := aliceClient.Post(appSrv.URL+"/api/admin/embedding/test", "application/json", strings.NewReader(fmt.Sprintf(`{
		"base_url": %q,
		"model": "mock-embed-v1",
		"clear_api_key": true
	}`, mockEmbed.URL+"/v1")))
	if respCleared.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 when clear_api_key=true omits auth header, got %d", respCleared.StatusCode)
	}
	respCleared.Body.Close()
}

func TestVectorReviewFixesDimensionsCursorAndPartialFailure(t *testing.T) {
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

	// Mock server: returns requested dimensions when >0, or default 4 dims when omitted/0; fails batch containing "FAIL_BATCH_TOKEN".
	mockEmbed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		dims := req.Dimensions
		if dims <= 0 {
			dims = 4
		}
		for _, txt := range req.Input {
			if strings.Contains(txt, "FAIL_BATCH_TOKEN") {
				http.Error(w, `{"error":{"message":"simulated upstream failure"}}`, http.StatusInternalServerError)
				return
			}
		}
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, 0, len(req.Input))
		for i := range req.Input {
			vec := make([]float32, dims)
			vec[0] = 1
			data = append(data, item{Index: i, Embedding: vec})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer mockEmbed.Close()

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	ctx := context.Background()
	admin, err := authSvc.SetupUser(ctx, "admin", "password123")
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	rLogin, err := client.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	if err != nil || rLogin.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %v %v", err, rLogin)
	}
	rLogin.Body.Close()

	feedRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'VecFeed', 'https://vec.example.com/rss')`, admin.ID)
	fid, _ := feedRes.LastInsertId()
	seed := func(guid, title string) int64 {
		r, e := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at)
			VALUES (?, ?, 'VecFeed', ?, ?, ?, 'sum', '<p>hello world</p>', ?)
		`, admin.ID, fid, guid, title, "https://vec.example.com/"+guid, time.Now().UTC())
		if e != nil {
			t.Fatal(e)
		}
		id, _ := r.LastInsertId()
		return id
	}
	e1 := seed("g1", "Alpha Article")
	_ = seed("g2", "Beta Article")

	// 1. Out-of-range dimensions on /api/admin/embedding/test must return 400 Bad Request.
	for _, badBody := range []string{
		fmt.Sprintf(`{"base_url":%q,"model":"m1","dimensions":-1}`, mockEmbed.URL+"/v1"),
		fmt.Sprintf(`{"base_url":%q,"model":"m1","dimensions":5000}`, mockEmbed.URL+"/v1"),
	} {
		respBad, err := client.Post(appSrv.URL+"/api/admin/embedding/test", "application/json", strings.NewReader(badBody))
		if err != nil {
			t.Fatal(err)
		}
		respBad.Body.Close()
		if respBad.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for out-of-range dimensions %s, got %d", badBody, respBad.StatusCode)
		}
	}

	// 2. Index with explicit dimensions=2, then switch back to dimensions=0 (default=4).
	putSettings := func(dims string) {
		req, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(fmt.Sprintf(`{
			"settings": {
				"embedding_enabled": "true",
				"embedding_base_url": %q,
				"embedding_model": "m1",
				"embedding_dimensions": %q
			}
		}`, mockEmbed.URL+"/v1", dims)))
		req.Header.Set("Content-Type", "application/json")
		resp, e := client.Do(req)
		if e != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT settings dims=%s failed: %v %v", dims, e, resp)
		}
		resp.Body.Close()
	}

	putSettings("2")
	r1, _ := client.Post(appSrv.URL+"/api/vector/reindex", "application/json", strings.NewReader(`{}`))
	r1.Body.Close()
	apiSrv.vector.Wait()

	// Switch back to dims=0 (provider default is 4). Trigger incremental reindex without force:
	// it must probe default dims=4, detect the 2-dim rows as mismatched, and rebuild them to 4 dims.
	putSettings("0")
	r2, _ := client.Post(appSrv.URL+"/api/vector/reindex", "application/json", strings.NewReader(`{"force":false}`))
	r2.Body.Close()
	apiSrv.vector.Wait()

	rStat, _ := client.Get(appSrv.URL + "/api/vector/status")
	var stat struct {
		IndexedEntries    int `json:"indexed_entries"`
		OtherModelEntries int `json:"other_model_entries"`
		Job               struct {
			Succeeded int `json:"succeeded"`
			Skipped   int `json:"skipped"`
			Failed    int `json:"failed"`
		} `json:"job"`
	}
	_ = json.NewDecoder(rStat.Body).Decode(&stat)
	rStat.Body.Close()
	if stat.IndexedEntries != 2 || stat.OtherModelEntries != 0 || stat.Job.Succeeded != 2 {
		t.Fatalf("expected 2 entries rebuilt to default dims=4, got %+v", stat)
	}

	// Semantic search must now match the rebuilt 4-dim vectors.
	rSearch, err := client.Get(appSrv.URL + "/api/entries/semantic-search?q=alpha")
	if err != nil || rSearch.StatusCode != http.StatusOK {
		t.Fatalf("semantic search after dims=0 switch failed: %v %v", err, rSearch)
	}
	var searchRes struct {
		Total int `json:"total"`
	}
	_ = json.NewDecoder(rSearch.Body).Decode(&searchRes)
	rSearch.Body.Close()
	if searchRes.Total != 2 {
		t.Fatalf("expected 2 semantic hits after switching dims 2->0, got %d", searchRes.Total)
	}

	// 3. Metadata-only updated_at bump with unchanged content should skip embedding via ExistingHash.
	if _, err := store.DB.ExecContext(ctx, `UPDATE entries SET updated_at = datetime('now', '+5 minutes') WHERE id = ?`, e1); err != nil {
		t.Fatal(err)
	}
	rSkip, _ := client.Post(appSrv.URL+"/api/vector/reindex", "application/json", strings.NewReader(`{"force":false}`))
	rSkip.Body.Close()
	apiSrv.vector.Wait()
	jobSkip := apiSrv.vector.GetUserJobStatus(admin.ID)
	if jobSkip.Skipped != 1 || jobSkip.Succeeded != 0 {
		t.Fatalf("expected unchanged updated_at entry to be skipped, got %+v", jobSkip)
	}

	// 4. Cursor-paginated force=true with limit=0 across >16 entries + partial batch failure.
	for i := 0; i < 18; i++ {
		seed(fmt.Sprintf("ok-%d", i), fmt.Sprintf("Normal Entry %d", i))
	}
	seed("fail-1", "FAIL_BATCH_TOKEN Entry")
	rForce, err := client.Post(appSrv.URL+"/api/vector/reindex", "application/json", strings.NewReader(`{"force":true,"limit":0}`))
	if err != nil || rForce.StatusCode != http.StatusAccepted {
		t.Fatalf("force reindex failed: %v %v", err, rForce)
	}
	rForce.Body.Close()
	apiSrv.vector.Wait()
	jobForce := apiSrv.vector.GetUserJobStatus(admin.ID)
	if jobForce.Total != 21 || jobForce.Processed != 21 || jobForce.Succeeded == 0 || jobForce.Failed == 0 {
		t.Fatalf("expected partial batch failure + succeeded batches across 21 entries, got %+v", jobForce)
	}
}
