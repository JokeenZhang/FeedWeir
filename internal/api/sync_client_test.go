package api

import (
	"bytes"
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

func newTestSyncServer(t *testing.T, corsOrigins []string) (*Server, *httptest.Server, *db.Store) {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		CORSOrigins:       corsOrigins,
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	fetcherSvc.SetMediaService(mediaSvc)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	t.Cleanup(apiSrv.Wait)

	srv := httptest.NewServer(apiSrv.Handler())
	t.Cleanup(srv.Close)
	return apiSrv, srv, store
}

func doBearerJSON(t *testing.T, method, url, bearer string, body any) *http.Response {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestBearerAuthTokensAndDisabledRevocation(t *testing.T) {
	_, srv, store := newTestSyncServer(t, nil)

	// Setup admin via web cookie
	jar, _ := cookiejar.New(nil)
	webClient := &http.Client{Jar: jar}
	resp, err := webClient.Post(srv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %v %v", resp, err)
	}
	resp.Body.Close()

	// Create user alice
	resp, err = webClient.Post(srv.URL+"/api/admin/users", "application/json", strings.NewReader(`{"username":"alice","password":"alicepass123","role":"user"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create user failed: %v %v", resp, err)
	}
	var createRes struct {
		User auth.User `json:"user"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&createRes)
	resp.Body.Close()

	// Login alice as harmonyos client
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username":    "alice",
		"password":    "alicepass123",
		"client_type": "harmonyos",
		"client_name": "Mate 60 Pro",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("alice harmonyos login failed: %d", resp.StatusCode)
	}
	if len(resp.Cookies()) != 0 {
		t.Fatalf("non-web login should not set session cookie")
	}
	var loginRes struct {
		User      auth.User `json:"user"`
		Token     string    `json:"token"`
		ExpiresAt string    `json:"expires_at"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&loginRes)
	resp.Body.Close()
	if loginRes.Token == "" || loginRes.ExpiresAt == "" || loginRes.User.Username != "alice" {
		t.Fatalf("unexpected login response: %+v", loginRes)
	}

	// Auth status with Bearer
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/auth/status", loginRes.Token, nil)
	var statusRes map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&statusRes)
	resp.Body.Close()
	if statusRes["authenticated"] != true || statusRes["auth_method"] != "bearer" {
		t.Fatalf("expected bearer auth status, got %+v", statusRes)
	}

	// Strict Bearer check: invalid Authorization header must NOT fall back to web cookie
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/auth/status", nil)
	req.Header.Set("Authorization", "Bearer invalid-token")
	resp, err = webClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var strictRes map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&strictRes)
	resp.Body.Close()
	if strictRes["authenticated"] != false {
		t.Fatalf("expected invalid bearer to NOT fall back to cookie, got %+v", strictRes)
	}

	// Alice mints extra token and lists her tokens
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/tokens", loginRes.Token, map[string]string{
		"client_type": "desktop",
		"client_name": "MacBook",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create token failed: %d", resp.StatusCode)
	}
	var minted struct {
		Session auth.SessionInfo `json:"session"`
		Token   string           `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&minted)
	resp.Body.Close()
	if minted.Token == "" || minted.Session.ClientName != "MacBook" {
		t.Fatalf("unexpected minted token: %+v", minted)
	}

	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/auth/tokens", loginRes.Token, nil)
	var listRes struct {
		Tokens []auth.SessionInfo `json:"tokens"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listRes)
	resp.Body.Close()
	if len(listRes.Tokens) != 2 {
		t.Fatalf("expected 2 active tokens for alice, got %d", len(listRes.Tokens))
	}

	// Admin cannot revoke alice's token via user endpoint (IDOR check)
	req, _ = http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/auth/tokens/%d", srv.URL, minted.Session.ID), nil)
	resp, _ = webClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when admin tries to delete alice token via user route, got %d", resp.StatusCode)
	}

	// Alice signs a media URL before being disabled
	assetRel := "aa/" + strings.Repeat("a", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, "aa"), 0o755)
	_ = os.WriteFile(filepath.Join(store.AssetsDir, filepath.FromSlash(assetRel)), []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, 0o644)
	if _, err := store.DB.ExecContext(context.Background(), `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (?, NULL, 'alice-aa', 'AliceImg', ?)`, createRes.User.ID, `<img src="/api/media/asset/`+assetRel+`">`); err != nil {
		t.Fatal(err)
	}
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/media/sign", loginRes.Token, map[string]any{
		"paths": []string{"/api/media/asset/" + assetRel},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sign media failed: %d", resp.StatusCode)
	}
	var signRes struct {
		Items []struct {
			SignedURL string `json:"signed_url"`
		} `json:"items"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&signRes)
	resp.Body.Close()

	// Alice changes password via Bearer -> gets fresh token, old tokens invalidated
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/password", loginRes.Token, map[string]string{
		"current_password": "alicepass123",
		"new_password":     "alicepass456",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("change password via bearer failed: %d", resp.StatusCode)
	}
	var pwdRes struct {
		OK    bool   `json:"ok"`
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&pwdRes)
	resp.Body.Close()
	if !pwdRes.OK || pwdRes.Token == "" {
		t.Fatalf("expected new bearer token after password change, got %+v", pwdRes)
	}

	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/feeds", minted.Token, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old minted token invalidated after password change, got %d", resp.StatusCode)
	}

	// Admin disables alice -> Bearer token & previously signed HMAC media URL must both immediately fail
	req, _ = http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/admin/users/%d", srv.URL, createRes.User.ID), strings.NewReader(`{"disabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = webClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disable user failed: %d", resp.StatusCode)
	}

	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/feeds", pwdRes.Token, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for disabled user's bearer token, got %d", resp.StatusCode)
	}

	resp, err = http.Get(srv.URL + signRes.Items[0].SignedURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for disabled user's signed media URL, got %d", resp.StatusCode)
	}
}

