package api

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/httputil"
)

func (s *Server) handleListIngestRules(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	rules, err := s.store.ListIngestRules(r.Context(), user.ID)
	if err != nil {
		applog.L("api").Error("list ingest rules failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
		writeErr(w, http.StatusInternalServerError, "加载入库规则失败")
		return
	}
	views := make([]db.IngestRuleView, 0, len(rules))
	for _, item := range rules {
		views = append(views, item.ToView())
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": views})
}

func (s *Server) handleCreateIngestRule(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Name            string   `json:"name"`
		ScopeType       string   `json:"scope_type"`
		ScopeID         int64    `json:"scope_id"`
		Priority        int      `json:"priority"`
		MatchField      string   `json:"match_field"`
		MatchType       string   `json:"match_type"`
		Pattern         string   `json:"pattern"`
		ActionDrop      bool     `json:"action_drop"`
		ActionMarkRead  bool     `json:"action_mark_read"`
		ActionArchive   bool     `json:"action_archive"`
		ActionReadLater bool     `json:"action_read_later"`
		ActionPinMedia  bool     `json:"action_pin_media"`
		ActionTags      []string `json:"action_tags"`
		WebhookURL      string   `json:"webhook_url"`
		WebhookFormat   string   `json:"webhook_format"`
		StopOnMatch     bool     `json:"stop_on_match"`
		Enabled         *bool    `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	created, err := s.store.CreateIngestRule(r.Context(), user.ID, db.IngestRule{
		Name:            body.Name,
		ScopeType:       body.ScopeType,
		ScopeID:         body.ScopeID,
		Priority:        body.Priority,
		MatchField:      body.MatchField,
		MatchType:       body.MatchType,
		Pattern:         body.Pattern,
		ActionDrop:      body.ActionDrop,
		ActionMarkRead:  body.ActionMarkRead,
		ActionArchive:   body.ActionArchive,
		ActionReadLater: body.ActionReadLater,
		ActionPinMedia:  body.ActionPinMedia,
		ActionTags:      body.ActionTags,
		WebhookURL:      body.WebhookURL,
		WebhookFormat:   body.WebhookFormat,
		StopOnMatch:     body.StopOnMatch,
		Enabled:         enabled,
	})
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "目标文件夹或订阅源不存在")
		case errors.Is(err, db.ErrInvalidIngestRule), errors.Is(err, db.ErrIngestRuleLimitExceeded):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			applog.L("api").Error("create ingest rule failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
			writeErr(w, http.StatusInternalServerError, "创建入库规则失败")
		}
		return
	}
	applog.L("api").Info("ingest rule created",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"rule_id", created.ID,
		"scope_type", created.ScopeType,
		"match_field", created.MatchField,
		"match_type", created.MatchType,
		"has_webhook", created.WebhookURL != "",
	)
	writeJSON(w, http.StatusCreated, created.ToView())
}

func (s *Server) handleUpdateIngestRule(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	ruleID, err := parseIDParam(r, "id")
	if err != nil || ruleID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid rule id")
		return
	}
	var body struct {
		Name            *string   `json:"name"`
		ScopeType       *string   `json:"scope_type"`
		ScopeID         *int64    `json:"scope_id"`
		Priority        *int      `json:"priority"`
		MatchField      *string   `json:"match_field"`
		MatchType       *string   `json:"match_type"`
		Pattern         *string   `json:"pattern"`
		ActionDrop      *bool     `json:"action_drop"`
		ActionMarkRead  *bool     `json:"action_mark_read"`
		ActionArchive   *bool     `json:"action_archive"`
		ActionReadLater *bool     `json:"action_read_later"`
		ActionPinMedia  *bool     `json:"action_pin_media"`
		ActionTags      *[]string `json:"action_tags"`
		WebhookURL      *string   `json:"webhook_url"`
		ClearWebhook    bool      `json:"clear_webhook"`
		WebhookFormat   *string   `json:"webhook_format"`
		StopOnMatch     *bool     `json:"stop_on_match"`
		Enabled         *bool     `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	updated, err := s.store.UpdateIngestRule(r.Context(), user.ID, ruleID, db.IngestRulePatch{
		Name:            body.Name,
		ScopeType:       body.ScopeType,
		ScopeID:         body.ScopeID,
		Priority:        body.Priority,
		MatchField:      body.MatchField,
		MatchType:       body.MatchType,
		Pattern:         body.Pattern,
		ActionDrop:      body.ActionDrop,
		ActionMarkRead:  body.ActionMarkRead,
		ActionArchive:   body.ActionArchive,
		ActionReadLater: body.ActionReadLater,
		ActionPinMedia:  body.ActionPinMedia,
		ActionTags:      body.ActionTags,
		WebhookURL:      body.WebhookURL,
		ClearWebhook:    body.ClearWebhook,
		WebhookFormat:   body.WebhookFormat,
		StopOnMatch:     body.StopOnMatch,
		Enabled:         body.Enabled,
	})
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "rule or scope target not found")
		case errors.Is(err, db.ErrInvalidIngestRule):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			applog.L("api").Error("update ingest rule failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "rule_id", ruleID, "error", applog.RedactError(err))
			writeErr(w, http.StatusInternalServerError, "更新入库规则失败")
		}
		return
	}
	writeJSON(w, http.StatusOK, updated.ToView())
}

