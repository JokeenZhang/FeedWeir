package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

func TestAuthLifecycleAndMiddleware(t *testing.T) {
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

	svc := NewService(store, false)
	has, err := svc.HasUser(ctx)
	if err != nil || has {
		t.Fatalf("expected no user initially, has=%v err=%v", has, err)
	}

	u, err := svc.SetupUser(ctx, "admin", "secret123")
	if err != nil || u.Username != "admin" || u.Role != RoleAdmin {
		t.Fatalf("setup user failed: %+v err=%v", u, err)
	}

	// Second setup must fail
	if _, err := svc.SetupUser(ctx, "other", "secret123"); err != ErrUserAlreadyExists {
		t.Fatalf("expected ErrUserAlreadyExists, got %v", err)
	}

	// Admin creates regular user alice
	alice, err := svc.CreateUser(ctx, "alice", "alicepass", RoleUser)
	if err != nil || alice.Role != RoleUser {
		t.Fatalf("create user alice failed: %+v err=%v", alice, err)
	}
	_, aliceToken, err := svc.Login(ctx, "alice", "alicepass")
	if err != nil {
		t.Fatalf("alice login failed: %v", err)
	}

	// Disabling alice immediately invalidates alice's session and blocks login
	dis := true
	if _, err := svc.UpdateUser(ctx, alice.ID, u.ID, UpdateUserInput{Disabled: &dis}); err != nil {
		t.Fatalf("disable alice failed: %v", err)
	}
	if _, err := svc.Authenticate(ctx, aliceToken); err != ErrInvalidSession {
		t.Fatalf("expected disabled user's session invalidated, got %v", err)
	}
	if _, _, err := svc.Login(ctx, "alice", "alicepass"); err != ErrUserDisabled {
		t.Fatalf("expected ErrUserDisabled on login, got %v", err)
	}

	// Self-disable protection
	if _, err := svc.UpdateUser(ctx, u.ID, u.ID, UpdateUserInput{Disabled: &dis}); err != ErrProtectedAdmin {
		t.Fatalf("expected ErrProtectedAdmin on self-disable, got %v", err)
	}

	// Wrong password fails
	if _, _, err := svc.Login(ctx, "admin", "wrong"); err != ErrInvalidInput {
		t.Fatalf("expected ErrInvalidInput on wrong password, got %v", err)
	}

	// Right password issues valid session
	_, token, err := svc.Login(ctx, "admin", "secret123")
	if err != nil || token == "" {
		t.Fatalf("login failed: %v", err)
	}

	protected := svc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok || user.Username != "admin" {
			t.Fatalf("missing user in context")
		}
		w.WriteHeader(http.StatusOK)
	}))

	// Request without cookie -> 401
	recUnauth := httptest.NewRecorder()
	reqUnauth := httptest.NewRequest(http.MethodGet, "/api/feeds", nil)
	protected.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without cookie, got %d", recUnauth.Code)
	}

	// Request with cookie -> 200
	recAuth := httptest.NewRecorder()
	reqAuth := httptest.NewRequest(http.MethodGet, "/api/feeds", nil)
	reqAuth.AddCookie(&http.Cookie{Name: SessionCookieName, Value: token})
	protected.ServeHTTP(recAuth, reqAuth)
	if recAuth.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid cookie, got %d", recAuth.Code)
	}

	// Password change revokes old session
	if err := svc.ChangePassword(ctx, u.ID, "secret123", "newsecret456"); err != nil {
		t.Fatalf("change password: %v", err)
	}
	if _, err := svc.Authenticate(ctx, token); err != ErrInvalidSession {
		t.Fatalf("expected old session invalidated after password change, got %v", err)
	}
}