func TestCSRFBearerExemptionAndCORSWhitelist(t *testing.T) {
	_, srv, _ := newTestSyncServer(t, []string{"tauri://localhost"})

	jar, _ := cookiejar.New(nil)
	webClient := &http.Client{Jar: jar}
	resp, _ := webClient.Post(srv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	resp.Body.Close()

	// Cross-site POST using Cookie must be blocked with 403
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/entries/mark-read", strings.NewReader(`{"scope":"all"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	resp, _ = webClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin cookie POST, got %d", resp.StatusCode)
	}

	// Obtain Bearer token
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username":    "admin",
		"password":    "password123",
		"client_type": "desktop",
	})
	var loginRes struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&loginRes)
	resp.Body.Close()

	// Cross-origin POST with Bearer must be allowed
	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/entries/mark-read", strings.NewReader(`{"scope":"all"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "tauri://localhost")
	req.Header.Set("Authorization", "Bearer "+loginRes.Token)
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for bearer cross-origin POST, got %d", resp.StatusCode)
	}

	// Whitelisted CORS preflight
	req, _ = http.NewRequest(http.MethodOptions, srv.URL+"/api/sync/bootstrap", nil)
	req.Header.Set("Origin", "tauri://localhost")
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 for whitelisted OPTIONS, got %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "tauri://localhost" {
		t.Fatalf("unexpected ACAO header: %q", got)
	}
	if resp.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("CORS must not emit Allow-Credentials")
	}

	// Non-whitelisted origin must not receive ACAO and cannot login cross-origin
	req, _ = http.NewRequest(http.MethodOptions, srv.URL+"/api/sync/bootstrap", nil)
	req.Header.Set("Origin", "https://evil.example")
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unexpected ACAO for non-whitelisted origin")
	}

	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login", strings.NewReader(`{"username":"admin","password":"password123","client_type":"desktop"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-whitelisted cross-origin login, got %d", resp.StatusCode)
	}

	// Whitelisted CORS origin can call POST /api/auth/login for non-web Bearer token, but NOT web cookie login
	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login", strings.NewReader(`{"username":"admin","password":"password123","client_type":"web"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "tauri://localhost")
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin web cookie login even on whitelisted origin, got %d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login", strings.NewReader(`{"username":"admin","password":"password123","client_type":"desktop","client_name":"WinDesktop"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "tauri://localhost")
	resp, _ = http.DefaultClient.Do(req)
	var corsLogin struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&corsLogin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || corsLogin.Token == "" || len(resp.Cookies()) != 0 {
		t.Fatalf("expected 200 with bearer token and no cookie for whitelisted CORS login, got status=%d token=%q", resp.StatusCode, corsLogin.Token)
	}
}

