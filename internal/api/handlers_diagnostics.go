package api

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/version"
)

func (s *Server) handleAdminDiagnosticsLogs(w http.ResponseWriter, r *http.Request) {
	linesLimit := 300
	if raw := strings.TrimSpace(r.URL.Query().Get("lines")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid lines parameter")
			return
		}
		if parsed > 2000 {
			parsed = 2000
		}
		linesLimit = parsed
	}

	download := r.URL.Query().Get("download") == "1" || strings.EqualFold(r.URL.Query().Get("download"), "true")
	lines, err := applog.ReadTail(linesLimit, 2*1024*1024)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取服务端日志失败: "+applog.RedactError(err))
		return
	}
	if lines == nil {
		lines = []string{}
	}

	if download {
		filename := fmt.Sprintf("feedweir-server-logs-%s.log", time.Now().Format("20060102-150405"))
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
		if len(lines) > 0 {
			_, _ = w.Write([]byte(strings.Join(lines, "\n") + "\n"))
		}
		return
	}

	files, _ := applog.ListFiles()
	if files == nil {
		files = []applog.LogFileInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"level":                applog.CurrentLevel(),
		"format":               applog.CurrentFormat(),
		"logs_dir":             applog.LogsDir(),
		"file_logging_enabled": applog.FileLoggingEnabled(),
		"files":                files,
		"lines":                lines,
		"total_lines":          len(lines),
	})
}

