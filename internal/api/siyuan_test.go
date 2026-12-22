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
	"time"

	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/feedweir/feedweir/internal/webui"
)

func TestSiYuanAPIAuthRedactionSyncAndAutoTrigger(t *testing.T) {
	var createHits atomic.Int32
	var appendHits atomic.Int32
	sySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Token sy-secret-999" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/notebook/lsNotebooks":
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":{"notebooks":[{"id":"nb-1","name":"Inbox","closed":false}]}}`))
		case "/api/filetree/createDocWithMd":
			n := createHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "", "data": fmt.Sprintf("sy-doc-%d", n)})
		case "/api/attr/setBlockAttrs":
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":null}`))
		case "/api/attr/getBlockAttrs":
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":{}}`))
		case "/api/block/appendBlock":
			appendHits.Add(1)
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer sySrv.Close()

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
		r, pErr := c.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":"password123"}`, username)))
		if pErr != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("login %s failed: %v %v", username, pErr, r)
		}
		r.Body.Close()
		return c
	}
	aliceClient := login("alice")
	bobClient := login("bob")

	// Test connection endpoint lists notebooks.
	testResp, err := aliceClient.Post(
		appSrv.URL+"/api/siyuan/test",
		"application/json",
		strings.NewReader(fmt.Sprintf(`{"base_url":%q,"api_token":"sy-secret-999"}`, sySrv.URL)),
	)
	if err != nil || testResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from siyuan test, got %v %v", err, testResp)
	}
	testResp.Body.Close()

	// Save config and verify token is never returned in JSON.
	putReq, _ := http.NewRequest(
		http.MethodPut,
		appSrv.URL+"/api/siyuan/config",
		strings.NewReader(fmt.Sprintf(`{
			"enabled": true,
			"base_url": %q,
			"api_token": "sy-secret-999",
			"notebook_id": "nb-1",
			"path_prefix": "/FeedWeir",
			"auto_on_read_later": true,
			"auto_on_archive_media": true,
			"auto_on_annotation": true,
			"upload_assets": true
		}`, sySrv.URL)),
	)
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := aliceClient.Do(putReq)
	if err != nil {
		t.Fatal(err)
	}
	var view db.SiYuanConfigView
	_ = json.NewDecoder(putResp.Body).Decode(&view)
	putResp.Body.Close()
	rawView, _ := json.Marshal(view)
	if putResp.StatusCode != http.StatusOK || !view.HasToken || strings.Contains(string(rawView), "sy-secret-999") {
		t.Fatalf("unexpected siyuan config view: status=%d json=%s", putResp.StatusCode, string(rawView))
	}

	// Seed entry for Alice.
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'F', 'https://f.example.com/rss')`, alice.ID)
	feedID, _ := fRes.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html, published_at) VALUES (?, ?, 'e1', 'Entry 1', '<p>hello</p>', ?)`, alice.ID, feedID, time.Now().UTC())
	entryID, _ := eRes.LastInsertId()

	// Trigger read_later auto-sync.
	patchReq, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/entries/%d", appSrv.URL, entryID), strings.NewReader(`{"is_read_later":true}`))
	patchReq.Header.Set("Content-Type", "application/json")
	patchResp, err := aliceClient.Do(patchReq)
	if err != nil {
		t.Fatal(err)
	}
	patchResp.Body.Close()
	apiSrv.Wait()
	if createHits.Load() != 1 {
		t.Fatalf("expected 1 auto-created siyuan doc on read_later, got %d", createHits.Load())
	}

	// Adding annotation triggers incremental appendBlock.
	annResp, err := aliceClient.Post(
		fmt.Sprintf("%s/api/entries/%d/annotations", appSrv.URL, entryID),
		"application/json",
		strings.NewReader(`{"view_mode":"feed","quote_text":"hello","note":"key point"}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	annResp.Body.Close()
	apiSrv.Wait()
	if appendHits.Load() != 1 {
		t.Fatalf("expected 1 incremental appendBlock on annotation, got %d", appendHits.Load())
	}

	// Bob cannot sync Alice's entry.
	bobSyncResp, err := bobClient.Post(fmt.Sprintf("%s/api/siyuan/sync-entry/%d", appSrv.URL, entryID), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	bobSyncResp.Body.Close()
	if bobSyncResp.StatusCode == http.StatusOK {
		t.Fatal("expected bob blocked from syncing alice's entry")
	}

	// Regression: invalid PUT with clear_token=true and enabled=true (empty base_url) must return 400 and preserve token.
	badPutReq, _ := http.NewRequest(
		http.MethodPut,
		appSrv.URL+"/api/siyuan/config",
		strings.NewReader(`{"enabled":true,"base_url":"","clear_token":true,"notebook_id":"nb-1"}`),
	)
	badPutReq.Header.Set("Content-Type", "application/json")
	badPutResp, err := aliceClient.Do(badPutReq)
	if err != nil {
		t.Fatal(err)
	}
	badPutResp.Body.Close()
	if badPutResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid siyuan config update, got %d", badPutResp.StatusCode)
	}
	hasTok, _ := store.HasUserSecret(ctx, alice.ID, db.SecretSiYuanAPIToken)
	if !hasTok {
		t.Fatal("expected saved siyuan token preserved when config update returns 400")
	}
}
