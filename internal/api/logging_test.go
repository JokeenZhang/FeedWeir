package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
)

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncLogBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func setupTestLogger(t *testing.T, level, format string) *syncLogBuffer {
	t.Helper()
	var logs syncLogBuffer
	applog.Init(level, format, &logs)
	t.Cleanup(func() { applog.Init("info", "text", os.Stderr) })
	return &logs
}

func newTestServerForLogging(t *testing.T) (*Server, *db.Store) {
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
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	staticUI := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html>ok</html>"))
	})
	srv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, staticUI)
	t.Cleanup(func() { srv.Wait() })
	return srv, store
}

func TestAccessLogLevelMatrix(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		status int
		durMs  int64
		want   slog.Level
	}{
		{name: "health fast", method: http.MethodGet, path: "/api/health", status: 200, durMs: 2, want: slog.LevelDebug},
		{name: "health slow", method: http.MethodGet, path: "/api/health", status: 200, durMs: 1200, want: slog.LevelInfo},
		{name: "static fast", method: http.MethodGet, path: "/index.html", status: 200, durMs: 5, want: slog.LevelDebug},
		{name: "static slow", method: http.MethodGet, path: "/index.html", status: 200, durMs: 1000, want: slog.LevelInfo},
		{name: "media asset 200 fast", method: http.MethodGet, path: "/api/media/asset/feed-1_a/abc.png", status: 200, durMs: 15, want: slog.LevelDebug},
		{name: "media asset 304 fast", method: http.MethodGet, path: "/api/media/asset/feed-1_a/abc.png", status: 304, durMs: 15, want: slog.LevelDebug},
		{name: "media asset slow", method: http.MethodGet, path: "/api/media/asset/feed-1_a/abc.png", status: 200, durMs: 1500, want: slog.LevelInfo},
		{name: "api get fast", method: http.MethodGet, path: "/api/feeds", status: 200, durMs: 10, want: slog.LevelDebug},
		{name: "api get slow", method: http.MethodGet, path: "/api/feeds", status: 200, durMs: 1000, want: slog.LevelInfo},
		{name: "api write", method: http.MethodPost, path: "/api/folders", status: 201, durMs: 5, want: slog.LevelInfo},
		{name: "client 4xx", method: http.MethodGet, path: "/api/feeds", status: 404, durMs: 1, want: slog.LevelWarn},
		{name: "server 5xx", method: http.MethodGet, path: "/api/feeds", status: 500, durMs: 1, want: slog.LevelError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := accessLogLevel(tc.method, tc.path, tc.status, tc.durMs); got != tc.want {
				t.Fatalf("accessLogLevel(%s, %s, %d, %d) = %v, want %v", tc.method, tc.path, tc.status, tc.durMs, got, tc.want)
			}
		})
	}
}

