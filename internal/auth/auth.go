package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"golang.org/x/crypto/bcrypt"
)

const (
	SessionCookieName     = "feedweir_session"
	sessionDuration       = 30 * 24 * time.Hour
	clientSessionDuration = 90 * 24 * time.Hour
	sessionTouchInterval  = 5 * time.Minute
	RoleAdmin             = "admin"
	RoleUser              = "user"
	AuthMethodCookie      = "cookie"
	AuthMethodBearer      = "bearer"
	ClientTypeWeb         = "web"
	ClientTypeDesktop     = "desktop"
	ClientTypeHarmonyOS   = "harmonyos"
	ClientTypeAndroid     = "android"
	ClientTypeCLI         = "cli"
	ClientTypeMCP         = "mcp"
	ClientTypeClipper     = "clipper"
)

var (
	ErrUserAlreadyExists = errors.New("user already exists")
	ErrUsernameExists    = errors.New("username already exists")
	ErrInvalidInput      = errors.New("invalid username or password")
	ErrInvalidSession    = errors.New("unauthorized")
	ErrUserDisabled      = errors.New("account disabled")
	ErrForbidden         = errors.New("forbidden")
	ErrProtectedAdmin    = errors.New("cannot disable, demote, or delete self or last admin")
)

type contextKey string

const (
	userContextKey       contextKey = "auth_user"
	authMethodContextKey contextKey = "auth_method"
	tokenHashContextKey  contextKey = "auth_token_hash"
	clientTypeContextKey contextKey = "auth_client_type"
)

// SessionInfo describes an active session or device token without exposing secrets.
type SessionInfo struct {
	ID         int64      `json:"id"`
	ClientType string     `json:"client_type"`
	ClientName string     `json:"client_name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  time.Time  `json:"expires_at"`
	IsCurrent  bool       `json:"is_current"`
}

// IsValidClientType reports whether t is a supported client_type value.
func IsValidClientType(t string) bool {
	switch t {
	case "web", "desktop", "harmonyos", "android", "cli", "mcp", "clipper":
		return true
	default:
		return false
	}
}

// ExtractBearerToken parses a case-insensitive Bearer token from the Authorization header.
func ExtractBearerToken(r *http.Request) (string, bool) {
	hdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if hdr == "" {
		return "", false
	}
	scheme, rest, found := strings.Cut(hdr, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	tok := strings.TrimSpace(rest)
	if tok == "" || strings.ContainsAny(tok, " \t\r\n") {
		return "", false
	}
	return tok, true
}

// User represents an authenticated user account.
type User struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	Disabled  bool      `json:"disabled"`
	CreatedAt time.Time `json:"created_at"`
}

// UserSummary includes per-user data counts for admin management.
type UserSummary struct {
	User
	FeedCount  int `json:"feed_count"`
	EntryCount int `json:"entry_count"`
}

// UpdateUserInput specifies optional admin edits to a target user.
type UpdateUserInput struct {
	Disabled    *bool   `json:"disabled"`
	Role        *string `json:"role"`
	NewPassword *string `json:"new_password"`
}

// Service manages multi-user authentication, roles, and session cookies.
type Service struct {
	store        *db.Store
	secureCookie bool
}

// NewService constructs an auth service backed by the given Store.
func NewService(store *db.Store, secureCookie bool) *Service {
	return &Service{store: store, secureCookie: secureCookie}
}

// HasUser reports whether an initial admin account has been configured.
func (s *Service) HasUser(ctx context.Context) (bool, error) {
	var count int
	if err := s.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// SetupUser creates the initial admin account when no user exists yet.
func (s *Service) SetupUser(ctx context.Context, username, password string) (*User, error) {
	username = strings.TrimSpace(username)
	if len(username) < 2 || len(username) > 64 || len(password) < 6 || len([]byte(password)) > 72 {
		return nil, ErrInvalidInput
	}

	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, ErrUserAlreadyExists
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		if errors.Is(err, bcrypt.ErrPasswordTooLong) {
			return nil, ErrInvalidInput
		}
		return nil, err
	}

	res, err := tx.ExecContext(ctx,
		`INSERT INTO users(username, password_hash, role, disabled) VALUES (?, ?, ?, 0)`,
		username, string(hash), RoleAdmin,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &User{ID: id, Username: username, Role: RoleAdmin, CreatedAt: time.Now().UTC()}, nil
}

// Login verifies credentials and issues a new web session token for enabled users.
func (s *Service) Login(ctx context.Context, username, password string) (*User, string, error) {
	u, rawToken, _, err := s.LoginWithClient(ctx, username, password, ClientTypeWeb, "")
	return u, rawToken, err
}

// LoginWithClient verifies credentials and issues a session or long-lived client Bearer token.
func (s *Service) LoginWithClient(ctx context.Context, username, password, clientType, clientName string) (*User, string, time.Time, error) {
	username = strings.TrimSpace(username)
	clientType = strings.ToLower(strings.TrimSpace(clientType))
	if clientType == "" {
		clientType = ClientTypeWeb
	}
	if !IsValidClientType(clientType) {
		return nil, "", time.Time{}, ErrInvalidInput
	}
	clientName = trimRunes(strings.TrimSpace(clientName), 64)

	var u User
	var hash string
	var disabled int
	err := s.store.DB.QueryRowContext(ctx,
		`SELECT id, username, password_hash, role, disabled, created_at FROM users WHERE username = ?`,
		username,
	).Scan(&u.ID, &u.Username, &hash, &u.Role, &disabled, &u.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", time.Time{}, ErrInvalidInput
		}
		return nil, "", time.Time{}, err
	}
	u.Disabled = disabled != 0
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return nil, "", time.Time{}, ErrInvalidInput
	}
	if u.Disabled {
		return nil, "", time.Time{}, ErrUserDisabled
	}

	rawToken, tokenHash, err := generateToken()
	if err != nil {
		return nil, "", time.Time{}, err
	}
	ttl := sessionDuration
	if clientType != ClientTypeWeb {
		ttl = clientSessionDuration
	}
	expiresAtTime := time.Now().UTC().Add(ttl)
	expiresAt := expiresAtTime.Format("2006-01-02 15:04:05")
	if _, err := s.store.DB.ExecContext(ctx,
		`INSERT INTO sessions(user_id, token_hash, client_type, client_name, last_used_at, expires_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP, ?)`,
		u.ID, tokenHash, clientType, clientName, expiresAt,
	); err != nil {
		return nil, "", time.Time{}, err
	}

	_, _ = s.store.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= CURRENT_TIMESTAMP`)
	return &u, rawToken, expiresAtTime, nil
}

