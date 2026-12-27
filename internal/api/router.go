package api

import (
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/clash"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/integrations"
	"github.com/feedweir/feedweir/internal/jobs"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/feedweir/feedweir/internal/service"
	"github.com/feedweir/feedweir/internal/vector"
	"github.com/feedweir/feedweir/internal/version"
)

// Server wires all REST API handlers, services, and static web UI fallback.
type Server struct {
	cfg                 *config.Config
	store               *db.Store
	auth                *auth.Service
	fetcher             *fetcher.Service
	media               *media.Service
	clash               *clash.Service
	vector              *vector.Service
	folders             *service.FolderService
	feeds               *service.FeedService
	entries             *service.EntryService
	tags                *service.TagService
	clips               *service.ClipService
	jobs                *jobs.Coordinator
	archiveExporter     integrations.ArchiveExporter
	ui                  http.Handler
	baseCtx             context.Context
	rateMu              sync.Mutex
	rateAttempts        map[string][]time.Time
	startedAt           time.Time
	logLevelMu          sync.Mutex
	logLevelGen         uint64
	logLevelRevertTimer *time.Timer
}

// NewServer constructs the root HTTP handler for FeedWeir.
func NewServer(cfg *config.Config, store *db.Store, authSvc *auth.Service, fetcherSvc *fetcher.Service, mediaSvc *media.Service, uiHandler http.Handler, baseCtx ...context.Context) *Server {
	ctx := context.Background()
	if len(baseCtx) > 0 && baseCtx[0] != nil {
		ctx = baseCtx[0]
	}
	srv := &Server{
		cfg:          cfg,
		store:        store,
		auth:         authSvc,
		fetcher:      fetcherSvc,
		media:        mediaSvc,
		vector:       vector.NewService(store, ctx),
		folders:      service.NewFolderService(store),
		feeds:        service.NewFeedService(store),
		entries:      service.NewEntryService(store),
		tags:         service.NewTagService(store),
		clips:        service.NewClipService(store),
		jobs:            jobs.NewCoordinator(),
		archiveExporter: integrations.NewDefaultArchiveExporter(),
		ui:              uiHandler,
		baseCtx:      ctx,
		rateAttempts: make(map[string][]time.Time),
		startedAt:    time.Now().UTC(),
	}
	if fetcherSvc != nil {
		fetcherSvc.SetScheduledRefreshHooks(fetcher.ScheduledRefreshHooks{
			OnStart:    srv.onScheduledRefreshStart,
			OnItemDone: srv.onScheduledRefreshItemDone,
			OnFinish:   srv.onScheduledRefreshFinish,
		})
	}
	return srv
}