func TestAccessLogNoiseControlAndQueryRedaction(t *testing.T) {
	logs := setupTestLogger(t, "info", "json")

	srv, store := newTestServerForLogging(t)
	handler := srv.Handler()

	// Create a dummy asset file to verify 200 /api/media/asset/ silence at INFO
	assetDir := filepath.Join(store.AssetsDir, "feed-1_test")
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetDir, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Setup admin user and get session cookie
	setupBody := `{"username":"secret-admin-name","password":"super-secret-password"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(setupBody))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "192.168.10.55:12345"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d, want 201", rec.Code)
	}
	// Seed feed id=1 owned by the admin user so asset ownership check passes
	if _, err := store.DB.ExecContext(context.Background(), `INSERT INTO feeds(id, user_id, title, feed_url) VALUES (1, 1, 'test', 'https://example.com/feed.xml')`); err != nil {
		t.Fatal(err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie")
	}
	sessionCookie := cookies[0]

	logs.Reset()

	// 1. /api/health, static /, /api/media/asset/... 200, and normal GET /api/feeds 200 should be silent at INFO
	for _, path := range []string{
		"/api/health",
		"/",
		"/api/feeds",
		"/api/media/asset/feed-1_test/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.png",
	} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(sessionCookie)
		r.RemoteAddr = "192.168.10.55:12345"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, w.Code)
		}
	}
	if got := logs.String(); got != "" {
		t.Fatalf("expected no INFO logs for health/static/asset/GET feeds, got: %s", got)
	}

	// 1b. Write operation (POST /api/folders) should log at INFO with user_id & auth_method
	rWrite := httptest.NewRequest(http.MethodPost, "/api/folders", strings.NewReader(`{"name":"Tech"}`))
	rWrite.Header.Set("Content-Type", "application/json")
	rWrite.AddCookie(sessionCookie)
	rWrite.RemoteAddr = "192.168.10.55:12345"
	wWrite := httptest.NewRecorder()
	handler.ServeHTTP(wWrite, rWrite)
	if wWrite.Code != http.StatusCreated && wWrite.Code != http.StatusOK {
		t.Fatalf("POST /api/folders status = %d", wWrite.Code)
	}
	writeOut := logs.String()
	if !strings.Contains(writeOut, `"level":"INFO"`) || !strings.Contains(writeOut, `"/api/folders"`) || !strings.Contains(writeOut, `"auth_method":"cookie"`) || !strings.Contains(writeOut, `"user_id":1`) {
		t.Fatalf("expected INFO write log with user_id & auth_method, got: %s", writeOut)
	}
	logs.Reset()

	// 2. Media proxy 401 with sensitive query params should log WARN without leaking query/sig/target URL
	rProxy := httptest.NewRequest(http.MethodGet, "/api/media/proxy?url=https://secret.example/img.png?token=ABC&sig=XYZ", nil)
	rProxy.RemoteAddr = "192.168.10.55:12345"
	wProxy := httptest.NewRecorder()
	handler.ServeHTTP(wProxy, rProxy)
	if wProxy.Code != http.StatusUnauthorized {
		t.Fatalf("media proxy status = %d, want 401", wProxy.Code)
	}
	warnOut := logs.String()
	if !strings.Contains(warnOut, `"level":"WARN"`) || !strings.Contains(warnOut, `"/api/media/proxy"`) {
		t.Fatalf("expected WARN log for /api/media/proxy, got: %s", warnOut)
	}
	for _, forbidden := range []string{"token=ABC", "sig=XYZ", "secret.example", "192.168.10.55"} {
		if strings.Contains(warnOut, forbidden) {
			t.Fatalf("log leaked %q: %s", forbidden, warnOut)
		}
	}
	if !strings.Contains(warnOut, "192.168.10.*") {
		t.Fatalf("expected masked client IP 192.168.10.* in %s", warnOut)
	}

	// 3. Switch to DEBUG: /api/health and GET /api/feeds should now be logged
	logs.Reset()
	applog.Init("debug", "json", logs)
	rHealth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	wHealth := httptest.NewRecorder()
	handler.ServeHTTP(wHealth, rHealth)
	if !strings.Contains(logs.String(), `"level":"DEBUG"`) || !strings.Contains(logs.String(), `"/api/health"`) {
		t.Fatalf("expected DEBUG log for /api/health, got: %s", logs.String())
	}
}

func TestFailedLoginDoesNotLogUsernameOrPassword(t *testing.T) {
	logs := setupTestLogger(t, "info", "json")

	srv, _ := newTestServerForLogging(t)
	handler := srv.Handler()

	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"private-alice","password":"my-secret-pw"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "10.20.30.40:9999"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login status = %d, want 401", rec.Code)
	}

	out := logs.String()
	if !strings.Contains(out, `"level":"WARN"`) {
		t.Fatalf("expected WARN log on failed login, got: %s", out)
	}
	for _, forbidden := range []string{"private-alice", "my-secret-pw", "10.20.30.40"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("login log leaked %q: %s", forbidden, out)
		}
	}
}

func TestRecoverMiddlewareRedactsPanicAndReturns500(t *testing.T) {
	logs := setupTestLogger(t, "info", "json")

	var s *Server
	h := s.withAccessLog(withRecover(withGzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom fetching https://feed.example.com/private?token=SECRET123")
	}))))

	req := httptest.NewRequest(http.MethodGet, "/api/test-panic?token=QUERYSECRET", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.RemoteAddr = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if ce := rec.Header().Get("Content-Encoding"); ce != "" {
		t.Fatalf("expected empty Content-Encoding on pre-header panic 500, got %q", ce)
	}
	var respBody map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil || respBody["error"] != "internal server error" {
		t.Fatalf("unexpected 500 body: %s", rec.Body.String())
	}

	out := logs.String()
	if !strings.Contains(out, `"level":"ERROR"`) || !strings.Contains(out, "http handler panic recovered") {
		t.Fatalf("expected ERROR panic recovery log, got: %s", out)
	}
	for _, forbidden := range []string{"SECRET123", "QUERYSECRET", "/private"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("panic log leaked %q: %s", forbidden, out)
		}
	}
	if !strings.Contains(out, "https://feed.example.com") {
		t.Fatalf("expected redacted scheme://host in panic log: %s", out)
	}
}

func TestRecoverAfterWriteHeaderThroughGzip(t *testing.T) {
	logs := setupTestLogger(t, "info", "json")

	var s *Server
	h := s.withAccessLog(withRecover(withGzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"partial":true}`))
		panic("mid-stream boom https://feed.example.com/secret?token=POSTHEADER")
	}))))

	req := httptest.NewRequest(http.MethodGet, "/api/stream-panic", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (header already sent)", rec.Code)
	}
	gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("expected valid gzip stream closed by defer after panic: %v", err)
	}
	bodyBytes, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || string(bodyBytes) != `{"partial":true}` {
		t.Fatalf("unexpected decompressed body (%v): %q", err, string(bodyBytes))
	}
	out := logs.String()
	if !strings.Contains(out, `"level":"ERROR"`) || !strings.Contains(out, "http handler panic recovered") {
		t.Fatalf("expected ERROR log for post-header panic, got: %s", out)
	}
	if strings.Contains(out, "POSTHEADER") {
		t.Fatalf("post-header panic log leaked token: %s", out)
	}
}