func TestMediaHMACSigningAndSettingsIsolation(t *testing.T) {
	_, srv, store := newTestSyncServer(t, nil)

	// Setup admin & login via Bearer
	resp := doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/setup", "", map[string]string{"username": "admin", "password": "password123"})
	resp.Body.Close()
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username": "admin", "password": "password123", "client_type": "harmonyos",
	})
	var loginRes struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&loginRes)
	resp.Body.Close()

	// Seed an archived asset
	assetRel := "bb/" + strings.Repeat("b", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, "bb"), 0o755)
	_ = os.WriteFile(filepath.Join(store.AssetsDir, filepath.FromSlash(assetRel)), []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, 0o644)
	if _, err := store.DB.ExecContext(context.Background(), `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, NULL, 'adm-bb', 'AdmImg', ?)`, `<img src="/api/media/asset/`+assetRel+`">`); err != nil {
		t.Fatal(err)
	}

	// Sign valid asset path
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/media/sign", loginRes.Token, map[string]any{
		"paths": []string{"/api/media/asset/" + assetRel},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sign asset failed: %d", resp.StatusCode)
	}
	var signRes struct {
		Items []struct {
			SignedURL string `json:"signed_url"`
		} `json:"items"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&signRes)
	resp.Body.Close()

	// Unauthenticated client can read signed asset
	resp, err := http.Get(srv.URL + signRes.Items[0].SignedURL)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on signed asset, got %v %v", resp, err)
	}
	resp.Body.Close()

	// Tampered signature rejected
	tampered := strings.Replace(signRes.Items[0].SignedURL, "sig=", "sig=00", 1)
	resp, _ = http.Get(srv.URL + tampered)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on tampered signature, got %d", resp.StatusCode)
	}

	// Non-media path rejected at sign endpoint
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/media/sign", loginRes.Token, map[string]any{
		"paths": []string{"/api/feeds"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 signing non-media path, got %d", resp.StatusCode)
	}

	// media_hmac_secret must not be exposed or writable via /api/settings
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/settings", loginRes.Token, nil)
	var setRes struct {
		Settings map[string]string `json:"settings"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&setRes)
	resp.Body.Close()
	if _, exists := setRes.Settings["media_hmac_secret"]; exists {
		t.Fatalf("media_hmac_secret leaked in /api/settings")
	}

	beforeSecret, _ := store.GetOrCreateInternalSecret(context.Background(), "media_hmac_secret")
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/settings", loginRes.Token, map[string]any{
		"settings": map[string]string{"media_hmac_secret": "attacker-secret"},
	})
	resp.Body.Close()
	afterSecret, _ := store.GetOrCreateInternalSecret(context.Background(), "media_hmac_secret")
	if beforeSecret != afterSecret || afterSecret == "attacker-secret" {
		t.Fatalf("media_hmac_secret was overwritten via /api/settings")
	}
}