// CreateTokenForUser mints a new long-lived device token for an active user.
func (s *Service) CreateTokenForUser(ctx context.Context, userID int64, clientType, clientName string) (*SessionInfo, string, error) {
	clientType = strings.ToLower(strings.TrimSpace(clientType))
	if clientType == "" {
		clientType = "cli"
	}
	if !IsValidClientType(clientType) || clientType == ClientTypeWeb {
		return nil, "", ErrInvalidInput
	}
	clientName = trimRunes(strings.TrimSpace(clientName), 64)

	active, err := s.IsUserActive(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	if !active {
		return nil, "", ErrUserDisabled
	}

	rawToken, tokenHash, err := generateToken()
	if err != nil {
		return nil, "", err
	}
	now := time.Now().UTC()
	expiresAtTime := now.Add(clientSessionDuration)
	expiresAt := expiresAtTime.Format("2006-01-02 15:04:05")
	res, err := s.store.DB.ExecContext(ctx,
		`INSERT INTO sessions(user_id, token_hash, client_type, client_name, last_used_at, expires_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP, ?)`,
		userID, tokenHash, clientType, clientName, expiresAt,
	)
	if err != nil {
		return nil, "", err
	}
	id, _ := res.LastInsertId()
	info := &SessionInfo{
		ID:         id,
		ClientType: clientType,
		ClientName: clientName,
		CreatedAt:  now,
		LastUsedAt: &now,
		ExpiresAt:  expiresAtTime,
		IsCurrent:  false,
	}
	return info, rawToken, nil
}

// GetSessionClientMeta returns the recorded client_type and client_name for a user's session hash.
func (s *Service) GetSessionClientMeta(ctx context.Context, userID int64, tokenHash string) (string, string) {
	if tokenHash == "" {
		return "", ""
	}
	var clientType, clientName string
	_ = s.store.DB.QueryRowContext(ctx,
		`SELECT client_type, client_name FROM sessions WHERE token_hash = ? AND user_id = ?`,
		tokenHash, userID,
	).Scan(&clientType, &clientName)
	return clientType, clientName
}

// ListUserSessions lists active sessions/tokens belonging exclusively to userID without exposing token hashes.
func (s *Service) ListUserSessions(ctx context.Context, userID int64, currentTokenHash string) ([]SessionInfo, error) {
	rows, err := s.store.DB.QueryContext(ctx, `
		SELECT id, token_hash, client_type, client_name, created_at, last_used_at, expires_at
		FROM sessions
		WHERE user_id = ? AND expires_at > CURRENT_TIMESTAMP
		ORDER BY id DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []SessionInfo{}
	for rows.Next() {
		var item SessionInfo
		var tokHash string
		var lastUsed sql.NullTime
		if err := rows.Scan(&item.ID, &tokHash, &item.ClientType, &item.ClientName, &item.CreatedAt, &lastUsed, &item.ExpiresAt); err != nil {
			return nil, err
		}
		if lastUsed.Valid {
			t := lastUsed.Time.UTC()
			item.LastUsedAt = &t
		}
		item.IsCurrent = currentTokenHash != "" && tokHash == currentTokenHash
		list = append(list, item)
	}
	return list, rows.Err()
}

// RevokeUserSession deletes a session owned by userID, returning sql.ErrNoRows if not found or owned by another user.
func (s *Service) RevokeUserSession(ctx context.Context, userID, sessionID int64) error {
	res, err := s.store.DB.ExecContext(ctx, `DELETE FROM sessions WHERE id = ? AND user_id = ?`, sessionID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// IsUserActive reports whether userID exists and is not disabled.
func (s *Service) IsUserActive(ctx context.Context, userID int64) (bool, error) {
	var disabled int
	err := s.store.DB.QueryRowContext(ctx, `SELECT disabled FROM users WHERE id = ?`, userID).Scan(&disabled)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return disabled == 0, nil
}

// Authenticate validates a raw session or bearer token and checks that the user is not disabled.
func (s *Service) Authenticate(ctx context.Context, rawToken string) (*User, error) {
	u, _, err := s.authenticateWithClientType(ctx, rawToken)
	return u, err
}

func (s *Service) authenticateWithClientType(ctx context.Context, rawToken string) (*User, string, error) {
	if strings.TrimSpace(rawToken) == "" {
		return nil, "", ErrInvalidSession
	}
	tokenHash := hashToken(rawToken)
	var u User
	var sessionID int64
	var clientType string
	var disabled int
	var expiresRaw string
	var lastUsed sql.NullTime
	err := s.store.DB.QueryRowContext(ctx, `
		SELECT s.id, s.client_type, u.id, u.username, u.role, u.disabled, u.created_at, s.expires_at, s.last_used_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?
	`, tokenHash).Scan(&sessionID, &clientType, &u.ID, &u.Username, &u.Role, &disabled, &u.CreatedAt, &expiresRaw, &lastUsed)
	if err != nil {
		return nil, "", ErrInvalidSession
	}
	u.Disabled = disabled != 0
	if u.Disabled {
		_, _ = s.store.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, u.ID)
		return nil, "", ErrInvalidSession
	}
	expiresAt, err := parseTimestamp(expiresRaw)
	if err != nil || time.Now().UTC().After(expiresAt) {
		_, _ = s.store.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
		return nil, "", ErrInvalidSession
	}
	if !lastUsed.Valid || time.Since(lastUsed.Time.UTC()) >= sessionTouchInterval {
		_, _ = s.store.DB.ExecContext(ctx, `UPDATE sessions SET last_used_at = CURRENT_TIMESTAMP WHERE id = ?`, sessionID)
	}
	return &u, clientType, nil
}

// Logout revokes the given session token.
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	if strings.TrimSpace(rawToken) == "" {
		return nil
	}
	_, err := s.store.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(rawToken))
	return err
}

// ChangePassword validates the user's current password, updates the hash, and revokes existing sessions.
func (s *Service) ChangePassword(ctx context.Context, userID int64, currentPassword, newPassword string) error {
	if len(newPassword) < 6 || len([]byte(newPassword)) > 72 {
		return ErrInvalidInput
	}
	var hash string
	if err := s.store.DB.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, userID).Scan(&hash); err != nil {
		return err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(currentPassword)); err != nil {
		return ErrInvalidInput
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, string(newHash), userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// ListUsers returns all accounts with feed and entry counts for admin review.
func (s *Service) ListUsers(ctx context.Context) ([]UserSummary, error) {
	rows, err := s.store.DB.QueryContext(ctx, `
		SELECT u.id, u.username, u.role, u.disabled, u.created_at,
		       (SELECT COUNT(*) FROM feeds f WHERE f.user_id = u.id AND f.unsubscribed_at IS NULL AND `+db.ExcludeVirtualFeedAliasSQL+`) AS feed_count,
		       (SELECT COUNT(*) FROM entries e WHERE e.user_id = u.id) AS entry_count
		FROM users u
		ORDER BY u.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []UserSummary{}
	for rows.Next() {
		var item UserSummary
		var disabled int
		if err := rows.Scan(
			&item.ID, &item.Username, &item.Role, &disabled, &item.CreatedAt,
			&item.FeedCount, &item.EntryCount,
		); err != nil {
			return nil, err
		}
		item.Disabled = disabled != 0
		list = append(list, item)
	}
	return list, rows.Err()
}

// CreateUser allows an admin to provision a new user account.
func (s *Service) CreateUser(ctx context.Context, username, password, role string) (*User, error) {
	username = strings.TrimSpace(username)
	if len(username) < 2 || len(username) > 64 || len(password) < 6 || len([]byte(password)) > 72 {
		return nil, ErrInvalidInput
	}
	if role == "" {
		role = RoleUser
	}
	if role != RoleAdmin && role != RoleUser {
		return nil, ErrInvalidInput
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		if errors.Is(err, bcrypt.ErrPasswordTooLong) {
			return nil, ErrInvalidInput
		}
		return nil, err
	}

	res, err := s.store.DB.ExecContext(ctx,
		`INSERT INTO users(username, password_hash, role, disabled) VALUES (?, ?, ?, 0)`,
		username, string(hash), role,
	)
	if err != nil {
		if strings.Contains(strings.ToUpper(err.Error()), "UNIQUE") {
			return nil, ErrUsernameExists
		}
		return nil, err
	}
	id, _ := res.LastInsertId()

	var u User
	var disabled int
	if err := s.store.DB.QueryRowContext(ctx,
		`SELECT id, username, role, disabled, created_at FROM users WHERE id = ?`, id,
	).Scan(&u.ID, &u.Username, &u.Role, &disabled, &u.CreatedAt); err != nil {
		return nil, err
	}
	u.Disabled = disabled != 0
	return &u, nil
}

// UpdateUser updates disabled state, role, or password for a target user while protecting self/last admin.
func (s *Service) UpdateUser(ctx context.Context, targetID, actorID int64, input UpdateUserInput) (*User, error) {
	if targetID == actorID && ((input.Disabled != nil && *input.Disabled) || (input.Role != nil && *input.Role != RoleAdmin)) {
		return nil, ErrProtectedAdmin
	}

	if input.Role != nil && *input.Role != RoleAdmin && *input.Role != RoleUser {
		return nil, ErrInvalidInput
	}

	var newPasswordHash string
	if input.NewPassword != nil {
		pwd := *input.NewPassword
		if len(pwd) < 6 || len([]byte(pwd)) > 72 {
			return nil, ErrInvalidInput
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(pwd), bcrypt.DefaultCost)
		if err != nil {
			return nil, ErrInvalidInput
		}
		newPasswordHash = string(hash)
	}

	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var curRole string
	var curDisabled int
	if err := tx.QueryRowContext(ctx, `SELECT role, disabled FROM users WHERE id = ?`, targetID).Scan(&curRole, &curDisabled); err != nil {
		return nil, err
	}

	if curRole == RoleAdmin && curDisabled == 0 {
		demotingOrDisabling := (input.Disabled != nil && *input.Disabled) || (input.Role != nil && *input.Role != RoleAdmin)
		if demotingOrDisabling {
			var activeAdmins int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&activeAdmins); err != nil {
				return nil, err
			}
			if activeAdmins <= 1 {
				return nil, ErrProtectedAdmin
			}
		}
	}

	revokeSessions := false
	if input.Disabled != nil {
		d := 0
		if *input.Disabled {
			d = 1
			revokeSessions = true
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET disabled = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, d, targetID); err != nil {
			return nil, err
		}
	}

	if input.Role != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, *input.Role, targetID); err != nil {
			return nil, err
		}
	}

	if newPasswordHash != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, newPasswordHash, targetID); err != nil {
			return nil, err
		}
		revokeSessions = true
	}

	if revokeSessions {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, targetID); err != nil {
			return nil, err
		}
	}

	var u User
	var disabled int
	if err := tx.QueryRowContext(ctx,
		`SELECT id, username, role, disabled, created_at FROM users WHERE id = ?`, targetID,
	).Scan(&u.ID, &u.Username, &u.Role, &disabled, &u.CreatedAt); err != nil {
		return nil, err
	}
	u.Disabled = disabled != 0

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &u, nil
}