func TestResponseControllerFlushThroughAccessLogAndGzip(t *testing.T) {
	_ = setupTestLogger(t, "info", "json")

	var s *Server
	h := s.withAccessLog(withGzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("chunk1-"))
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Fatalf("ResponseController.Flush failed: %v", err)
		}
		_, _ = w.Write([]byte("chunk2"))
	})))

	req := httptest.NewRequest(http.MethodGet, "/api/stream", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if !rec.Flushed {
		t.Fatalf("expected underlying ResponseRecorder.Flushed == true")
	}
	gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip.NewReader error: %v", err)
	}
	got, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || string(got) != "chunk1-chunk2" {
		t.Fatalf("got %q (%v), want chunk1-chunk2", string(got), err)
	}
}

func TestWriteErr5xxRecordedThroughGzip(t *testing.T) {
	logs := setupTestLogger(t, "info", "json")

	var s *Server
	h := s.withAccessLog(withGzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusInternalServerError, `upstream https://db.example.com/path?token=SECRET5XX failed`)
	})))

	req := httptest.NewRequest(http.MethodGet, "/api/fail", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if _, err := io.ReadAll(rec.Body); err != nil {
		t.Fatal(err)
	}

	out := logs.String()
	if !strings.Contains(out, `"level":"ERROR"`) || !strings.Contains(out, `"error":`) {
		t.Fatalf("expected ERROR log with error detail through gzip, got: %s", out)
	}
	if strings.Contains(out, "SECRET5XX") || strings.Contains(out, "/path") {
		t.Fatalf("5xx error log leaked sensitive info: %s", out)
	}
	if !strings.Contains(out, "https://db.example.com") {
		t.Fatalf("expected redacted host in 5xx error log: %s", out)
	}
}

