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

func TestIngestRulesAPIWebhookRedactionAndIsolation(t *testing.T) {
	var webhookHits atomic.Int32
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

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
	if _, err := authSvc.SetupUser(ctx, "alice", "password123"); err != nil {
		t.Fatal(err)
	}
	if _, err := authSvc.CreateUser(ctx, "bob", "password123", "user"); err != nil {
		t.Fatal(err)
	}

	// Unauthenticated request returns 401.
	rUnauth, err := http.Get(appSrv.URL + "/api/rules")
	if err != nil {
		t.Fatal(err)
	}
	rUnauth.Body.Close()
	if rUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated GET /api/rules, got %d", rUnauth.StatusCode)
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

	// Create rule with secret webhook token in URL.
	secretHook := whSrv.URL + "/bot/TOP_SECRET_TOKEN_XYZ"
	createResp, err := aliceClient.Post(
		appSrv.URL+"/api/rules",
		"application/json",
		strings.NewReader(fmt.Sprintf(`{
			"name": "重要更新",
			"scope_type": "global",
			"match_field": "title",
			"match_type": "contains",
			"pattern": "重要",
			"action_read_later": true,
			"webhook_url": %q,
			"webhook_format": "json"
		}`, secretHook)),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating ingest rule, got %d", createResp.StatusCode)
	}
	var created db.IngestRuleView
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	rawJSON, _ := json.Marshal(created)
	if strings.Contains(string(rawJSON), "TOP_SECRET_TOKEN_XYZ") {
		t.Fatalf("plaintext webhook token leaked in API response: %s", string(rawJSON))
	}
	if !created.HasWebhook || created.WebhookHost != whSrv.URL {
		t.Fatalf("expected has_webhook=true and host=%s, got %+v", whSrv.URL, created)
	}

	// Test webhook delivery.
	testWhResp, err := aliceClient.Post(fmt.Sprintf("%s/api/rules/%d/test-webhook", appSrv.URL, created.ID), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	testWhResp.Body.Close()
	if testWhResp.StatusCode != http.StatusOK || webhookHits.Load() != 1 {
		t.Fatalf("expected test webhook 200 and 1 hit, got status=%d hits=%d", testWhResp.StatusCode, webhookHits.Load())
	}

	// Bob must not see or delete Alice's rule.
	bobListResp, err := bobClient.Get(appSrv.URL + "/api/rules")
	if err != nil {
		t.Fatal(err)
	}
	var bobList struct {
		Rules []db.IngestRuleView `json:"rules"`
	}
	_ = json.NewDecoder(bobListResp.Body).Decode(&bobList)
	bobListResp.Body.Close()
	if len(bobList.Rules) != 0 {
		t.Fatalf("expected bob sees 0 rules, got %+v", bobList.Rules)
	}
	delReq, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/rules/%d", appSrv.URL, created.ID), nil)
	bobDelResp, err := bobClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	bobDelResp.Body.Close()
	if bobDelResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 deleting another user's rule, got %d", bobDelResp.StatusCode)
	}

	// Preview endpoint works cleanly.
	prevResp, err := aliceClient.Post(appSrv.URL+"/api/rules/preview", "application/json", strings.NewReader(`{
		"scope_type": "global",
		"match_field": "title",
		"match_type": "contains",
		"pattern": "重要"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	prevResp.Body.Close()
	if prevResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from preview, got %d", prevResp.StatusCode)
	}

	// Delete rule by Alice succeeds.
	aliceDelReq, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/rules/%d", appSrv.URL, created.ID), nil)
	aliceDelResp, err := aliceClient.Do(aliceDelReq)
	if err != nil {
		t.Fatal(err)
	}
	aliceDelResp.Body.Close()
	if aliceDelResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 deleting own rule, got %d", aliceDelResp.StatusCode)
	}
}