func (s *Server) handleAdminSetLogLevel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Level      string `json:"level"`
		TTLMinutes *int   `json:"ttl_minutes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	normLevel, _, ok := applog.NormalizeLevel(body.Level)
	if !ok || strings.TrimSpace(body.Level) == "" {
		writeErr(w, http.StatusBadRequest, "日志级别仅支持 debug / info / warn / error")
		return
	}
	revertMinutes := 0
	s.logLevelMu.Lock()
	s.logLevelGen++
	gen := s.logLevelGen
	if s.logLevelRevertTimer != nil {
		s.logLevelRevertTimer.Stop()
		s.logLevelRevertTimer = nil
	}
	applog.SetLevel(normLevel)
	if normLevel == "debug" {
		ttl := 30
		if body.TTLMinutes != nil {
			ttl = *body.TTLMinutes
		}
		if ttl < 0 {
			ttl = 30
		}
		if ttl > 1440 {
			ttl = 1440
		}
		if ttl > 0 {
			revertMinutes = ttl
			fallback := "info"
			if s.cfg != nil && s.cfg.LogLevel != "" && s.cfg.LogLevel != "debug" {
				fallback = s.cfg.LogLevel
			}
			s.logLevelRevertTimer = time.AfterFunc(time.Duration(ttl)*time.Minute, func() {
				s.logLevelMu.Lock()
				if s.logLevelGen != gen {
					s.logLevelMu.Unlock()
					return
				}
				s.logLevelRevertTimer = nil
				applog.SetLevel(fallback)
				s.logLevelMu.Unlock()
				applog.L("app").Info("debug log level auto-reverted", "level", fallback)
			})
		}
	}
	s.logLevelMu.Unlock()

	applog.L("app").Info("runtime log level updated",
		"req_id", applog.RequestID(r.Context()),
		"level", normLevel,
		"revert_in_minutes", revertMinutes,
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"level":             normLevel,
		"revert_in_minutes": revertMinutes,
	})
}

func (s *Server) handleAdminDiagnosticsBundle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now().UTC()

	type feedErrorRecord struct {
		ID            int64   `json:"id"`
		Title         string  `json:"title"`
		Host          string  `json:"host"`
		ErrorCount    int     `json:"error_count"`
		LastError     string  `json:"last_error"`
		LastFetchedAt *string `json:"last_fetched_at,omitempty"`
		NextFetchAt   *string `json:"next_fetch_at,omitempty"`
	}
	feedErrors := []feedErrorRecord{}
	rows, err := s.store.DB.QueryContext(ctx, `
		SELECT id, title, feed_url, error_count, last_error, last_fetched_at, next_fetch_at
		FROM feeds
		WHERE unsubscribed_at IS NULL AND `+db.ExcludeVirtualFeedSQL+` AND (error_count > 0 OR last_error != '')
		ORDER BY error_count DESC, id ASC
		LIMIT 200
	`)
	if err == nil {
		for rows.Next() {
			var rec feedErrorRecord
			var rawURL, rawErr string
			var lastFetched, nextFetch *time.Time
			if scanErr := rows.Scan(&rec.ID, &rec.Title, &rawURL, &rec.ErrorCount, &rawErr, &lastFetched, &nextFetch); scanErr != nil {
				continue
			}
			rec.Host = applog.RedactURL(rawURL)
			rec.LastError = applog.RedactString(rawErr)
			if lastFetched != nil {
				sVal := lastFetched.UTC().Format(time.RFC3339)
				rec.LastFetchedAt = &sVal
			}
			if nextFetch != nil {
				sVal := nextFetch.UTC().Format(time.RFC3339)
				rec.NextFetchAt = &sVal
			}
			feedErrors = append(feedErrors, rec)
		}
		rows.Close()
	}

	var totalFeeds int
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE unsubscribed_at IS NULL AND `+db.ExcludeVirtualFeedSQL).Scan(&totalFeeds)

	stats, _ := s.store.GetStorageStats(ctx)
	var clashSummary map[string]any
	if s.clash != nil {
		st := s.clash.GetStatus(ctx)
		clashSummary = map[string]any{
			"enabled":               st.Enabled,
			"running":               st.Running,
			"binary_found":          st.BinaryFound,
			"version":               st.Version,
			"mode":                  st.Mode,
			"route_all":             st.RouteAll,
			"cn_rules_ready":        st.CNRulesReady,
			"active_node":           st.ActiveNode,
			"node_count":            len(st.Nodes),
			"subscription_host":     applog.RedactURL(st.SubscriptionURL),
			"last_updated_at":       st.LastUpdatedAt,
			"last_error":            applog.RedactString(st.LastError),
			"update_interval_hours": st.UpdateIntervalHours,
		}
	}

	files, _ := applog.ListFiles()
	summary := map[string]any{
		"generated_at":         now.Format(time.RFC3339),
		"api_version":          serverAPIVersion,
		"app_version":          version.NormalizedVersion(),
		"commit":               version.Commit,
		"build_time":           version.BuildTime,
		"go_version":           runtime.Version(),
		"os":                   runtime.GOOS,
		"arch":                 runtime.GOARCH,
		"uptime_seconds":       int64(now.Sub(s.startedAt).Seconds()),
		"log_level":            applog.CurrentLevel(),
		"log_format":           applog.CurrentFormat(),
		"file_logging_enabled": applog.FileLoggingEnabled(),
		"log_files":            files,
		"storage_stats":        stats,
		"config": map[string]any{
			"allow_private_feeds": s.cfg.AllowPrivateFeeds,
			"secure_cookie":       s.cfg.SecureCookie,
			"cors_origins_count":  len(s.cfg.CORSOrigins),
			"proxy_configured":    s.effectiveProxy(ctx) != "",
			"renderer_configured": s.cfg.RendererURL != "" || strings.TrimSpace(s.store.GetSetting(ctx, "renderer_url")) != "",
			"sqlite_cache_mb":     s.cfg.SQLiteCacheMB,
			"sqlite_mmap_mb":      s.cfg.SQLiteMmapMB,
			"thumb_cache_mb":      s.cfg.ThumbCacheMB,
			"log_max_size_mb":     s.cfg.LogMaxSizeMB,
			"log_max_files":       s.cfg.LogMaxFiles,
		},
		"feeds_total":        totalFeeds,
		"feeds_with_errors":  len(feedErrors),
		"clash_status":       clashSummary,
	}

	logLines, logErr := applog.ReadTail(5000, 4*1024*1024)
	if logErr != nil {
		logLines = []string{"[error reading server logs: " + applog.RedactError(logErr) + "]"}
	}

	filename := fmt.Sprintf("feedweir-diagnostics-%s.zip", now.Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))

	zw := zip.NewWriter(w)
	defer func() { _ = zw.Close() }()

	if fw, cErr := zw.Create("summary.json"); cErr == nil {
		enc := json.NewEncoder(fw)
		enc.SetIndent("", "  ")
		_ = enc.Encode(summary)
	}
	if fw, cErr := zw.Create("feed_errors.json"); cErr == nil {
		enc := json.NewEncoder(fw)
		enc.SetIndent("", "  ")
		_ = enc.Encode(feedErrors)
	}
	if fw, cErr := zw.Create("server.log"); cErr == nil && len(logLines) > 0 {
		_, _ = fw.Write([]byte(strings.Join(logLines, "\n") + "\n"))
	}
}