// Handler builds the root http.Handler for the Server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Public routes
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/setup", s.handleAuthSetup)
	mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)

	// Authenticated user routes (strictly scoped by user_id)
	priv := http.NewServeMux()
	priv.HandleFunc("POST /api/auth/password", s.handleChangePassword)
	priv.HandleFunc("GET /api/auth/tokens", s.handleListTokens)
	priv.HandleFunc("POST /api/auth/tokens", s.handleCreateToken)
	priv.HandleFunc("DELETE /api/auth/tokens/{id}", s.handleDeleteToken)

	priv.HandleFunc("GET /api/folders", s.handleListFolders)
	priv.HandleFunc("POST /api/folders", s.handleCreateFolder)
	priv.HandleFunc("PATCH /api/folders/{id}", s.handleUpdateFolder)
	priv.HandleFunc("DELETE /api/folders/{id}", s.handleDeleteFolder)

	priv.HandleFunc("GET /api/feeds", s.handleListFeeds)
	priv.HandleFunc("GET /api/feeds/health", s.handleGetFeedHealth)
	priv.HandleFunc("GET /api/feeds/unsubscribed", s.handleListUnsubscribedFeeds)
	priv.HandleFunc("POST /api/feeds/discover", s.handleDiscoverFeeds)
	priv.HandleFunc("POST /api/feeds", s.handleCreateFeed)
	priv.HandleFunc("PATCH /api/feeds/{id}", s.handleUpdateFeed)
	priv.HandleFunc("DELETE /api/feeds/{id}", s.handleDeleteFeed)
	priv.HandleFunc("POST /api/feeds/{id}/restore", s.handleRestoreFeed)
	priv.HandleFunc("POST /api/feeds/{id}/refresh", s.handleRefreshFeed)
	priv.HandleFunc("POST /api/feeds/{id}/backfill-fulltext", s.handleBackfillFeedFulltext)
	priv.HandleFunc("GET /api/feeds/{id}/archive-rules", s.handleListFeedArchiveRules)
	priv.HandleFunc("POST /api/feeds/{id}/archive-rules", s.handleCreateFeedArchiveRule)
	priv.HandleFunc("PATCH /api/feeds/{id}/archive-rules/{ruleId}", s.handleUpdateFeedArchiveRule)
	priv.HandleFunc("DELETE /api/feeds/{id}/archive-rules/{ruleId}", s.handleDeleteFeedArchiveRule)
	priv.HandleFunc("POST /api/feeds/{id}/archive-rules/preview", s.handlePreviewFeedArchiveRules)
	priv.HandleFunc("POST /api/feeds/{id}/archive-rules/apply", s.handleApplyFeedArchiveRules)
	priv.HandleFunc("GET /api/feeds/refresh-status", s.handleGetRefreshStatus)
	priv.HandleFunc("POST /api/feeds/refresh-all", s.handleRefreshAllFeeds)
	priv.HandleFunc("POST /api/feeds/resubscribe-batch", s.handleBatchResubscribeFeeds)
	priv.HandleFunc("POST /api/recovery/run", s.handleRunRecovery)
	priv.HandleFunc("GET /api/recovery/status", s.handleGetRecoveryStatus)

	priv.HandleFunc("POST /api/opml/preview", s.handlePreviewOPML)
	priv.HandleFunc("POST /api/opml/import-selected", s.handleImportSelectedOPML)
	priv.HandleFunc("POST /api/opml/import", s.handleImportOPML)
	priv.HandleFunc("GET /api/opml/export", s.handleExportOPML)

	priv.HandleFunc("GET /api/locate", s.handleLocate)
	priv.HandleFunc("POST /api/share-links", s.handleCreateShareLink)
	priv.HandleFunc("GET /api/entries", s.handleListEntries)
	priv.HandleFunc("GET /api/entries/semantic-search", s.handleSemanticSearchEntries)
	priv.HandleFunc("POST /api/entries/mark-read", s.handleMarkRead)
	priv.HandleFunc("POST /api/entries/mark-unread", s.handleMarkUnread)
	priv.HandleFunc("POST /api/entries/batch-tags", s.handleBatchAttachTag)
	priv.HandleFunc("GET /api/entries/{id}", s.handleGetEntry)
	priv.HandleFunc("GET /api/entries/{id}/markdown", s.handleExportEntryMarkdown)
	priv.HandleFunc("GET /api/entries/{id}/similar", s.handleSimilarEntries)
	priv.HandleFunc("PATCH /api/entries/{id}", s.handleUpdateEntry)
	priv.HandleFunc("POST /api/entries/{id}/fulltext", s.handleFetchFulltext)
	priv.HandleFunc("POST /api/entries/{id}/archive-media", s.handleArchiveEntryMedia)
	priv.HandleFunc("DELETE /api/entries/{id}/archive-media", s.handleUnarchiveEntryMedia)
	priv.HandleFunc("GET /api/annotations", s.handleListUserAnnotations)
	priv.HandleFunc("GET /api/annotations/export", s.handleExportAnnotations)
	priv.HandleFunc("GET /api/entries/{id}/annotations", s.handleListEntryAnnotations)
	priv.HandleFunc("POST /api/entries/{id}/annotations", s.handleCreateEntryAnnotation)
	priv.HandleFunc("PATCH /api/annotations/{id}", s.handleUpdateAnnotation)
	priv.HandleFunc("DELETE /api/annotations/{id}", s.handleDeleteAnnotation)
	priv.HandleFunc("POST /api/annotations/{id}/comments", s.handleCreateAnnotationComment)
	priv.HandleFunc("PATCH /api/annotations/{id}/comments/{commentId}", s.handleUpdateAnnotationComment)
	priv.HandleFunc("DELETE /api/annotations/{id}/comments/{commentId}", s.handleDeleteAnnotationComment)
	priv.HandleFunc("GET /api/entries/{id}/links", s.handleListEntryLinks)
	priv.HandleFunc("POST /api/entries/{id}/links", s.handleCreateEntryLink)
	priv.HandleFunc("DELETE /api/entries/{id}/links/{linkId}", s.handleDeleteEntryLink)
	priv.HandleFunc("POST /api/entries/{id}/tags", s.handleAttachEntryTag)
	priv.HandleFunc("DELETE /api/entries/{id}/tags/{tagId}", s.handleDetachEntryTag)

	priv.HandleFunc("GET /api/tags", s.handleListTags)
	priv.HandleFunc("POST /api/tags", s.handleCreateTag)
	priv.HandleFunc("PATCH /api/tags/{id}", s.handleUpdateTag)
	priv.HandleFunc("DELETE /api/tags/{id}", s.handleDeleteTag)

	priv.HandleFunc("GET /api/settings", s.handleGetSettings)
	priv.HandleFunc("PUT /api/settings", s.handleUpdateSettings)
	priv.HandleFunc("GET /api/me/stats", s.handleMyStats)
	priv.HandleFunc("POST /api/me/prune", s.handleRunMyPrune)
	priv.HandleFunc("GET /api/export/archive", s.handleExportArchive)
	priv.HandleFunc("POST /api/media/sign", s.handleSignMedia)

	priv.HandleFunc("GET /api/webdav/config", s.handleGetWebDAVConfig)
	priv.HandleFunc("PUT /api/webdav/config", s.handleUpdateWebDAVConfig)
	priv.HandleFunc("POST /api/webdav/test", s.handleTestWebDAV)
	priv.HandleFunc("POST /api/webdav/backup", s.handleRunWebDAVBackup)
	priv.HandleFunc("GET /api/webdav/backups", s.handleListWebDAVBackups)
	priv.HandleFunc("POST /api/webdav/restore", s.handleRestoreWebDAVBackup)

	priv.HandleFunc("GET /api/sync/bootstrap", s.handleSyncBootstrap)
	priv.HandleFunc("GET /api/sync/changes", s.handleSyncChanges)
	priv.HandleFunc("POST /api/sync/mutations", s.handleSyncMutations)

	priv.HandleFunc("POST /api/mcp", s.handleMCPPost)
	priv.HandleFunc("GET /api/mcp", s.handleMCPGet)
	priv.HandleFunc("DELETE /api/mcp", s.handleMCPDelete)

	priv.HandleFunc("POST /api/clip", s.handleClipArticle)

	priv.HandleFunc("GET /api/rules", s.handleListIngestRules)
	priv.HandleFunc("POST /api/rules", s.handleCreateIngestRule)
	priv.HandleFunc("PATCH /api/rules/{id}", s.handleUpdateIngestRule)
	priv.HandleFunc("DELETE /api/rules/{id}", s.handleDeleteIngestRule)
	priv.HandleFunc("POST /api/rules/preview", s.handlePreviewIngestRule)
	priv.HandleFunc("POST /api/rules/{id}/test-webhook", s.handleTestIngestRuleWebhook)

	priv.HandleFunc("GET /api/siyuan/config", s.handleGetSiYuanConfig)
	priv.HandleFunc("PUT /api/siyuan/config", s.handleUpdateSiYuanConfig)
	priv.HandleFunc("POST /api/siyuan/test", s.handleTestSiYuan)
	priv.HandleFunc("GET /api/siyuan/entry/{id}", s.handleGetSiYuanEntryStatus)
	priv.HandleFunc("POST /api/siyuan/sync-entry/{id}", s.handleSyncSiYuanEntry)
	priv.HandleFunc("POST /api/siyuan/sync-protected", s.handleSyncSiYuanProtected)

	priv.HandleFunc("GET /api/vector/status", s.handleGetVectorStatus)
	priv.HandleFunc("POST /api/vector/reindex", s.handleTriggerVectorReindex)

	// Admin-only routes
	adminMux := http.NewServeMux()
	adminMux.HandleFunc("GET /api/admin/users", s.handleAdminListUsers)
	adminMux.HandleFunc("POST /api/admin/users", s.handleAdminCreateUser)
	adminMux.HandleFunc("PATCH /api/admin/users/{id}", s.handleAdminUpdateUser)
	adminMux.HandleFunc("DELETE /api/admin/users/{id}", s.handleAdminDeleteUser)
	adminMux.HandleFunc("POST /api/admin/proxy/test", s.handleAdminTestProxy)
	adminMux.HandleFunc("GET /api/admin/clash/status", s.handleAdminClashStatus)
	adminMux.HandleFunc("PUT /api/admin/clash/config", s.handleAdminClashUpdateConfig)
	adminMux.HandleFunc("POST /api/admin/clash/refresh", s.handleAdminClashRefresh)
	adminMux.HandleFunc("POST /api/admin/clash/select", s.handleAdminClashSelectNode)
	adminMux.HandleFunc("POST /api/admin/clash/test", s.handleAdminClashTestDelays)
	adminMux.HandleFunc("POST /api/admin/clash/install-binary", s.handleAdminClashInstallBinary)
	adminMux.HandleFunc("GET /api/backups", s.handleListBackups)
	adminMux.HandleFunc("POST /api/backups", s.handleCreateBackup)
	adminMux.HandleFunc("GET /api/backups/{filename}/download", s.handleDownloadBackup)
	adminMux.HandleFunc("DELETE /api/backups/{filename}", s.handleDeleteBackup)
	adminMux.HandleFunc("POST /api/maintenance/prune", s.handleRunMaintenancePrune)
	adminMux.HandleFunc("GET /api/admin/diagnostics/logs", s.handleAdminDiagnosticsLogs)
	adminMux.HandleFunc("PUT /api/admin/diagnostics/log-level", s.handleAdminSetLogLevel)
	adminMux.HandleFunc("GET /api/admin/diagnostics/bundle", s.handleAdminDiagnosticsBundle)
	adminMux.HandleFunc("POST /api/admin/embedding/test", s.handleAdminTestEmbedding)

	adminProtected := s.auth.RequireAdmin(adminMux)
	priv.Handle("/api/admin/", adminProtected)
	priv.Handle("/api/backups", adminProtected)
	priv.Handle("/api/backups/", adminProtected)
	priv.Handle("/api/maintenance/", adminProtected)

	mux.HandleFunc("GET /api/media/proxy", s.requireMediaAuth(s.handleMediaProxy))
	mux.HandleFunc("GET /api/media/asset/{prefix}/{file}", s.requireMediaAuth(s.handleMediaAsset))
	mux.Handle("/api/", s.auth.RequireAuth(priv))
	if s.ui != nil {
		mux.Handle("/", s.ui)
	}

	return s.withAccessLog(withRecover(withSecurityHeaders(s.withCORS(s.withSameOriginCheck(withGzip(mux))))))
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
	errDetail   string
}

