package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
)

func TestDiagnosticsEndpointsAuthRedactionAndLevelSwitch(t *testing.T) {
	srv, store := newTestServerForLogging(t)
	h := srv.Handler()

	// Configure rolling file logger inside test temp dir.
	logDir := t.TempDir()
	_, closer, err := applog.InitWithFile("info", "text", &bytes.Buffer{}, logDir, 1, 2)
	if err != nil {
		t.Fatalf("InitWithFile failed: %v", err)
	}
	t.Cleanup(func() {
		if closer != nil {
			_ = closer.Close()
		}
		applog.Init("info", "text", os.Stderr)
	})

	admin, err := srv.auth.SetupUser(context.Background(), "admin", "adminpass123")
	if err != nil {
		t.Fatalf("SetupUser failed: %v", err)
	}
	_, adminTok, _, err := srv.auth.LoginWithClient(context.Background(), admin.Username, "adminpass123", "desktop", "Admin Mac")
	if err != nil {
		t.Fatalf("admin login failed: %v", err)
	}
	member, err := srv.auth.CreateUser(context.Background(), "member", "memberpass123", "user")
	if err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}
	_, memberTok, _, err := srv.auth.LoginWithClient(context.Background(), member.Username, "memberpass123", "desktop", "Member PC")
	if err != nil {
		t.Fatalf("member login failed: %v", err)
	}

	// Insert a failing feed with secret query params in URL and error text to verify redaction.
	_, err = store.DB.Exec(`
		INSERT INTO feeds(user_id, title, feed_url, error_count, last_error)
		VALUES (?, ?, ?, 3, ?)
	`, admin.ID, "Broken Feed", "https://rss.example.com/private?token=leaked-feed-token", "failed GET https://rss.example.com/private?token=leaked-feed-token Bearer secret-jwt")
	if err != nil {
		t.Fatalf("insert feed failed: %v", err)
	}

	// 1. Verify X-Request-Id header is returned on responses.
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	recHealth := httptest.NewRecorder()
	h.ServeHTTP(recHealth, reqHealth)
	if recHealth.Header().Get("X-Request-Id") == "" {
		t.Fatalf("expected X-Request-Id header on response")
	}

	// 2. Non-admin must be rejected on diagnostics endpoints.
	for _, path := range []string{"/api/admin/diagnostics/logs", "/api/admin/diagnostics/bundle"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+memberTok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for member on %s, got %d", path, rec.Code)
		}
	}

	// 3. Admin dynamic log level switch to debug returns revert_in_minutes=30.
	reqLvl := httptest.NewRequest(http.MethodPut, "/api/admin/diagnostics/log-level", strings.NewReader(`{"level":"debug"}`))
	reqLvl.Header.Set("Authorization", "Bearer "+adminTok)
	reqLvl.Header.Set("Content-Type", "application/json")
	recLvl := httptest.NewRecorder()
	h.ServeHTTP(recLvl, reqLvl)
	if recLvl.Code != http.StatusOK {
		t.Fatalf("set log-level failed: %d %s", recLvl.Code, recLvl.Body.String())
	}
	var lvlResp struct {
		Level           string `json:"level"`
		RevertInMinutes int    `json:"revert_in_minutes"`
	}
	if err := json.Unmarshal(recLvl.Body.Bytes(), &lvlResp); err != nil {
		t.Fatalf("decode log-level response failed: %v", err)
	}
	if lvlResp.Level != "debug" || lvlResp.RevertInMinutes != 30 {
		t.Fatalf("unexpected log-level response: %+v", lvlResp)
	}

	// Emit a debug line with sensitive token so it enters the rolling file.
	applog.L("test").Debug("diag-probe-line", "token", "never-leak-this")

	// 4. Admin logs JSON endpoint contains lines and metadata.
	reqLogs := httptest.NewRequest(http.MethodGet, "/api/admin/diagnostics/logs?lines=100", nil)
	reqLogs.Header.Set("Authorization", "Bearer "+adminTok)
	recLogs := httptest.NewRecorder()
	h.ServeHTTP(recLogs, reqLogs)
	if recLogs.Code != http.StatusOK {
		t.Fatalf("get logs failed: %d %s", recLogs.Code, recLogs.Body.String())
	}
	if !strings.Contains(recLogs.Body.String(), "diag-probe-line") || strings.Contains(recLogs.Body.String(), "never-leak-this") {
		t.Fatalf("unexpected logs payload: %s", recLogs.Body.String())
	}

	// 5. Admin diagnostic bundle zip is valid and fully redacted.
	reqBundle := httptest.NewRequest(http.MethodGet, "/api/admin/diagnostics/bundle", nil)
	reqBundle.Header.Set("Authorization", "Bearer "+adminTok)
	recBundle := httptest.NewRecorder()
	h.ServeHTTP(recBundle, reqBundle)
	if recBundle.Code != http.StatusOK {
		t.Fatalf("get bundle failed: %d %s", recBundle.Code, recBundle.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(recBundle.Body.Bytes()), int64(recBundle.Body.Len()))
	if err != nil {
		t.Fatalf("invalid zip bundle: %v", err)
	}
	seen := map[string]string{}
	for _, f := range zr.File {
		rc, oErr := f.Open()
		if oErr != nil {
			t.Fatalf("open zip entry %s failed: %v", f.Name, oErr)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		seen[f.Name] = string(b)
	}
	for _, required := range []string{"summary.json", "feed_errors.json", "server.log"} {
		if _, ok := seen[required]; !ok {
			t.Fatalf("missing %s in diagnostics zip", required)
		}
	}
	for name, content := range seen {
		for _, secret := range []string{"leaked-feed-token", "secret-jwt", "never-leak-this", adminTok} {
			if strings.Contains(content, secret) {
				t.Fatalf("secret %q leaked inside %s", secret, name)
			}
		}
	}

	// Wait briefly to ensure revert timer cleanup runs via srv.Wait() in t.Cleanup.
	_ = time.Millisecond
}