func TestSyncBootstrapChangesMutationsAndMultiUserIsolation(t *testing.T) {
	ctx := context.Background()
	_, srv, store := newTestSyncServer(t, nil)

	// 1. Setup admin (user 1) & create bob (user 2)
	resp := doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/setup", "", map[string]string{"username": "admin", "password": "password123"})
	resp.Body.Close()
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username": "admin", "password": "password123", "client_type": "desktop",
	})
	var adminLogin struct {
		User  auth.User `json:"user"`
		Token string    `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&adminLogin)
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/admin/users", adminLogin.Token, map[string]string{
		"username": "bob", "password": "bobpassword123", "role": "user",
	})
	var bobCreate struct {
		User auth.User `json:"user"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&bobCreate)
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username": "bob", "password": "bobpassword123", "client_type": "harmonyos", "client_name": "HM7",
	})
	var bobLogin struct {
		User  auth.User `json:"user"`
		Token string    `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&bobLogin)
	resp.Body.Close()

	// Seed admin feed & entry, bob feed & 3 entries
	fAdminRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'AdminFeed', 'https://admin.example/rss')`, adminLogin.User.ID)
	fAdminID, _ := fAdminRes.LastInsertId()
	eAdminRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (?, ?, 'a1', 'AdminOnly', '<p>secret</p>')`, adminLogin.User.ID, fAdminID)
	eAdminID, _ := eAdminRes.LastInsertId()
	_, _ = store.TouchEntrySyncSeq(ctx, eAdminID)

	fBobRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url, default_view, is_pinned, request_cookie) VALUES (?, 'BobFeed', 'https://bob.example/rss', 'embed', 1, 'session=secret')`, bobLogin.User.ID)
	fBobID, _ := fBobRes.LastInsertId()
	oldPublished := time.Now().UTC().AddDate(0, 0, -200)
	var bobEntryIDs []int64
	for i := 1; i <= 3; i++ {
		eRes, err := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, content_html, fulltext_html, has_fulltext, published_at, is_read)
			VALUES (?, ?, ?, ?, '<p>html</p>', '<p>full</p>', 1, ?, ?)
		`, bobLogin.User.ID, fBobID, fmt.Sprintf("b%d", i), fmt.Sprintf("BobPost %d", i), oldPublished, 0)
		if err != nil {
			t.Fatal(err)
		}
		eid, _ := eRes.LastInsertId()
		bobEntryIDs = append(bobEntryIDs, eid)
		_, _ = store.TouchEntrySyncSeq(ctx, eid)
	}

	// Admin & Bob tags
	tAdminRes, _ := store.DB.ExecContext(ctx, `INSERT INTO tags(user_id, name, color) VALUES (?, 'AdminTag', '#000')`, adminLogin.User.ID)
	tAdminID, _ := tAdminRes.LastInsertId()
	tBobRes, _ := store.DB.ExecContext(ctx, `INSERT INTO tags(user_id, name, color) VALUES (?, 'BobTag', '#0ea5e9')`, bobLogin.User.ID)
	tBobID, _ := tBobRes.LastInsertId()

	// 2. Bootstrap for Bob: isolated feeds, no request_cookie leak, no global proxy_url
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/bootstrap", bobLogin.Token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bootstrap failed: %d", resp.StatusCode)
	}
	var boot struct {
		Feeds    []db.Feed         `json:"feeds"`
		Tags     []db.Tag          `json:"tags"`
		Settings map[string]string `json:"settings"`
		SyncSeq  int64             `json:"sync_seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&boot)
	resp.Body.Close()
	if len(boot.Feeds) != 1 || boot.Feeds[0].Title != "BobFeed" || boot.Feeds[0].DefaultView != "embed" || !boot.Feeds[0].IsPinned || !boot.Feeds[0].HasCookie {
		t.Fatalf("unexpected bob bootstrap feeds: %+v", boot.Feeds)
	}
	if _, hasGlobal := boot.Settings["proxy_url"]; hasGlobal {
		t.Fatalf("non-admin bootstrap must not include global settings")
	}

	// 3. Paginated changes with include_content=false
	var collected []db.Entry
	var since int64
	for {
		resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d&limit=2&include_content=false", srv.URL, since), bobLogin.Token, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("changes failed: %d", resp.StatusCode)
		}
		var page struct {
			Entries []db.Entry `json:"entries"`
			HasMore bool       `json:"has_more"`
			NextSeq int64      `json:"next_seq"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		collected = append(collected, page.Entries...)
		since = page.NextSeq
		if !page.HasMore {
			break
		}
	}
	if len(collected) != 3 {
		t.Fatalf("expected 3 bob entries via paginated sync, got %d", len(collected))
	}
	for _, e := range collected {
		if e.ContentHTML != "" || e.FulltextHTML != "" || e.UserID != bobLogin.User.ID {
			t.Fatalf("expected omitted content and strict user isolation, got %+v", e)
		}
	}

	// 4. GET /api/entries?omit_content=true vs default
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/entries?scope=all&omit_content=true", bobLogin.Token, nil)
	var listOmit struct {
		Entries []db.Entry `json:"entries"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listOmit)
	resp.Body.Close()
	if len(listOmit.Entries) != 3 || listOmit.Entries[0].ContentHTML != "" {
		t.Fatalf("expected omitted content on list endpoint, got %+v", listOmit.Entries)
	}

	// 5. Offline mutations batch: valid + IDOR blocked per-item
	trueVal := true
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/sync/mutations", bobLogin.Token, map[string]any{
		"mutations": []map[string]any{
			{"client_mutation_id": "m1", "op": "set_read", "entry_id": bobEntryIDs[0], "value": trueVal},
			{"client_mutation_id": "m2", "op": "set_read_later", "entry_id": bobEntryIDs[0], "value": trueVal},
			{"client_mutation_id": "m3", "op": "attach_tag", "entry_id": bobEntryIDs[0], "tag_id": tBobID},
			{"client_mutation_id": "m4", "op": "set_read", "entry_id": eAdminID, "value": trueVal},
			{"client_mutation_id": "m5", "op": "attach_tag", "entry_id": bobEntryIDs[1], "tag_id": tAdminID},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mutations failed: %d", resp.StatusCode)
	}
	var mutRes struct {
		Results []syncMutationResult `json:"results"`
		SyncSeq int64                `json:"sync_seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&mutRes)
	resp.Body.Close()
	if len(mutRes.Results) != 5 || !mutRes.Results[0].OK || !mutRes.Results[1].OK || !mutRes.Results[2].OK || mutRes.Results[3].OK || mutRes.Results[4].OK {
		t.Fatalf("unexpected mutation results (expected IDOR items rejected): %+v", mutRes.Results)
	}

	// Verify changes since previous `since` returns updated entry 0 (protected), then prune & delete feed -> tombstones isolated
	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d", srv.URL, since), bobLogin.Token, nil)
	var delta struct {
		Entries []db.Entry `json:"entries"`
		NextSeq int64      `json:"next_seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&delta)
	resp.Body.Close()
	if len(delta.Entries) != 1 || !delta.Entries[0].IsRead || !delta.Entries[0].IsReadLater || len(delta.Entries[0].Tags) != 1 {
		t.Fatalf("expected delta with updated entry 0, got %+v", delta.Entries)
	}
	since = delta.NextSeq

	// Mark entry 1 read and prune (entry 0 is protected by read_later+tag; entry 1 is expired read; entry 2 is expired unread)
	_, _ = store.DB.ExecContext(ctx, `UPDATE entries SET is_read = 1 WHERE id = ?`, bobEntryIDs[1])
	pruned, _, err := store.PruneOldEntries(ctx, 180, 180)
	if err != nil || pruned != 2 {
		t.Fatalf("expected 2 pruned bob entries, got pruned=%d err=%v", pruned, err)
	}

	// Bob sees deleted_entry_ids for entry 1 & 2, Admin sees 0 deletions!
	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d", srv.URL, since), bobLogin.Token, nil)
	var bobDel struct {
		DeletedEntryIDs []int64 `json:"deleted_entry_ids"`
		NextSeq         int64   `json:"next_seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&bobDel)
	resp.Body.Close()
	if len(bobDel.DeletedEntryIDs) != 2 {
		t.Fatalf("expected 2 tombstones for bob, got %v", bobDel.DeletedEntryIDs)
	}

	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d", srv.URL, since), adminLogin.Token, nil)
	var adminDel struct {
		Entries         []db.Entry `json:"entries"`
		DeletedEntryIDs []int64    `json:"deleted_entry_ids"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&adminDel)
	resp.Body.Close()
	if len(adminDel.DeletedEntryIDs) != 0 || len(adminDel.Entries) != 0 {
		t.Fatalf("expected zero bob tombstones/entries leaked to admin, got %+v", adminDel)
	}

	// DeleteFeedPreservingProtected with mixed protected + unprotected entries:
	// Create a second feed with 1 protected and 1 unprotected entry, delete it, and verify tombstone + detached entry
	fBob2Res, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'BobFeed2', 'https://bob2.example/rss')`, bobLogin.User.ID)
	fBob2ID, _ := fBob2Res.LastInsertId()
	eProtRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read_later) VALUES (?, ?, 'p1', 'Protected', 1)`, bobLogin.User.ID, fBob2ID)
	eProtID, _ := eProtRes.LastInsertId()
	eUnprotRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read_later) VALUES (?, ?, 'u1', 'Unprotected', 0)`, bobLogin.User.ID, fBob2ID)
	eUnprotID, _ := eUnprotRes.LastInsertId()
	_, _ = store.TouchEntriesSyncSeq(ctx, []int64{eProtID, eUnprotID})

	// Sync up to before delete
	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d", srv.URL, bobDel.NextSeq), bobLogin.Token, nil)
	var preFeedDel struct {
		NextSeq int64 `json:"next_seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&preFeedDel)
	resp.Body.Close()

	if err := store.DeleteFeedPreservingProtected(ctx, bobLogin.User.ID, fBob2ID); err != nil {
		t.Fatalf("delete feed 2 failed: %v", err)
	}
	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d", srv.URL, preFeedDel.NextSeq), bobLogin.Token, nil)
	var afterFeedDel struct {
		Entries         []db.Entry `json:"entries"`
		DeletedEntryIDs []int64    `json:"deleted_entry_ids"`
		NextSeq         int64      `json:"next_seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&afterFeedDel)
	resp.Body.Close()
	if len(afterFeedDel.Entries) != 1 || afterFeedDel.Entries[0].ID != eProtID || afterFeedDel.Entries[0].FeedID != 0 {
		t.Fatalf("expected detached protected entry with bumped sync_seq, got %+v", afterFeedDel.Entries)
	}
	if len(afterFeedDel.DeletedEntryIDs) != 1 || afterFeedDel.DeletedEntryIDs[0] != eUnprotID {
		t.Fatalf("expected unprotected entry %d in deleted_entry_ids, got %v", eUnprotID, afterFeedDel.DeletedEntryIDs)
	}

	// Admin must not see Bob's delete tombstone
	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d", srv.URL, preFeedDel.NextSeq), adminLogin.Token, nil)
	var adminCheck struct {
		DeletedEntryIDs []int64 `json:"deleted_entry_ids"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&adminCheck)
	resp.Body.Close()
	if len(adminCheck.DeletedEntryIDs) != 0 {
		t.Fatalf("expected zero tombstones leaked to admin, got %v", adminCheck.DeletedEntryIDs)
	}

	// Idempotent replay of set_read (already read) must not advance sync_seq
	curSeqBeforeReplay := afterFeedDel.NextSeq
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/sync/mutations", bobLogin.Token, map[string]any{
		"mutations": []map[string]any{
			{"client_mutation_id": "replay-read", "op": "set_read", "entry_id": bobEntryIDs[0], "value": true},
		},
	})
	var replayRes struct {
		Results []syncMutationResult `json:"results"`
		SyncSeq int64                `json:"sync_seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&replayRes)
	resp.Body.Close()
	if !replayRes.Results[0].OK || replayRes.SyncSeq != curSeqBeforeReplay {
		t.Fatalf("expected idempotent replay to keep sync_seq=%d, got %d (%+v)", curSeqBeforeReplay, replayRes.SyncSeq, replayRes.Results)
	}

	// detach_tag & mark_scope_read (scoped to bob only, admin unaffected)
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/sync/mutations", bobLogin.Token, map[string]any{
		"mutations": []map[string]any{
			{"client_mutation_id": "detach-1", "op": "detach_tag", "entry_id": bobEntryIDs[0], "tag_id": tBobID},
			{"client_mutation_id": "mark-all", "op": "mark_scope_read", "scope": "all"},
		},
	})
	var mut2 struct {
		Results []syncMutationResult `json:"results"`
		SyncSeq int64                `json:"sync_seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&mut2)
	resp.Body.Close()
	if !mut2.Results[0].OK || !mut2.Results[1].OK {
		t.Fatalf("expected detach_tag and mark_scope_read OK, got %+v", mut2.Results)
	}
	var adminUnread int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ? AND is_read = 0`, adminLogin.User.ID).Scan(&adminUnread)
	if adminUnread != 1 {
		t.Fatalf("bob's mark_scope_read must not mark admin entry read, got unread=%d", adminUnread)
	}

	// reset_required when since_seq > latest_seq
	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d", srv.URL, mut2.SyncSeq+100), bobLogin.Token, nil)
	var resetRes struct {
		ResetRequired bool `json:"reset_required"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&resetRes)
	resp.Body.Close()
	if !resetRes.ResetRequired {
		t.Fatalf("expected reset_required=true when since_seq exceeds latest_seq")
	}
}