// DeleteUser removes a non-admin user and cleans up all owned data and FTS indexes.
func (s *Service) DeleteUser(ctx context.Context, targetID, actorID int64) error {
	if targetID == actorID {
		return ErrProtectedAdmin
	}
	err := s.store.DeleteUserAndCleanupFTS(ctx, targetID)
	if errors.Is(err, db.ErrProtectedAdmin) {
		return ErrProtectedAdmin
	}
	return err
}

// SetSessionCookie writes the HttpOnly session cookie on the HTTP response.
func (s *Service) SetSessionCookie(w http.ResponseWriter, rawToken string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    rawToken,
		Path:     "/",
		MaxAge:   int(sessionDuration.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secureCookie,
	})
}

// ClearSessionCookie deletes the session cookie from the browser.
func (s *Service) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secureCookie,
	})
}

// RequireAuth blocks requests without a valid Bearer token or session cookie.
// If an Authorization header is present, it is strictly validated as Bearer without falling back to cookies.
// MCP-scoped tokens (client_type == "mcp") are strictly restricted to /api/mcp to prevent REST/Admin privilege escalation.
func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, method, tokHash, clientType, ok := s.authenticateRequestWithClientType(r)
		if !ok {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if clientType == ClientTypeMCP && r.URL.Path != "/api/mcp" {
			applog.L("auth").Warn("mcp token blocked on non-mcp route",
				"req_id", applog.RequestID(r.Context()),
				"user_id", user.ID,
				"path", r.URL.Path,
			)
			http.Error(w, `{"error":"forbidden: MCP tokens are restricted to /api/mcp"}`, http.StatusForbidden)
			return
		}
		if clientType == ClientTypeClipper && !(r.Method == http.MethodPost && r.URL.Path == "/api/clip") {
			applog.L("auth").Warn("clipper token blocked on non-clip route",
				"req_id", applog.RequestID(r.Context()),
				"user_id", user.ID,
				"method", r.Method,
				"path", r.URL.Path,
			)
			http.Error(w, `{"error":"forbidden: clipper tokens are restricted to POST /api/clip"}`, http.StatusForbidden)
			return
		}
		applog.SetRequestUser(r.Context(), user.ID, method)
		ctx := context.WithValue(r.Context(), userContextKey, user)
		ctx = context.WithValue(ctx, authMethodContextKey, method)
		ctx = context.WithValue(ctx, tokenHashContextKey, tokHash)
		ctx = context.WithValue(ctx, clientTypeContextKey, clientType)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// AuthenticateRequest resolves a full-access user session from Authorization: Bearer or session cookie.
// Scoped tokens (mcp, clipper) are rejected here so non-scoped callers (such as media proxy and auth status) never accept them.
func (s *Service) AuthenticateRequest(r *http.Request) (*User, string, string, bool) {
	user, method, tokHash, clientType, ok := s.authenticateRequestWithClientType(r)
	if !ok || clientType == ClientTypeMCP || clientType == ClientTypeClipper {
		return nil, "", "", false
	}
	return user, method, tokHash, true
}

func (s *Service) authenticateRequestWithClientType(r *http.Request) (*User, string, string, string, bool) {
	if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
		tok, ok := ExtractBearerToken(r)
		if !ok {
			return nil, "", "", "", false
		}
		user, clientType, err := s.authenticateWithClientType(r.Context(), tok)
		if err != nil {
			return nil, "", "", "", false
		}
		return user, AuthMethodBearer, hashToken(tok), clientType, true
	}

	c, err := r.Cookie(SessionCookieName)
	if err != nil {
		return nil, "", "", "", false
	}
	user, clientType, err := s.authenticateWithClientType(r.Context(), c.Value)
	if err != nil {
		return nil, "", "", "", false
	}
	return user, AuthMethodCookie, hashToken(c.Value), clientType, true
}

