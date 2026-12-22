package api

import (
	"database/sql"
	"errors"
	"io"
	"net/http"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
)

func (s *Server) handleListFeedArchiveRules(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	feedID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	rules, err := s.store.ListFeedArchiveRules(r.Context(), user.ID, feedID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "feed not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
}

func (s *Server) handleCreateFeedArchiveRule(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	feedID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	var body struct {
		Name            string `json:"name"`
		MatchField      string `json:"match_field"`
		MatchType       string `json:"match_type"`
		Pattern         string `json:"pattern"`
		MaxContentChars int    `json:"max_content_chars"`
		MarkRead        *bool  `json:"mark_read"`
		Enabled         *bool  `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	markRead := true
	if body.MarkRead != nil {
		markRead = *body.MarkRead
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}

	created, err := s.store.CreateFeedArchiveRule(r.Context(), user.ID, feedID, db.FeedArchiveRule{
		Name:            body.Name,
		MatchField:      body.MatchField,
		MatchType:       body.MatchType,
		Pattern:         body.Pattern,
		MaxContentChars: body.MaxContentChars,
		MarkRead:        markRead,
		Enabled:         enabled,
	})
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "feed not found")
		case errors.Is(err, db.ErrInvalidArchiveRule), errors.Is(err, db.ErrArchiveRuleLimitExceeded):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	applog.L("feed").Info("feed archive rule created",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"feed_id", feedID,
		"rule_id", created.ID,
		"match_field", created.MatchField,
		"match_type", created.MatchType,
	)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateFeedArchiveRule(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	feedID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	ruleID, err := parseIDParam(r, "ruleId")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid rule id")
		return
	}
	var body struct {
		Name            *string `json:"name"`
		MatchField      *string `json:"match_field"`
		MatchType       *string `json:"match_type"`
		Pattern         *string `json:"pattern"`
		MaxContentChars *int    `json:"max_content_chars"`
		MarkRead        *bool   `json:"mark_read"`
		Enabled         *bool   `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	updated, err := s.store.UpdateFeedArchiveRule(r.Context(), user.ID, feedID, ruleID, db.FeedArchiveRulePatch{
		Name:            body.Name,
		MatchField:      body.MatchField,
		MatchType:       body.MatchType,
		Pattern:         body.Pattern,
		MaxContentChars: body.MaxContentChars,
		MarkRead:        body.MarkRead,
		Enabled:         body.Enabled,
	})
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "archive rule not found")
		case errors.Is(err, db.ErrInvalidArchiveRule):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	applog.L("feed").Info("feed archive rule updated",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"feed_id", feedID,
		"rule_id", updated.ID,
		"enabled", updated.Enabled,
	)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteFeedArchiveRule(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	feedID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	ruleID, err := parseIDParam(r, "ruleId")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid rule id")
		return
	}
	if err := s.store.DeleteFeedArchiveRule(r.Context(), user.ID, feedID, ruleID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "archive rule not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	applog.L("feed").Info("feed archive rule deleted",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"feed_id", feedID,
		"rule_id", ruleID,
	)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePreviewFeedArchiveRules(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	feedID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	var body struct {
		Rule *struct {
			Name            string `json:"name"`
			MatchField      string `json:"match_field"`
			MatchType       string `json:"match_type"`
			Pattern         string `json:"pattern"`
			MaxContentChars int    `json:"max_content_chars"`
			MarkRead        bool   `json:"mark_read"`
		} `json:"rule"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid JSON")
			return
		}
	}
	var draft *db.FeedArchiveRule
	if body.Rule != nil {
		draft = &db.FeedArchiveRule{
			Name:            body.Rule.Name,
			MatchField:      body.Rule.MatchField,
			MatchType:       body.Rule.MatchType,
			Pattern:         body.Rule.Pattern,
			MaxContentChars: body.Rule.MaxContentChars,
			MarkRead:        body.Rule.MarkRead,
			Enabled:         true,
		}
	}
	res, err := s.store.PreviewFeedArchiveRules(r.Context(), user.ID, feedID, draft)
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "feed not found")
		case errors.Is(err, db.ErrInvalidArchiveRule):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleApplyFeedArchiveRules(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	feedID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	archivedCount, err := s.store.ApplyFeedArchiveRules(r.Context(), user.ID, feedID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "feed not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	applog.L("feed").Info("feed archive rules applied to existing entries",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"feed_id", feedID,
		"archived_count", archivedCount,
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"archived_count": archivedCount,
	})
}