func TestAdminUserControlsAndConcurrency(t *testing.T) {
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

	svc := NewService(store, false)
	admin1, err := svc.SetupUser(ctx, "admin1", "secret123")
	if err != nil {
		t.Fatal(err)
	}
	alice, err := svc.CreateUser(ctx, "alice", "alicepass1", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	admin2, err := svc.CreateUser(ctx, "admin2", "admin2pass", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}

	// Admin resetting alice password invalidates alice's existing sessions immediately
	_, aliceTok, err := svc.Login(ctx, "alice", "alicepass1")
	if err != nil {
		t.Fatal(err)
	}
	newPwd := "alicepass2"
	if _, err := svc.UpdateUser(ctx, alice.ID, admin1.ID, UpdateUserInput{NewPassword: &newPwd}); err != nil {
		t.Fatalf("admin reset password: %v", err)
	}
	if _, err := svc.Authenticate(ctx, aliceTok); err == nil {
		t.Fatalf("expected alice session revoked after admin password reset")
	}

	// Disable then re-enable alice restores login
	tr := true
	fl := false
	if _, err := svc.UpdateUser(ctx, alice.ID, admin1.ID, UpdateUserInput{Disabled: &tr}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Login(ctx, "alice", newPwd); !errors.Is(err, ErrUserDisabled) {
		t.Fatalf("expected ErrUserDisabled, got %v", err)
	}
	if _, err := svc.UpdateUser(ctx, alice.ID, admin1.ID, UpdateUserInput{Disabled: &fl}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Login(ctx, "alice", newPwd); err != nil {
		t.Fatalf("expected re-enabled alice login ok, got %v", err)
	}

	// Deleting an admin fails with ErrProtectedAdmin
	if err := svc.DeleteUser(ctx, admin2.ID, admin1.ID); !errors.Is(err, ErrProtectedAdmin) {
		t.Fatalf("expected ErrProtectedAdmin deleting admin2, got %v", err)
	}

	// Demoting admin2 succeeds, then demoting the last remaining admin fails
	roleUser := RoleUser
	roleAdmin := RoleAdmin
	if _, err := svc.UpdateUser(ctx, admin2.ID, admin1.ID, UpdateUserInput{Role: &roleUser}); err != nil {
		t.Fatalf("expected demote admin2 ok, got %v", err)
	}
	if _, err := svc.UpdateUser(ctx, admin1.ID, admin2.ID, UpdateUserInput{Role: &roleUser}); !errors.Is(err, ErrProtectedAdmin) {
		t.Fatalf("expected ErrProtectedAdmin demoting last admin, got %v", err)
	}

	// Re-promote admin2 and attempt concurrent mutual demotion -> at least 1 active admin MUST remain
	if _, err := svc.UpdateUser(ctx, admin2.ID, admin1.ID, UpdateUserInput{Role: &roleAdmin}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = svc.UpdateUser(ctx, admin2.ID, admin1.ID, UpdateUserInput{Role: &roleUser})
	}()
	go func() {
		defer wg.Done()
		_, _ = svc.UpdateUser(ctx, admin1.ID, admin2.ID, UpdateUserInput{Role: &roleUser})
	}()
	wg.Wait()

	var activeAdmins int
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&activeAdmins); err != nil {
		t.Fatal(err)
	}
	if activeAdmins < 1 {
		t.Fatalf("concurrent mutual demotion left %d active admins!", activeAdmins)
	}
}

func TestTokenHelpersSessionsAndScopedMiddleware(t *testing.T) {
	// IsValidClientType
	for _, valid := range []string{"web", "desktop", "harmonyos", "android", "cli", "mcp", "clipper"} {
		if !IsValidClientType(valid) {
			t.Fatalf("expected %q to be valid client type", valid)
		}
	}
	for _, invalid := range []string{"", "mobile", "admin", "WEB"} {
		if IsValidClientType(invalid) {
			t.Fatalf("expected %q to be invalid client type", invalid)
		}
	}

	// ExtractBearerToken
	extractCases := []struct {
		header string
		want   string
		ok     bool
	}{
		{"", "", false},
		{"Basic abc", "", false},
		{"Bearer", "", false},
		{"Bearer   ", "", false},
		{"Bearer a b", "", false},
		{"Bearer tok\nnewline", "", false},
		{"bearer my-token-123", "my-token-123", true},
		{"BEARER   padded-tok  ", "padded-tok", true},
	}
	for _, tc := range extractCases {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if tc.header != "" {
			req.Header.Set("Authorization", tc.header)
		}
		got, ok := ExtractBearerToken(req)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("ExtractBearerToken(%q) = (%q, %v), want (%q, %v)", tc.header, got, ok, tc.want, tc.ok)
		}
	}

	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	svc := NewService(store, true)
	admin, err := svc.SetupUser(ctx, "admin", "secret123")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := svc.CreateUser(ctx, "bob", "bobpass123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateUser(ctx, "bob", "bobpass123", RoleUser); !errors.Is(err, ErrUsernameExists) {
		t.Fatalf("expected ErrUsernameExists, got %v", err)
	}
	if _, err := svc.CreateUser(ctx, "x", "short", RoleUser); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for short username/password, got %v", err)
	}
	if _, err := svc.CreateUser(ctx, "charlie", "charliepass", "superadmin"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid role, got %v", err)
	}

	// ListUsers reflects both accounts.
	users, err := svc.ListUsers(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("ListUsers got %d users, err=%v", len(users), err)
	}

	// IsUserActive for existing vs missing.
	if active, err := svc.IsUserActive(ctx, 99999); err != nil || active {
		t.Fatalf("expected missing user inactive, active=%v err=%v", active, err)
	}

	// LoginWithClient rejects invalid client type and truncates long clientName.
	if _, _, _, err := svc.LoginWithClient(ctx, "admin", "secret123", "unknown", "dev"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid client_type, got %v", err)
	}
	longName := strings.Repeat("桌", 80)
	_, deskTok, deskExp, err := svc.LoginWithClient(ctx, "admin", "secret123", ClientTypeDesktop, longName)
	if err != nil || deskTok == "" || deskExp.Before(time.Now()) {
		t.Fatalf("desktop LoginWithClient failed: tok=%q exp=%v err=%v", deskTok, deskExp, err)
	}
	ct, cn := svc.GetSessionClientMeta(ctx, admin.ID, hashToken(deskTok))
	if ct != ClientTypeDesktop || len([]rune(cn)) != 64 {
		t.Fatalf("GetSessionClientMeta got (%q, len=%d), want (desktop, 64)", ct, len([]rune(cn)))
	}
	if ct2, cn2 := svc.GetSessionClientMeta(ctx, admin.ID, ""); ct2 != "" || cn2 != "" {
		t.Fatalf("expected empty meta for empty hash, got (%q, %q)", ct2, cn2)
	}

	// CreateTokenForUser rejects web/invalid/disabled and mints scoped tokens.
	if _, _, err := svc.CreateTokenForUser(ctx, admin.ID, ClientTypeWeb, "browser"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected web CreateTokenForUser rejected, got %v", err)
	}
	if _, _, err := svc.CreateTokenForUser(ctx, admin.ID, "bogus", "x"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected bogus CreateTokenForUser rejected, got %v", err)
	}
	mcpInfo, mcpTok, err := svc.CreateTokenForUser(ctx, admin.ID, ClientTypeMCP, "claude")
	if err != nil || mcpInfo == nil || mcpTok == "" {
		t.Fatalf("create mcp token failed: %v", err)
	}
	clipInfo, clipTok, err := svc.CreateTokenForUser(ctx, admin.ID, ClientTypeClipper, "bookmarklet")
	if err != nil || clipInfo == nil || clipTok == "" {
		t.Fatalf("create clipper token failed: %v", err)
	}
	_, bobTok, err := svc.Login(ctx, "bob", "bobpass123")
	if err != nil {
		t.Fatal(err)
	}

	// Expired session is rejected and cleaned up.
	_, expTok, err := svc.CreateTokenForUser(ctx, bob.ID, ClientTypeCLI, "old-cli")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.ExecContext(ctx, `UPDATE sessions SET expires_at = '2020-01-01 00:00:00' WHERE token_hash = ?`, hashToken(expTok)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, expTok); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected expired session rejected, got %v", err)
	}
	var remaining int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE token_hash = ?`, hashToken(expTok)).Scan(&remaining)
	if remaining != 0 {
		t.Fatalf("expected expired session deleted, remaining=%d", remaining)
	}

	// ListUserSessions excludes other users and expired sessions, marks IsCurrent accurately.
	sessions, err := svc.ListUserSessions(ctx, admin.ID, hashToken(deskTok))
	if err != nil || len(sessions) != 3 {
		t.Fatalf("ListUserSessions admin got %d sessions, err=%v", len(sessions), err)
	}
	foundCurrent := false
	for _, s := range sessions {
		if s.IsCurrent && s.ClientType == ClientTypeDesktop {
			foundCurrent = true
		}
	}
	if !foundCurrent {
		t.Fatalf("expected current desktop session marked IsCurrent=true")
	}

	// Cross-user revoke fails with sql.ErrNoRows.
	if err := svc.RevokeUserSession(ctx, bob.ID, mcpInfo.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for cross-user revoke, got %v", err)
	}

	// SetSessionCookie / ClearSessionCookie flags.
	recSet := httptest.NewRecorder()
	svc.SetSessionCookie(recSet, "raw-cookie-val")
	setCookies := recSet.Result().Cookies()
	if len(setCookies) != 1 || !setCookies[0].HttpOnly || !setCookies[0].Secure || setCookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected SetSessionCookie flags: %+v", setCookies)
	}
	recClr := httptest.NewRecorder()
	svc.ClearSessionCookie(recClr)
	clrCookies := recClr.Result().Cookies()
	if len(clrCookies) != 1 || clrCookies[0].MaxAge != -1 {
		t.Fatalf("unexpected ClearSessionCookie: %+v", clrCookies)
	}

	// Middleware scope enforcement & no Authorization->Cookie fallback.
	var capturedMethod, capturedHash, capturedClientType string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedMethod = AuthMethodFromContext(r.Context())
		capturedHash = SessionTokenHashFromContext(r.Context())
		capturedClientType = ClientTypeFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	authMW := svc.RequireAuth(inner)
	adminMW := svc.RequireAuth(svc.RequireAdmin(inner))

	// Invalid Authorization header must NOT fall back to a valid cookie.
	reqNoFallback := httptest.NewRequest(http.MethodGet, "/api/feeds", nil)
	reqNoFallback.Header.Set("Authorization", "Bearer invalid-token")
	reqNoFallback.AddCookie(&http.Cookie{Name: SessionCookieName, Value: bobTok})
	recNoFallback := httptest.NewRecorder()
	authMW.ServeHTTP(recNoFallback, reqNoFallback)
	if recNoFallback.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when Authorization invalid even with valid cookie, got %d", recNoFallback.Code)
	}

	// MCP token allowed on /api/mcp, blocked on /api/feeds, rejected by AuthenticateRequest.
	reqMCPBad := httptest.NewRequest(http.MethodGet, "/api/feeds", nil)
	reqMCPBad.Header.Set("Authorization", "Bearer "+mcpTok)
	recMCPBad := httptest.NewRecorder()
	authMW.ServeHTTP(recMCPBad, reqMCPBad)
	if recMCPBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for mcp token on /api/feeds, got %d", recMCPBad.Code)
	}
	if _, _, _, ok := svc.AuthenticateRequest(reqMCPBad); ok {
		t.Fatalf("expected AuthenticateRequest to reject mcp token")
	}
	reqMCPOK := httptest.NewRequest(http.MethodPost, "/api/mcp", nil)
	reqMCPOK.Header.Set("Authorization", "Bearer "+mcpTok)
	recMCPOK := httptest.NewRecorder()
	authMW.ServeHTTP(recMCPOK, reqMCPOK)
	if recMCPOK.Code != http.StatusOK || capturedMethod != AuthMethodBearer || capturedHash != hashToken(mcpTok) || capturedClientType != ClientTypeMCP {
		t.Fatalf("unexpected mcp allowed result: code=%d method=%q ct=%q", recMCPOK.Code, capturedMethod, capturedClientType)
	}

	// Clipper token allowed only on POST /api/clip.
	reqClipBad := httptest.NewRequest(http.MethodGet, "/api/clip", nil)
	reqClipBad.Header.Set("Authorization", "Bearer "+clipTok)
	recClipBad := httptest.NewRecorder()
	authMW.ServeHTTP(recClipBad, reqClipBad)
	if recClipBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for clipper token on GET /api/clip, got %d", recClipBad.Code)
	}
	reqClipOK := httptest.NewRequest(http.MethodPost, "/api/clip", nil)
	reqClipOK.Header.Set("Authorization", "Bearer "+clipTok)
	recClipOK := httptest.NewRecorder()
	authMW.ServeHTTP(recClipOK, reqClipOK)
	if recClipOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for clipper token on POST /api/clip, got %d", recClipOK.Code)
	}

	// RequireAdmin direct without user -> 401; regular user -> 403; admin -> 200.
	recAdminNoUser := httptest.NewRecorder()
	svc.RequireAdmin(inner).ServeHTTP(recAdminNoUser, httptest.NewRequest(http.MethodGet, "/api/admin/users", nil))
	if recAdminNoUser.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 from RequireAdmin without user, got %d", recAdminNoUser.Code)
	}
	reqBobAdmin := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
	reqBobAdmin.AddCookie(&http.Cookie{Name: SessionCookieName, Value: bobTok})
	recBobAdmin := httptest.NewRecorder()
	adminMW.ServeHTTP(recBobAdmin, reqBobAdmin)
	if recBobAdmin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin user, got %d", recBobAdmin.Code)
	}
	reqAdminOK := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
	reqAdminOK.Header.Set("Authorization", "Bearer "+deskTok)
	recAdminOK := httptest.NewRecorder()
	adminMW.ServeHTTP(recAdminOK, reqAdminOK)
	if recAdminOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin bearer token, got %d", recAdminOK.Code)
	}

	// Logout empty is no-op; revoking clip token works.
	if err := svc.Logout(ctx, ""); err != nil {
		t.Fatalf("empty logout failed: %v", err)
	}
	if err := svc.Logout(ctx, clipTok); err != nil {
		t.Fatalf("clip logout failed: %v", err)
	}
	if _, err := svc.Authenticate(ctx, clipTok); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected logged out clip token invalid, got %v", err)
	}
	if err := svc.RevokeUserSession(ctx, admin.ID, mcpInfo.ID); err != nil {
		t.Fatalf("admin revoke mcp token failed: %v", err)
	}

	// ChangePassword validation failures.
	if err := svc.ChangePassword(ctx, admin.ID, "secret123", "123"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected short new password rejected, got %v", err)
	}
	if err := svc.ChangePassword(ctx, admin.ID, "wrongpass", "newvalidpass"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected wrong current password rejected, got %v", err)
	}

	// DeleteUser: self protected, deleting bob succeeds.
	if err := svc.DeleteUser(ctx, admin.ID, admin.ID); !errors.Is(err, ErrProtectedAdmin) {
		t.Fatalf("expected self-delete rejected, got %v", err)
	}
	if err := svc.DeleteUser(ctx, bob.ID, admin.ID); err != nil {
		t.Fatalf("delete bob failed: %v", err)
	}
	if _, _, err := svc.CreateTokenForUser(ctx, bob.ID, ClientTypeCLI, "after-del"); !errors.Is(err, ErrUserDisabled) {
		t.Fatalf("expected deleted user token creation rejected with ErrUserDisabled, got %v", err)
	}
}
