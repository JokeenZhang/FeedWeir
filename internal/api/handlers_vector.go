package api

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/vector"
)

func (s *Server) handleGetVectorStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	cfg := s.vector.LoadConfig(r.Context())
	effectiveDims := s.vector.EffectiveDimensions(r.Context(), cfg)
	stats, err := s.store.GetVectorStatsForUser(r.Context(), user.ID, cfg.Model, effectiveDims)
	if err != nil {
		applog.L("vector").Error("get vector stats failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusInternalServerError, "failed to load vector status")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":             cfg.Enabled,
		"configured":          cfg.BaseURL != "" && cfg.Model != "",
		"ready":               cfg.IsReady(),
		"model":               cfg.Model,
		"total_entries":       stats.TotalEntries,
		"indexed_entries":     stats.IndexedEntries,
		"other_model_entries": stats.OtherModelEntries,
		"job":                 s.vector.GetUserJobStatus(user.ID),
	})
}

func (s *Server) handleTriggerVectorReindex(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Limit int  `json:"limit"`
		Force bool `json:"force"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid JSON")
			return
		}
	}
	started, job, err := s.vector.StartUserReindex(r.Context(), user.ID, body.Limit, body.Force)
	if err != nil {
		if errors.Is(err, vector.ErrNotConfigured) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		applog.L("vector").Error("start vector reindex failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusInternalServerError, "failed to start vector reindex")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"started":         started,
		"already_running": !started,
		"job":             job,
	})
}

func (s *Server) handleSemanticSearchEntries(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	results, model, err := s.vector.SearchEntries(r.Context(), user.ID, q, limit)
	if err != nil {
		if errors.Is(err, vector.ErrNotConfigured) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		applog.L("vector").Error("semantic search failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusBadGateway, "语义搜索失败，请检查 Embedding 服务配置与连通性")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"model":   model,
		"total":   len(results),
		"entries": results,
	})
}

func (s *Server) handleSimilarEntries(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil || entryID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 6
	}
	if limit > 20 {
		limit = 20
	}
	results, model, err := s.vector.FindSimilarEntries(r.Context(), user.ID, entryID, limit)
	if err != nil {
		switch {
		case errors.Is(err, vector.ErrNotConfigured):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "entry not found")
		default:
			applog.L("vector").Error("find similar entries failed",
				"req_id", applog.RequestID(r.Context()),
				"user_id", user.ID,
				"entry_id", entryID,
				"error", applog.RedactError(err),
			)
			writeErr(w, http.StatusBadGateway, "加载相似文章失败，请检查 Embedding 服务连通性")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entry_id": entryID,
		"model":    model,
		"entries":  results,
	})
}

func (s *Server) handleAdminTestEmbedding(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		BaseURL     string  `json:"base_url"`
		Model       string  `json:"model"`
		APIKey      *string `json:"api_key"`
		ClearAPIKey bool    `json:"clear_api_key"`
		Dimensions  *int    `json:"dimensions"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid JSON")
			return
		}
	}
	saved := s.vector.LoadConfig(r.Context())
	cfg := vector.Config{
		Enabled: true,
		BaseURL: strings.TrimSpace(body.BaseURL),
		Model:   strings.TrimSpace(body.Model),
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = saved.BaseURL
	}
	if cfg.Model == "" {
		cfg.Model = saved.Model
	}
	switch {
	case body.ClearAPIKey:
		cfg.APIKey = ""
	case body.APIKey != nil:
		cfg.APIKey = strings.TrimSpace(*body.APIKey)
	default:
		// Only reuse the stored API key when testing the same host to prevent cross-host credential leakage.
		if sameURLHost(cfg.BaseURL, saved.BaseURL) {
			cfg.APIKey = saved.APIKey
		}
	}
	if body.Dimensions != nil {
		if *body.Dimensions < 0 || *body.Dimensions > 4096 {
			writeErr(w, http.StatusBadRequest, "dimensions 须为 0~4096 之间的整数")
			return
		}
		cfg.Dimensions = *body.Dimensions
	} else {
		cfg.Dimensions = saved.Dimensions
	}

	res, err := s.vector.TestConnection(r.Context(), cfg)
	if err != nil {
		applog.L("vector").Warn("admin embedding test failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"base_url", applog.RedactURL(cfg.BaseURL),
			"model", cfg.Model,
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusBadGateway, applog.RedactError(err))
		return
	}
	applog.L("vector").Info("admin embedding test succeeded",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"model", res.Model,
		"dimensions", res.Dimensions,
		"latency_ms", res.LatencyMs,
	)
	writeJSON(w, http.StatusOK, res)
}

func sameURLHost(a, b string) bool {
	ua, errA := url.Parse(strings.TrimSpace(a))
	ub, errB := url.Parse(strings.TrimSpace(b))
	if errA != nil || errB != nil || ua == nil || ub == nil {
		return false
	}
	return ua.Host != "" && strings.EqualFold(ua.Host, ub.Host)
}