func TestRESTWritesAndProxyMediaHMACAdvanceSyncSeq(t *testing.T) {
	_, srv, store := newTestSyncServer(t, nil)

	// Upstream mock RSS + image server
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	var upURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss.xml":
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>SyncFeed</title><link>%s</link><item><guid>g1</guid><title>Synced Post</title><link>%s/p1</link><description>Desc</description></item></channel></rss>`, upURL, upURL)
		case "/img.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		}
	}))
	defer upstream.Close()
	upURL = upstream.URL

	// Setup & login via Bearer
	resp := doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/setup", "", map[string]string{"username": "admin", "password": "password123"})
	resp.Body.Close()
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username": "admin", "password": "password123", "client_type": "desktop",
	})
	var loginRes struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&loginRes)
	resp.Body.Close()

	// Create feed (triggers FetchFeed synchronously) -> entry must have sync_seq > 0
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/feeds", loginRes.Token, map[string]any{
		"feed_url": upURL + "/rss.xml",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create feed failed: %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/changes?since_seq=0", loginRes.Token, nil)
	var c1 struct {
		Entries []db.Entry `json:"entries"`
		NextSeq int64      `json:"next_seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&c1)
	resp.Body.Close()
	if len(c1.Entries) != 1 || c1.Entries[0].SyncSeq <= 0 {
		t.Fatalf("expected FetchFeed entry visible in /api/sync/changes with sync_seq>0, got %+v", c1.Entries)
	}
	entryID := c1.Entries[0].ID

	// REST PATCH /api/entries/{id}, POST /api/entries/{id}/tags, DELETE /api/tags/{id}, POST /api/entries/mark-read
	resp = doBearerJSON(t, http.MethodPatch, fmt.Sprintf("%s/api/entries/%d", srv.URL, entryID), loginRes.Token, map[string]any{"is_read_later": true})
	resp.Body.Close()
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/tags", loginRes.Token, map[string]string{"name": "TagX"})
	var tagObj db.Tag
	_ = json.NewDecoder(resp.Body).Decode(&tagObj)
	resp.Body.Close()
	resp = doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/entries/%d/tags", srv.URL, entryID), loginRes.Token, map[string]int64{"tag_id": tagObj.ID})
	resp.Body.Close()
	resp = doBearerJSON(t, http.MethodDelete, fmt.Sprintf("%s/api/tags/%d", srv.URL, tagObj.ID), loginRes.Token, nil)
	resp.Body.Close()
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/entries/mark-read", loginRes.Token, map[string]any{"entry_ids": []int64{entryID}})
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d", srv.URL, c1.NextSeq), loginRes.Token, nil)
	var c2 struct {
		Entries []db.Entry `json:"entries"`
		NextSeq int64      `json:"next_seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&c2)
	resp.Body.Close()
	if len(c2.Entries) != 1 || !c2.Entries[0].IsRead || !c2.Entries[0].IsReadLater || len(c2.Entries[0].Tags) != 0 || c2.Entries[0].SyncSeq <= c1.NextSeq {
		t.Fatalf("expected REST mutations reflected with bumped sync_seq, got %+v", c2.Entries)
	}

	// End-to-end /api/media/proxy HMAC signing & Bearer check (against public IP validation note: httptest uses 127.0.0.1 which SSRF proxy blocks; verify requireMediaAuth + HMAC rejection before SSRF or test asset + proxy signature validation)
	proxyPath := "/api/media/proxy?url=https%3A%2F%2Fexample.com%2Fimg.png"
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/media/sign", loginRes.Token, map[string]any{
		"paths": []string{proxyPath},
	})
	var signProxy struct {
		Items []struct {
			SignedURL string `json:"signed_url"`
		} `json:"items"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&signProxy)
	resp.Body.Close()
	if len(signProxy.Items) != 1 {
		t.Fatalf("expected signed proxy url")
	}

	// Tampered proxy URL fails auth with 401 (before SSRF check)
	resp, _ = http.Get(srv.URL + strings.Replace(signProxy.Items[0].SignedURL, "img.png", "evil.png", 1))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on tampered signed proxy url, got %d", resp.StatusCode)
	}
	_ = store
}