func (r *statusRecorder) WriteHeader(statusCode int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.status = statusCode
	r.ResponseWriter.WriteHeader(statusCode)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func findStatusRecorder(w http.ResponseWriter) *statusRecorder {
	for w != nil {
		if sr, ok := w.(*statusRecorder); ok {
			return sr
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil
		}
		w = u.Unwrap()
	}
	return nil
}

func setRecordedError(w http.ResponseWriter, msg string) {
	if msg == "" {
		return
	}
	if sr := findStatusRecorder(w); sr != nil && sr.errDetail == "" {
		sr.errDetail = applog.RedactString(msg)
	}
}

func accessLogLevel(method, path string, status int, durMs int64) slog.Level {
	switch {
	case status >= 500:
		return slog.LevelError
	case status >= 400:
		return slog.LevelWarn
	case durMs >= 1000:
		return slog.LevelInfo
	case path == "/api/health" || !strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/api/media/asset/"):
		return slog.LevelDebug
	case method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions:
		return slog.LevelInfo
	default:
		return slog.LevelDebug
	}
}

func (s *Server) withAccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, meta := applog.WithRequestMeta(r.Context())
		reqID, _, _ := meta.Snapshot()
		if reqID != "" {
			w.Header().Set("X-Request-Id", reqID)
		}
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(rec, r.WithContext(ctx))

		durMs := time.Since(start).Milliseconds()
		path := r.URL.Path
		level := accessLogLevel(r.Method, path, rec.status, durMs)
		logger := applog.L("http")
		if !logger.Enabled(ctx, level) {
			return
		}

		reqID, userID, authMethod := meta.Snapshot()
		attrs := make([]any, 0, 16)
		attrs = append(attrs,
			"req_id", reqID,
			"method", r.Method,
			"path", path,
			"status", rec.status,
			"bytes", rec.bytes,
			"duration_ms", durMs,
			"client_ip", applog.RedactIP(s.clientIP(r)),
		)
		if userID > 0 {
			attrs = append(attrs, "user_id", userID, "auth_method", authMethod)
		}
		if durMs >= 1000 {
			attrs = append(attrs, "slow", true)
		}
		if rec.errDetail != "" {
			if rec.status >= 500 {
				attrs = append(attrs, "error", rec.errDetail)
			} else if rec.status >= 400 {
				attrs = append(attrs, "reason", rec.errDetail)
			}
		}
		logger.Log(ctx, level, "http request", attrs...)
	})
}

func withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				stack := debug.Stack()
				if len(stack) > 2048 {
					stack = stack[:2048]
				}
				applog.L("http").Error("http handler panic recovered",
					"req_id", applog.RequestID(r.Context()),
					"method", r.Method,
					"path", r.URL.Path,
					"panic", applog.RedactString(fmt.Sprint(rec)),
					"stack", applog.RedactStack(string(stack)),
				)
				sr := findStatusRecorder(w)
				if sr == nil || !sr.wroteHeader {
					writeErr(w, http.StatusInternalServerError, "internal server error")
				}
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// Wait waits for any detached background goroutines launched by API requests to drain.
func (s *Server) Wait() {
	s.logLevelMu.Lock()
	s.logLevelGen++
	if s.logLevelRevertTimer != nil {
		s.logLevelRevertTimer.Stop()
		s.logLevelRevertTimer = nil
	}
	s.logLevelMu.Unlock()
	if s.vector != nil {
		s.vector.Wait()
	}
	s.jobs.Wait()
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
		if origin != "" && s.isAllowedCORSOrigin(origin) {
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Expose-Headers", "X-Request-Id, X-Export-Truncated, Content-Disposition")
			w.Header().Set("Access-Control-Max-Age", "86400")
			if r.Method == http.MethodOptions && strings.HasPrefix(r.URL.Path, "/api/") {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		} else if origin != "" && r.URL.Path == "/api/clip" {
			// Allow credential-less Bearer CORS strictly for POST /api/clip so browser bookmarklets
			// work out of the box without enabling cookies or relaxing CORS on any other endpoint.
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Expose-Headers", "X-Request-Id")
			w.Header().Set("Access-Control-Max-Age", "86400")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) isAllowedCORSOrigin(origin string) bool {
	for _, allowed := range s.cfg.CORSOrigins {
		if strings.EqualFold(origin, allowed) {
			return true
		}
	}
	return false
}

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	decided     bool
	compress    bool
	wroteHeader bool
}

func isCompressibleContentType(ct string) bool {
	if ct == "" {
		return false
	}
	lower := strings.ToLower(ct)
	if idx := strings.IndexByte(lower, ';'); idx >= 0 {
		lower = strings.TrimSpace(lower[:idx])
	}
	return lower == "application/json" ||
		strings.HasPrefix(lower, "text/") ||
		lower == "application/javascript" ||
		lower == "text/javascript" ||
		lower == "image/svg+xml" ||
		lower == "application/xml" ||
		lower == "application/manifest+json"
}

func (g *gzipResponseWriter) decide(status int) {
	if g.decided {
		return
	}
	g.decided = true
	if status == http.StatusNoContent || status == http.StatusNotModified || status == http.StatusPartialContent || (status >= 100 && status < 200) {
		return
	}
	h := g.Header()
	if h.Get("Content-Encoding") != "" {
		return
	}
	if !isCompressibleContentType(h.Get("Content-Type")) {
		return
	}
	h.Del("Content-Length")
	h.Add("Vary", "Accept-Encoding")
	h.Set("Content-Encoding", "gzip")
	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(g.ResponseWriter)
	g.gz = gz
	g.compress = true
}

func (g *gzipResponseWriter) WriteHeader(statusCode int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	g.decide(statusCode)
	g.ResponseWriter.WriteHeader(statusCode)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		g.WriteHeader(http.StatusOK)
	}
	if g.compress && g.gz != nil {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

func (g *gzipResponseWriter) Flush() {
	if g.compress && g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipResponseWriter) Close() {
	if g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipWriterPool.Put(g.gz)
		g.gz = nil
	}
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return g.ResponseWriter
}

func shouldSkipGzipPath(path string) bool {
	return strings.HasPrefix(path, "/api/media/") ||
		strings.HasPrefix(path, "/api/export/") ||
		(strings.HasPrefix(path, "/api/backups/") && strings.HasSuffix(path, "/download"))
}

func acceptsGzip(headerVal string) bool {
	return strings.Contains(strings.ToLower(headerVal), "gzip")
}

func withGzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead ||
			!acceptsGzip(r.Header.Get("Accept-Encoding")) ||
			shouldSkipGzipPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w}
		defer gw.Close()
		next.ServeHTTP(gw, r)
	})
}

const webContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' https: http: data: blob:; media-src 'self' https: http: blob:; font-src 'self' data:; connect-src 'self'; frame-src https: http:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "same-origin")
		// Keep API routes (notably /api/media/* sandbox CSP) untouched.
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Content-Security-Policy", webContentSecurityPolicy)
		}
		next.ServeHTTP(w, r)
	})
}

// withSameOriginCheck mitigates same-site cross-origin CSRF on cookie-authenticated API requests.
// Requests explicitly carrying Authorization: Bearer are exempt because browsers never auto-send Bearer headers cross-site.
// Whitelisted CORS origins may call POST /api/auth/login to obtain non-web Bearer tokens.
func (s *Server) withSameOriginCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if _, hasBearer := auth.ExtractBearerToken(r); hasBearer {
				next.ServeHTTP(w, r)
				return
			}
			originHeader := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
			if r.URL.Path == "/api/auth/login" && originHeader != "" && s.isAllowedCORSOrigin(originHeader) {
				next.ServeHTTP(w, r)
				return
			}
			if secSite := strings.ToLower(r.Header.Get("Sec-Fetch-Site")); secSite == "cross-site" {
				setRecordedError(w, "cross-site request blocked")
				writeErr(w, http.StatusForbidden, "cross-site request blocked")
				return
			}
			if origin, hasOrigin := r.Header["Origin"]; hasOrigin && len(origin) > 0 {
				raw := strings.TrimSpace(origin[0])
				if raw == "" || strings.EqualFold(raw, "null") {
					setRecordedError(w, "null origin blocked")
					writeErr(w, http.StatusForbidden, "null origin blocked")
					return
				}
				u, err := url.Parse(raw)
				if err != nil || !strings.EqualFold(u.Host, r.Host) {
					setRecordedError(w, "origin mismatch")
					writeErr(w, http.StatusForbidden, "origin mismatch")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

type mediaContextKey string

const mediaUserIDContextKey mediaContextKey = "media_user_id"

func mediaUserIDFromContext(ctx context.Context) int64 {
	uid, _ := ctx.Value(mediaUserIDContextKey).(int64)
	return uid
}

func (s *Server) requireMediaAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
			if u, method, _, ok := s.auth.AuthenticateRequest(r); ok && u != nil {
				ctx := context.WithValue(r.Context(), mediaUserIDContextKey, u.ID)
				applog.SetRequestUser(ctx, u.ID, method)
				next(w, r.WithContext(ctx))
				return
			}
			setRecordedError(w, "media unauthorized")
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("sig") != "" {
			if uid, ok := s.media.VerifyMediaRequest(r.Context(), r); ok {
				if active, err := s.auth.IsUserActive(r.Context(), uid); err == nil && active {
					ctx := context.WithValue(r.Context(), mediaUserIDContextKey, uid)
					applog.SetRequestUser(ctx, uid, "signed")
					next(w, r.WithContext(ctx))
					return
				}
			}
			setRecordedError(w, "invalid or expired media signature")
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if u, method, _, ok := s.auth.AuthenticateRequest(r); ok && u != nil {
			ctx := context.WithValue(r.Context(), mediaUserIDContextKey, u.ID)
			applog.SetRequestUser(ctx, u.ID, method)
			next(w, r.WithContext(ctx))
			return
		}
		setRecordedError(w, "media unauthorized")
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
	}
}

func (s *Server) isTrustedProxyAddr(addr netip.Addr) bool {
	if s == nil || s.cfg == nil || len(s.cfg.TrustedProxies) == 0 || !addr.IsValid() {
		return false
	}
	unmapped := addr.Unmap()
	for _, prefix := range s.cfg.TrustedProxies {
		if prefix.Contains(unmapped) {
			return true
		}
	}
	return false
}

func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	peerAddr, peerErr := netip.ParseAddr(strings.Trim(host, "[]"))
	if peerErr != nil {
		return host
	}
	peerAddr = peerAddr.Unmap()
	if s == nil || !s.isTrustedProxyAddr(peerAddr) {
		return peerAddr.String()
	}

	// Walk X-Forwarded-For right-to-left, skipping trusted proxies, so spoofed left-hand entries cannot bypass rate limits.
	var hops []string
	for _, rawHdr := range r.Header.Values("X-Forwarded-For") {
		for _, part := range strings.Split(rawHdr, ",") {
			if p := strings.TrimSpace(part); p != "" {
				hops = append(hops, p)
			}
		}
	}
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.Trim(hops[i], "[]"))
		if err != nil {
			// Stop trusting proxy headers once a malformed hop is encountered.
			return peerAddr.String()
		}
		addr = addr.Unmap()
		if !s.isTrustedProxyAddr(addr) {
			return addr.String()
		}
	}

	if len(hops) == 0 {
		if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
			if addr, err := netip.ParseAddr(strings.Trim(realIP, "[]")); err == nil {
				addr = addr.Unmap()
				if !s.isTrustedProxyAddr(addr) {
					return addr.String()
				}
			}
		}
	}
	return peerAddr.String()
}

