package api

import (
	"context"
	"net/http"
	"runtime/debug"
	"strings"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/siyuan"
)

func siyuanTagMatches(ruleList, tagName string) bool {
	trimmedTag := strings.TrimSpace(tagName)
	if trimmedTag == "" {
		return false
	}
	trimmedRule := strings.TrimSpace(ruleList)
	if trimmedRule == "" {
		return false
	}
	if trimmedRule == "*" {
		return true
	}
	for _, part := range strings.FieldsFunc(trimmedRule, func(r rune) bool {
		return r == ',' || r == '，' || r == '\n' || r == '\r'
	}) {
		if strings.EqualFold(strings.TrimSpace(part), trimmedTag) {
			return true
		}
	}
	return false
}

func (s *Server) buildSiYuanConfigView(ctx context.Context, userID int64) (*db.SiYuanConfigView, error) {
	cfg, err := s.store.GetSiYuanConfig(ctx, userID)
	if err != nil {
		return nil, err
	}
	hasTok, err := s.store.HasUserSecret(ctx, userID, db.SecretSiYuanAPIToken)
	if err != nil {
		return nil, err
	}
	synced, failed, err := s.store.GetSiYuanStats(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &db.SiYuanConfigView{
		SiYuanConfig: *cfg,
		HasToken:     hasTok,
		SyncedCount:  synced,
		FailedCount:  failed,
	}, nil
}

func (s *Server) handleGetSiYuanConfig(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	view, err := s.buildSiYuanConfigView(r.Context(), user.ID)
	if err != nil {
		applog.L("api").Error("load siyuan config failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
		writeErr(w, http.StatusInternalServerError, "加载思源笔记同步配置失败")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleUpdateSiYuanConfig(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Enabled            bool   `json:"enabled"`
		BaseURL            string `json:"base_url"`
		APIToken           string `json:"api_token"`
		ClearToken         bool   `json:"clear_token"`
		NotebookID         string `json:"notebook_id"`
		PathPrefix         string `json:"path_prefix"`
		AutoOnReadLater    bool   `json:"auto_on_read_later"`
		AutoOnArchiveMedia bool   `json:"auto_on_archive_media"`
		AutoOnAnnotation   bool   `json:"auto_on_annotation"`
		AutoOnTag          string `json:"auto_on_tag"`
		UploadAssets       bool   `json:"upload_assets"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	prefix, err := siyuan.NormalizePathPrefix(body.PathPrefix)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	baseURL := strings.TrimRight(strings.TrimSpace(body.BaseURL), "/")
	if baseURL != "" {
		if _, vErr := httputil.ValidateURL(baseURL, s.cfg.AllowPrivateFeeds); vErr != nil {
			writeErr(w, http.StatusBadRequest, "思源服务地址无效或被安全策略拦截")
			return
		}
	}
	if strings.ContainsAny(body.APIToken, "\r\n") {
		writeErr(w, http.StatusBadRequest, "API Token 格式非法")
		return
	}

	// Check current token state and validate all prerequisites BEFORE mutating user_secrets.
	existingHasTok, err := s.store.HasUserSecret(r.Context(), user.ID, db.SecretSiYuanAPIToken)
	if err != nil {
		applog.L("api").Error("check siyuan token failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
		writeErr(w, http.StatusInternalServerError, "校验思源 Token 状态失败")
		return
	}
	trimmedTok := strings.TrimSpace(body.APIToken)
	willHaveTok := !body.ClearToken && (trimmedTok != "" || existingHasTok)
	if body.Enabled {
		if baseURL == "" {
			writeErr(w, http.StatusBadRequest, "启用自动同步前请填写思源服务地址")
			return
		}
		if strings.TrimSpace(body.NotebookID) == "" {
			writeErr(w, http.StatusBadRequest, "启用自动同步前请填写或选择目标笔记本")
			return
		}
		if !willHaveTok {
			writeErr(w, http.StatusBadRequest, "启用自动同步前请填写思源 API Token")
			return
		}
	}

	if body.ClearToken {
		if err := s.store.DeleteUserSecret(r.Context(), user.ID, db.SecretSiYuanAPIToken); err != nil {
			applog.L("api").Error("clear siyuan token failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
			writeErr(w, http.StatusInternalServerError, "清除思源 Token 失败")
			return
		}
	} else if trimmedTok != "" {
		if err := s.store.SetUserSecret(r.Context(), user.ID, db.SecretSiYuanAPIToken, trimmedTok); err != nil {
			applog.L("api").Error("save siyuan token failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
			writeErr(w, http.StatusInternalServerError, "保存思源 Token 失败")
			return
		}
	}

	if _, err := s.store.SaveSiYuanConfig(r.Context(), user.ID, db.SiYuanConfig{
		Enabled:            body.Enabled,
		BaseURL:            baseURL,
		NotebookID:         strings.TrimSpace(body.NotebookID),
		PathPrefix:         prefix,
		AutoOnReadLater:    body.AutoOnReadLater,
		AutoOnArchiveMedia: body.AutoOnArchiveMedia,
		AutoOnAnnotation:   body.AutoOnAnnotation,
		AutoOnTag:          strings.TrimSpace(body.AutoOnTag),
		UploadAssets:       body.UploadAssets,
	}); err != nil {
		applog.L("api").Error("save siyuan config failed", "user_id", user.ID, "error", applog.RedactError(err))
		writeErr(w, http.StatusInternalServerError, "保存思源配置失败")
		return
	}

	view, err := s.buildSiYuanConfigView(r.Context(), user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取思源配置失败")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleTestSiYuan(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		BaseURL  string `json:"base_url"`
		APIToken string `json:"api_token"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid JSON")
			return
		}
	}

	cfg, err := s.store.GetSiYuanConfig(r.Context(), user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取思源配置失败")
		return
	}
	baseURL := strings.TrimSpace(body.BaseURL)
	if baseURL == "" {
		baseURL = cfg.BaseURL
	}
	token := strings.TrimSpace(body.APIToken)
	if token == "" {
		token, err = s.store.GetUserSecret(r.Context(), user.ID, db.SecretSiYuanAPIToken)
		if err != nil {
			applog.L("siyuan").Error("load siyuan token failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
			writeErr(w, http.StatusInternalServerError, "读取思源 Token 失败")
			return
		}
	}
	client, err := siyuan.NewClient(baseURL, token, s.cfg.AllowPrivateFeeds)
	if err != nil {
		writeErr(w, http.StatusBadRequest, applog.RedactError(err))
		return
	}
	notebooks, err := client.ListNotebooks(r.Context())
	if err != nil {
		applog.L("siyuan").Warn("siyuan connection test failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"target_host", applog.RedactURL(baseURL),
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusBadGateway, "连接思源笔记失败，请检查地址、网络与 API Token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"notebooks": notebooks,
	})
}

func (s *Server) handleGetSiYuanEntryStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil || entryID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, entryID)
	if err != nil || entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	rec, err := s.store.GetSiYuanSyncEntry(r.Context(), user.ID, entryID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "查询同步状态失败")
		return
	}
	if rec == nil {
		writeJSON(w, http.StatusOK, map[string]any{"synced": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"synced":        rec.SiYuanDocID != "" && rec.LastError == "",
		"siyuan_doc_id": rec.SiYuanDocID,
		"siyuan_path":   rec.SiYuanPath,
		"synced_at":     rec.SyncedAt,
		"last_error":    rec.LastError,
	})
}

func (s *Server) handleSyncSiYuanEntry(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil || entryID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	res, err := siyuan.SyncEntry(r.Context(), s.store, s.cfg.AllowPrivateFeeds, user.ID, entryID, true)
	if err != nil {
		applog.L("siyuan").Warn("manual siyuan sync failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"entry_id", entryID,
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusBadGateway, "同步到思源笔记失败，请检查配置与连接状态")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSyncSiYuanProtected(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	s.siyuanMu.Lock()
	if s.siyuanBatchActive[user.ID] {
		s.siyuanMu.Unlock()
		writeErr(w, http.StatusConflict, "思源批量同步正在进行中，请稍候")
		return
	}
	s.siyuanBatchActive[user.ID] = true
	s.siyuanMu.Unlock()
	defer func() {
		s.siyuanMu.Lock()
		delete(s.siyuanBatchActive, user.ID)
		s.siyuanMu.Unlock()
	}()

	ids, err := s.store.ListUnsyncedProtectedEntryIDs(r.Context(), user.ID, 50)
	if err != nil {
		applog.L("api").Error("list unsynced protected entries failed", "user_id", user.ID, "error", applog.RedactError(err))
		writeErr(w, http.StatusInternalServerError, "查询待同步文章失败")
		return
	}
	synced, unchanged, failed := 0, 0, 0
	for _, eid := range ids {
		if r.Context().Err() != nil {
			break
		}
		res, sErr := siyuan.SyncEntry(r.Context(), s.store, s.cfg.AllowPrivateFeeds, user.ID, eid, false)
		if sErr != nil {
			failed++
			continue
		}
		if res.Status == "unchanged" {
			unchanged++
		} else {
			synced++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":     len(ids),
		"synced":    synced,
		"unchanged": unchanged,
		"failed":    failed,
	})
}

func (s *Server) triggerSiYuanSyncAsync(userID, entryID int64, trigger, tagName string) {
	if userID <= 0 || entryID <= 0 {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer func() {
			if rec := recover(); rec != nil {
				applog.L("siyuan").Error("async siyuan sync panicked",
					"user_id", userID,
					"entry_id", entryID,
					"panic", rec,
					"stack", applog.RedactStack(string(debug.Stack())),
				)
			}
		}()
		ctx := s.baseCtx
		if ctx == nil {
			ctx = context.Background()
		}
		cfg, err := s.store.GetSiYuanConfig(ctx, userID)
		if err != nil {
			applog.L("siyuan").Warn("load siyuan config for async sync failed", "user_id", userID, "entry_id", entryID, "error", applog.RedactError(err))
			return
		}
		if !cfg.Enabled || strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.NotebookID) == "" {
			return
		}
		matched := false
		switch trigger {
		case "read_later":
			matched = cfg.AutoOnReadLater
		case "archive_media":
			matched = cfg.AutoOnArchiveMedia
		case "annotation":
			matched = cfg.AutoOnAnnotation
		case "tag":
			matched = siyuanTagMatches(cfg.AutoOnTag, tagName)
		}
		if !matched {
			return
		}
		hasTok, err := s.store.HasUserSecret(ctx, userID, db.SecretSiYuanAPIToken)
		if err != nil {
			applog.L("siyuan").Warn("check siyuan token for async sync failed", "user_id", userID, "entry_id", entryID, "error", applog.RedactError(err))
			return
		}
		if !hasTok {
			return
		}
		// Use a dedicated semaphore so slow/unreachable SiYuan instances never starve media archiving.
		select {
		case s.siyuanSem <- struct{}{}:
			defer func() { <-s.siyuanSem }()
		case <-ctx.Done():
			return
		}
		if _, sErr := siyuan.SyncEntry(ctx, s.store, s.cfg.AllowPrivateFeeds, userID, entryID, false); sErr != nil {
			applog.L("siyuan").Warn("async siyuan sync finished with error",
				"user_id", userID,
				"entry_id", entryID,
				"trigger", trigger,
				"error", applog.RedactError(sErr),
			)
		}
	}()
}