func TestSlowRequestAndAuthMethodsAndCSRFReason(t *testing.T) {
	logs := setupTestLogger(t, "info", "json")

	// 1. Real slow request (>= 1s) through withAccessLog emits INFO + slow=true
	var s *Server
	slowHandler := s.withAccessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1020 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	slowRec := httptest.NewRecorder()
	slowHandler.ServeHTTP(slowRec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if !strings.Contains(logs.String(), `"level":"INFO"`) || !strings.Contains(logs.String(), `"slow":true`) {
		t.Fatalf("expected INFO slow=true log for >=1s request, got: %s", logs.String())
	}
	logs.Reset()

	// 2. Bearer token auth + signed media auth + CSRF 403 reason
	srv, store := newTestServerForLogging(t)
	handler := srv.Handler()
	user, err := srv.auth.SetupUser(context.Background(), "bearer-user", "strong-password-123")
	if err != nil {
		t.Fatal(err)
	}
	_, bearerTok, _, err := srv.auth.LoginWithClient(context.Background(), "bearer-user", "strong-password-123", auth.ClientTypeCLI, "test-cli")
	if err != nil {
		t.Fatal(err)
	}

	assetDir := filepath.Join(store.AssetsDir, "feed-1_test")
	_ = os.MkdirAll(assetDir, 0o755)
	assetFile := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.png"
	_ = os.WriteFile(filepath.Join(assetDir, assetFile), []byte("png"), 0o644)
	if _, err := store.DB.ExecContext(context.Background(), `INSERT INTO feeds(id, user_id, title, feed_url) VALUES (1, ?, 'test', 'https://example.com/feed.xml')`, user.ID); err != nil {
		t.Fatal(err)
	}

	logs.Reset()
	rBearer := httptest.NewRequest(http.MethodPost, "/api/folders", strings.NewReader(`{"name":"BearerFolder"}`))
	rBearer.Header.Set("Content-Type", "application/json")
	rBearer.Header.Set("Authorization", "Bearer "+bearerTok)
	wBearer := httptest.NewRecorder()
	handler.ServeHTTP(wBearer, rBearer)
	if wBearer.Code != http.StatusCreated && wBearer.Code != http.StatusOK {
		t.Fatalf("bearer POST /api/folders status = %d", wBearer.Code)
	}
	bearerOut := logs.String()
	if !strings.Contains(bearerOut, `"auth_method":"bearer"`) || strings.Contains(bearerOut, bearerTok) {
		t.Fatalf("unexpected bearer log: %s", bearerOut)
	}
	logs.Reset()

	// Signed media URL (200 at DEBUG, must not leak sig/uid/exp even at DEBUG)
	applog.Init("debug", "json", logs)
	signedPath, _, err := srv.media.SignMediaPath(context.Background(), user.ID, "/api/media/asset/feed-1_test/"+assetFile, media.DefaultMediaSignTTL)
	if err != nil {
		t.Fatal(err)
	}
	rSigned := httptest.NewRequest(http.MethodGet, signedPath, nil)
	wSigned := httptest.NewRecorder()
	handler.ServeHTTP(wSigned, rSigned)
	if wSigned.Code != http.StatusOK {
		t.Fatalf("signed asset status = %d, want 200", wSigned.Code)
	}
	signedOut := logs.String()
	if !strings.Contains(signedOut, `"auth_method":"signed"`) || strings.Contains(signedOut, "sig=") {
		t.Fatalf("unexpected signed media log: %s", signedOut)
	}
	logs.Reset()

	// CSRF 403 reason at WARN
	applog.Init("info", "json", logs)
	rCSRF := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{}`))
	rCSRF.Header.Set("Sec-Fetch-Site", "cross-site")
	wCSRF := httptest.NewRecorder()
	handler.ServeHTTP(wCSRF, rCSRF)
	if wCSRF.Code != http.StatusForbidden {
		t.Fatalf("CSRF status = %d, want 403", wCSRF.Code)
	}
	if !strings.Contains(logs.String(), `"reason":"cross-site request blocked"`) {
		t.Fatalf("expected CSRF reason in WARN log: %s", logs.String())
	}
}

func TestConcurrentAccessLogAndAbortHandlerAndFetchRedaction(t *testing.T) {
	logs := setupTestLogger(t, "info", "json")

	// 1. Concurrent access log + SetRequestUser under -race
	var s *Server
	h := s.withAccessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		applog.SetRequestUser(r.Context(), 42, auth.AuthMethodBearer)
		w.WriteHeader(http.StatusCreated)
	}))
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/concurrent", nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
		}()
	}
	wg.Wait()
	if !strings.Contains(logs.String(), `"user_id":42`) {
		t.Fatalf("expected user_id=42 in concurrent logs, got: %s", logs.String())
	}
	logs.Reset()

	// 2. http.ErrAbortHandler re-panics cleanly without ERROR log
	abortHandler := s.withAccessLog(withRecover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	})))
	func() {
		defer func() {
			if rec := recover(); rec != http.ErrAbortHandler {
				t.Fatalf("expected http.ErrAbortHandler to propagate, got %v", rec)
			}
		}()
		abortHandler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/abort", nil))
	}()
	if strings.Contains(logs.String(), "http handler panic recovered") {
		t.Fatalf("did not expect ErrAbortHandler to log panic error: %s", logs.String())
	}
	logs.Reset()

	// 3. FetchFeed error log redacts feed URL path/query token
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()

	srv, store := newTestServerForLogging(t)
	u, err := srv.auth.SetupUser(context.Background(), "fetcher-secret-user", "strong-password-123")
	if err != nil {
		t.Fatal(err)
	}
	res, err := store.DB.ExecContext(context.Background(),
		`INSERT INTO feeds(user_id, title, feed_url) VALUES (?, ?, ?)`,
		u.ID, "Secret Feed", upstream.URL+"/private/rss.xml?token=FEEDSECRET",
	)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := res.LastInsertId()
	if _, err := srv.fetcher.FetchFeed(context.Background(), feedID); err == nil {
		t.Fatalf("expected FetchFeed 500 error")
	}
	fetchOut := logs.String()
	if !strings.Contains(fetchOut, "feed fetch failed") || strings.Contains(fetchOut, "FEEDSECRET") || strings.Contains(fetchOut, "/private/rss.xml") {
		t.Fatalf("unexpected FetchFeed error log: %s", fetchOut)
	}
}