func (s *Server) allowAuthAttempt(r *http.Request) bool {
	ip := s.clientIP(r)
	now := time.Now()
	cutoff := now.Add(-1 * time.Minute)

	s.rateMu.Lock()
	defer s.rateMu.Unlock()

	for k, times := range s.rateAttempts {
		if len(times) == 0 || times[len(times)-1].Before(cutoff) {
			delete(s.rateAttempts, k)
		}
	}

	list := s.rateAttempts[ip]
	var kept []time.Time
	for _, t := range list {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= 15 {
		s.rateAttempts[ip] = kept
		return false
	}
	s.rateAttempts[ip] = append(kept, now)
	return true
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	pingCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	ver := version.NormalizedVersion()
	if s.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status":  "degraded",
			"app":     "feedweir",
			"version": ver,
			"error":   "database unavailable",
		})
		return
	}
	// VACUUM INTO holds the single SQLite connection; avoid false Docker unhealthy kills during NAS backups.
	if s.store.IsBackupInProgress() {
		writeJSON(w, http.StatusOK, map[string]string{
			"status":      "ok",
			"app":         "feedweir",
			"version":     ver,
			"maintenance": "backup_in_progress",
		})
		return
	}
	if err := s.store.PingContext(pingCtx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status":  "degraded",
			"app":     "feedweir",
			"version": ver,
			"error":   "database unavailable",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "app": "feedweir", "version": ver})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	hasUser, err := s.auth.HasUser(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	user, method, _, ok := s.auth.AuthenticateRequest(r)
	resp := map[string]any{
		"has_user":      hasUser,
		"authenticated": ok,
		"user":          nil,
	}
	if ok && user != nil {
		resp["user"] = user
		resp["auth_method"] = method
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAttempt(r) {
		applog.L("auth").Warn("setup rate limited", "req_id", applog.RequestID(r.Context()), "client_ip", applog.RedactIP(s.clientIP(r)))
		writeErr(w, http.StatusTooManyRequests, "尝试过于频繁，请 1 分钟后再试")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	user, err := s.auth.SetupUser(r.Context(), body.Username, body.Password)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrUserAlreadyExists):
			writeErr(w, http.StatusConflict, "管理员账号已初始化，请由管理员登录后台创建新用户")
		case errors.Is(err, auth.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, "用户名需 2-64 位，密码需 6-72 字节")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	_, token, err := s.auth.Login(r.Context(), body.Username, body.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	s.auth.SetSessionCookie(w, token)
	applog.SetRequestUser(r.Context(), user.ID, auth.AuthMethodCookie)
	applog.L("auth").Info("initial admin initialized", "req_id", applog.RequestID(r.Context()), "user_id", user.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAttempt(r) {
		applog.L("auth").Warn("login rate limited", "req_id", applog.RequestID(r.Context()), "client_ip", applog.RedactIP(s.clientIP(r)))
		writeErr(w, http.StatusTooManyRequests, "登录尝试过于频繁，请 1 分钟后再试")
		return
	}
	var body struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		ClientType string `json:"client_type"`
		ClientName string `json:"client_name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	clientType := strings.ToLower(strings.TrimSpace(body.ClientType))
	if clientType == "" {
		clientType = auth.ClientTypeWeb
	}
	if !auth.IsValidClientType(clientType) {
		writeErr(w, http.StatusBadRequest, "无效的 client_type")
		return
	}
	if isCrossOriginRequest(r) && clientType == auth.ClientTypeWeb {
		writeErr(w, http.StatusForbidden, "cross-origin web cookie login blocked")
		return
	}

	user, token, expiresAt, err := s.auth.LoginWithClient(r.Context(), body.Username, body.Password, clientType, body.ClientName)
	if err != nil {
		if errors.Is(err, auth.ErrUserDisabled) {
			applog.L("auth").Warn("login blocked: user disabled", "req_id", applog.RequestID(r.Context()), "client_type", clientType, "client_ip", applog.RedactIP(s.clientIP(r)))
			writeErr(w, http.StatusForbidden, "该账号已被管理员禁用")
			return
		}
		applog.L("auth").Warn("login failed: invalid credentials", "req_id", applog.RequestID(r.Context()), "client_type", clientType, "client_ip", applog.RedactIP(s.clientIP(r)))
		writeErr(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	authMethod := auth.AuthMethodBearer
	if clientType == auth.ClientTypeWeb {
		authMethod = auth.AuthMethodCookie
	}
	applog.SetRequestUser(r.Context(), user.ID, authMethod)
	applog.L("auth").Info("login succeeded", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "client_type", clientType)
	if clientType == auth.ClientTypeWeb {
		s.auth.SetSessionCookie(w, token)
		writeJSON(w, http.StatusOK, map[string]any{"user": user})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       user,
		"token":      token,
		"expires_at": expiresAt,
	})
}

func isCrossOriginRequest(r *http.Request) bool {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		return true
	}
	if raw := strings.TrimSpace(r.Header.Get("Origin")); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return true
		}
	}
	return false
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if tok, ok := auth.ExtractBearerToken(r); ok {
		if err := s.auth.Logout(r.Context(), tok); err != nil {
			writeErr(w, http.StatusInternalServerError, "注销设备令牌失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	if c, err := r.Cookie(auth.SessionCookieName); err == nil {
		_ = s.auth.Logout(r.Context(), c.Value)
	}
	s.auth.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	method := auth.AuthMethodFromContext(r.Context())
	clientType, clientName := auth.ClientTypeWeb, ""
	if method == auth.AuthMethodBearer {
		ct, cn := s.auth.GetSessionClientMeta(r.Context(), user.ID, auth.SessionTokenHashFromContext(r.Context()))
		if auth.IsValidClientType(ct) && ct != auth.ClientTypeWeb {
			clientType = ct
			clientName = cn
		} else {
			clientType = auth.ClientTypeCLI
		}
	}

	if err := s.auth.ChangePassword(r.Context(), user.ID, body.CurrentPassword, body.NewPassword); err != nil {
		writeErr(w, http.StatusBadRequest, "当前密码错误或新密码不符合要求（6-72字节）")
		return
	}
	if method == auth.AuthMethodBearer {
		_, token, expiresAt, err := s.auth.LoginWithClient(r.Context(), user.Username, body.NewPassword, clientType, clientName)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "密码已更新但签发新会话失败，请重新登录")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "token": token, "expires_at": expiresAt})
		return
	}
	_, token, err := s.auth.Login(r.Context(), user.Username, body.NewPassword)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "密码已更新但签发新会话失败，请重新登录")
		return
	}
	s.auth.SetSessionCookie(w, token)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	list, err := s.auth.ListUserSessions(r.Context(), user.ID, auth.SessionTokenHashFromContext(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": list})
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		ClientType string `json:"client_type"`
		ClientName string `json:"client_name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	info, rawToken, err := s.auth.CreateTokenForUser(r.Context(), user.ID, body.ClientType, body.ClientName)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidInput) {
			writeErr(w, http.StatusBadRequest, "无效的 client_type")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"session": info,
		"token":   rawToken,
	})
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid token id")
		return
	}
	if err := s.auth.RevokeUserSession(r.Context(), user.ID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "token not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSignMedia(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Paths []string `json:"paths"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(body.Paths) == 0 || len(body.Paths) > 100 {
		writeErr(w, http.StatusBadRequest, "paths 数量需在 1~100 之间")
		return
	}
	type signedItem struct {
		Path      string `json:"path"`
		SignedURL string `json:"signed_url"`
		ExpiresAt int64  `json:"expires_at"`
	}
	items := make([]signedItem, 0, len(body.Paths))
	for _, p := range body.Paths {
		if u, uErr := url.Parse(strings.TrimSpace(p)); uErr == nil && u.Scheme == "" && u.Host == "" && strings.HasPrefix(u.Path, "/api/media/asset/") {
			rel := strings.TrimPrefix(u.Path, "/api/media/asset/")
			if db.IsValidAssetRelPath(rel) && !s.store.UserCanAccessAsset(r.Context(), user.ID, rel) {
				applog.L("media").Warn("media sign ownership denied",
					"req_id", applog.RequestID(r.Context()),
					"user_id", user.ID,
				)
				writeErr(w, http.StatusForbidden, "无权访问该媒体资源")
				return
			}
		}
		signed, exp, err := s.media.SignMediaPath(r.Context(), user.ID, p, media.DefaultMediaSignTTL)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		items = append(items, signedItem{
			Path:      p,
			SignedURL: signed,
			ExpiresAt: exp,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func mustUser(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok || u == nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	return u, true
}

// SetClashService registers the built-in Clash/Mihomo lifecycle manager.
func (s *Server) SetClashService(svc *clash.Service) {
	s.clash = svc
}

func (s *Server) effectiveProxy(ctx context.Context) string {
	if s.clash != nil {
		if s.clash.IsDirectOverride() {
			return ""
		}
		if p := strings.TrimSpace(s.clash.ActiveProxyURL()); p != "" {
			return p
		}
	}
	if p := strings.TrimSpace(s.store.GetSetting(ctx, "proxy_url")); p != "" {
		return p
	}
	return s.cfg.ProxyURL
}

func (s *Server) resolveRequestProxy(ctx context.Context, feedUseProxy bool) (initialProxy, fallbackProxy string) {
	fallbackProxy = s.effectiveProxy(ctx)
	if feedUseProxy || (s.clash != nil && s.clash.ShouldRouteAll()) {
		initialProxy = fallbackProxy
	}
	return initialProxy, fallbackProxy
}

func (s *Server) effectiveRenderer(ctx context.Context) (string, string) {
	rURL := strings.TrimSpace(s.store.GetSetting(ctx, "renderer_url"))
	if rURL == "" {
		rURL = s.cfg.RendererURL
	}
	rTok := strings.TrimSpace(s.store.GetSetting(ctx, "renderer_token"))
	if rTok == "" {
		rTok = s.cfg.RendererToken
	}
	return rURL, rTok
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2*1024*1024))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	if status >= 400 {
		setRecordedError(w, msg)
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeServiceErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrConflict):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrUnprocessable):
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func parseIDParam(r *http.Request, name string) (int64, error) {
	return strconv.ParseInt(r.PathValue(name), 10, 64)
}