func TestScheduledRefreshHooksAndSyncRefreshRunning(t *testing.T) {
	apiSrv, srv, _ := newTestSyncServer(t, nil)

	resp := doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/setup", "", map[string]string{
		"username": "admin", "password": "password123",
	})
	var setupRes struct {
		User struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&setupRes); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	userID := setupRes.User.ID

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username": "admin", "password": "password123", "client_type": "desktop",
	})
	var loginRes struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&loginRes); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()

	// Initially idle.
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/changes?since_seq=0", loginRes.Token, nil)
	var changes struct {
		RefreshRunning bool `json:"refresh_running"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&changes)
	resp.Body.Close()
	if changes.RefreshRunning {
		t.Fatalf("expected refresh_running=false initially")
	}

	// Scheduled refresh lifecycle reflects in both refresh-status and sync/changes.
	apiSrv.onScheduledRefreshStart(userID, 3)
	apiSrv.onScheduledRefreshItemDone(userID, 2, nil)
	apiSrv.onScheduledRefreshItemDone(userID, 0, fmt.Errorf("upstream timeout"))

	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/changes?since_seq=0", loginRes.Token, nil)
	_ = json.NewDecoder(resp.Body).Decode(&changes)
	resp.Body.Close()
	if !changes.RefreshRunning {
		t.Fatalf("expected refresh_running=true while scheduled refresh active")
	}

	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/feeds/refresh-status", loginRes.Token, nil)
	var st userRefreshStatus
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if !st.Running || st.Total != 3 || st.Completed != 2 || st.Succeeded != 1 || st.Failed != 1 || st.NewEntries != 2 {
		t.Fatalf("unexpected scheduled refresh status: %+v", st)
	}

	apiSrv.onScheduledRefreshFinish(userID)
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/changes?since_seq=0", loginRes.Token, nil)
	changes = struct {
		RefreshRunning bool `json:"refresh_running"`
	}{}
	_ = json.NewDecoder(resp.Body).Decode(&changes)
	resp.Body.Close()
	if changes.RefreshRunning {
		t.Fatalf("expected refresh_running=false after scheduled refresh finishes")
	}

	// Manual job must not be overridden or clobbered by scheduled hooks.
	now := time.Now().UTC()
	apiSrv.refreshMu.Lock()
	apiSrv.refreshJobs[userID] = &userRefreshStatus{
		Running:   true,
		Total:     5,
		Completed: 1,
		StartedAt: &now,
		scheduled: false,
	}
	apiSrv.refreshMu.Unlock()

	apiSrv.onScheduledRefreshStart(userID, 99)
	apiSrv.onScheduledRefreshItemDone(userID, 10, nil)
	apiSrv.onScheduledRefreshFinish(userID)

	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/feeds/refresh-status", loginRes.Token, nil)
	st = userRefreshStatus{}
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if !st.Running || st.Total != 5 || st.Completed != 1 || st.NewEntries != 0 {
		t.Fatalf("scheduled hooks must not mutate manual refresh job, got %+v", st)
	}
}