// RequireAdmin blocks non-admin users with 403 Forbidden.
func (s *Service) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if user.Role != RoleAdmin {
			http.Error(w, `{"error":"forbidden: admin only"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// UserFromContext retrieves the authenticated user attached by RequireAuth.
func UserFromContext(ctx context.Context) (*User, bool) {
	u, ok := ctx.Value(userContextKey).(*User)
	return u, ok
}

// AuthMethodFromContext retrieves the authentication mechanism ("bearer" or "cookie") attached by RequireAuth.
func AuthMethodFromContext(ctx context.Context) string {
	m, _ := ctx.Value(authMethodContextKey).(string)
	return m
}

// SessionTokenHashFromContext retrieves the SHA-256 hash of the current request's token.
func SessionTokenHashFromContext(ctx context.Context) string {
	h, _ := ctx.Value(tokenHashContextKey).(string)
	return h
}

// ClientTypeFromContext retrieves the session client_type attached by RequireAuth.
func ClientTypeFromContext(ctx context.Context) string {
	ct, _ := ctx.Value(clientTypeContextKey).(string)
	return ct
}

func trimRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func parseTimestamp(raw string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, time.RFC3339Nano} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, errors.New("invalid timestamp")
}

func generateToken() (string, string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	raw := base64.RawURLEncoding.EncodeToString(buf)
	return raw, hashToken(raw), nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