func (s *Server) handleDeleteIngestRule(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	ruleID, err := parseIDParam(r, "id")
	if err != nil || ruleID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid rule id")
		return
	}
	if err := s.store.DeleteIngestRule(r.Context(), user.ID, ruleID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "rule not found")
			return
		}
		applog.L("api").Error("delete ingest rule failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "rule_id", ruleID, "error", applog.RedactError(err))
		writeErr(w, http.StatusInternalServerError, "删除入库规则失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePreviewIngestRule(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		ScopeType  string `json:"scope_type"`
		ScopeID    int64  `json:"scope_id"`
		MatchField string `json:"match_field"`
		MatchType  string `json:"match_type"`
		Pattern    string `json:"pattern"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	res, err := s.store.PreviewIngestRule(r.Context(), user.ID, db.IngestRule{
		ScopeType:  body.ScopeType,
		ScopeID:    body.ScopeID,
		MatchField: body.MatchField,
		MatchType:  body.MatchType,
		Pattern:    body.Pattern,
	})
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "目标文件夹或订阅源不存在")
		case errors.Is(err, db.ErrInvalidIngestRule):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			applog.L("api").Error("preview ingest rule failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
			writeErr(w, http.StatusInternalServerError, "试跑入库规则失败")
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTestIngestRuleWebhook(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	ruleID, err := parseIDParam(r, "id")
	if err != nil || ruleID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid rule id")
		return
	}
	rule, err := s.store.GetIngestRule(r.Context(), user.ID, ruleID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "rule not found")
			return
		}
		applog.L("api").Error("load ingest rule for webhook test failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "rule_id", ruleID, "error", applog.RedactError(err))
		writeErr(w, http.StatusInternalServerError, "读取规则失败")
		return
	}
	if rule.WebhookURL == "" {
		writeErr(w, http.StatusBadRequest, "该规则未配置 Webhook 地址")
		return
	}
	err = s.fetcher.SendWebhook(r.Context(), rule.WebhookURL, rule.WebhookFormat, fetcher.WebhookEntryPayload{
		Event:       "rule.test",
		RuleName:    rule.Name,
		FeedTitle:   "FeedWeir 规则测试",
		EntryID:     0,
		Title:       "这是一条来自讯堰入库规则的 Webhook 测试消息",
		URL:         "https://example.com",
		Summary:     "如果你收到了本条消息，说明该规则的 Webhook 配置可以正常投递。",
		Author:      "FeedWeir",
		PublishedAt: time.Now().UTC(),
	})
	if err != nil {
		applog.L("webhook").Warn("test webhook failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"rule_id", ruleID,
			"target_host", applog.RedactURL(rule.WebhookURL),
			"error", applog.RedactError(err),
		)
		if errors.Is(err, httputil.ErrBlockedHost) {
			writeErr(w, http.StatusBadRequest, "Webhook 地址不被允许（已拦截内网或回环地址）")
			return
		}
		writeErr(w, http.StatusBadGateway, "Webhook 投递失败，请检查地址和接收端状态")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
