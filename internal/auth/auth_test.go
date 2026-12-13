package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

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
