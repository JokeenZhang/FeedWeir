package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
)

const (
	maxExportAnnotations = 2000
	exportAnnotBatchSize = 200
)

func (s *Server) handleListUserAnnotations(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	items, total, err := s.store.ListUserAnnotations(r.Context(), user.ID, q.Get("q"), limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"annotations": items,
		"total":       total,
	})
}

func (s *Server) handleExportAnnotations(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format != "" && format != "markdown" {
		writeErr(w, http.StatusBadRequest, "unsupported format")
		return
	}
	rawQuery := strings.TrimSpace(q.Get("q"))
	ctx := r.Context()

	// Snapshot up to maxExportAnnotations+1 IDs in one short query to avoid OFFSET drift and long DB locks.
	ids, err := s.store.ListUserAnnotationIDsForExport(ctx, user.ID, rawQuery, maxExportAnnotations+1)
	if err != nil {
		applog.L("api").Error("export annotations snapshot failed",
			"req_id", applog.RequestID(ctx),
			"user_id", user.ID,
			"has_query", rawQuery != "",
			"query_len", len([]rune(rawQuery)),
			"err", err,
		)
		writeErr(w, http.StatusInternalServerError, "failed to export annotations")
		return
	}

	truncated := len(ids) > maxExportAnnotations
	if truncated {
		ids = ids[:maxExportAnnotations]
	}

	collected := make([]db.EntryAnnotationItem, 0, len(ids))
	for start := 0; start < len(ids); start += exportAnnotBatchSize {
		end := start + exportAnnotBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		batch, bErr := s.store.GetUserAnnotationsByIDs(ctx, user.ID, ids[start:end])
		if bErr != nil {
			applog.L("api").Error("export annotations batch load failed",
				"req_id", applog.RequestID(ctx),
				"user_id", user.ID,
				"has_query", rawQuery != "",
				"query_len", len([]rune(rawQuery)),
				"err", bErr,
			)
			writeErr(w, http.StatusInternalServerError, "failed to export annotations")
			return
		}
		collected = append(collected, batch...)
	}

	md := exporter.RenderAnnotationsDigestMarkdown(collected, rawQuery, truncated, maxExportAnnotations)
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", exporter.FormatAttachmentDisposition("feedweir-highlights.md", "feedweir-highlights.md"))
	if truncated {
		w.Header().Set("X-Export-Truncated", "true")
	}
	applog.L("api").Info("annotations markdown exported",
		"req_id", applog.RequestID(ctx),
		"user_id", user.ID,
		"has_query", rawQuery != "",
		"query_len", len([]rune(rawQuery)),
		"exported_count", len(collected),
		"truncated", truncated,
	)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(md))
}

func (s *Server) handleListEntryAnnotations(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil || entryID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	items, err := s.store.ListEntryAnnotations(r.Context(), user.ID, entryID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "entry not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"annotations": items})
}

func (s *Server) handleCreateEntryAnnotation(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil || entryID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	var body struct {
		ViewMode      string `json:"view_mode"`
		QuoteText     string `json:"quote_text"`
		PrefixContext string `json:"prefix_context"`
		SuffixContext string `json:"suffix_context"`
		Color         string `json:"color"`
		Note          string `json:"note"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	created, err := s.store.CreateEntryAnnotation(r.Context(), user.ID, entryID, db.EntryAnnotation{
		ViewMode:      body.ViewMode,
		QuoteText:     body.QuoteText,
		PrefixContext: body.PrefixContext,
		SuffixContext: body.SuffixContext,
		Color:         body.Color,
		Note:          body.Note,
	})
	if err != nil {
		switch {
		case errors.Is(err, db.ErrInvalidAnnotation):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "entry not found")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.triggerSiYuanSyncAsync(user.ID, entryID, "annotation", "")
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateAnnotation(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid annotation id")
		return
	}
	var body struct {
		Color *string `json:"color"`
		Note  *string `json:"note"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.Color == nil && body.Note == nil {
		writeErr(w, http.StatusBadRequest, "color or note is required")
		return
	}
	updated, err := s.store.UpdateEntryAnnotation(r.Context(), user.ID, id, body.Color, body.Note)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrInvalidAnnotation):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "annotation not found")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.triggerSiYuanSyncAsync(user.ID, updated.EntryID, "annotation", "")
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteAnnotation(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid annotation id")
		return
	}
	if err := s.store.DeleteEntryAnnotation(r.Context(), user.ID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "annotation not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleCreateAnnotationComment(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	annID, err := parseIDParam(r, "id")
	if err != nil || annID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid annotation id")
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	updated, err := s.store.CreateAnnotationComment(r.Context(), user.ID, annID, body.Content)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrInvalidAnnotation):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "annotation not found")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.triggerSiYuanSyncAsync(user.ID, updated.EntryID, "annotation", "")
	writeJSON(w, http.StatusCreated, updated)
}

func (s *Server) handleUpdateAnnotationComment(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	annID, err := parseIDParam(r, "id")
	if err != nil || annID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid annotation id")
		return
	}
	commentID, err := parseIDParam(r, "commentId")
	if err != nil || commentID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid comment id")
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	updated, err := s.store.UpdateAnnotationComment(r.Context(), user.ID, annID, commentID, body.Content)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrInvalidAnnotation):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "comment not found")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.triggerSiYuanSyncAsync(user.ID, updated.EntryID, "annotation", "")
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteAnnotationComment(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	annID, err := parseIDParam(r, "id")
	if err != nil || annID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid annotation id")
		return
	}
	commentID, err := parseIDParam(r, "commentId")
	if err != nil || commentID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid comment id")
		return
	}
	updated, err := s.store.DeleteAnnotationComment(r.Context(), user.ID, annID, commentID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "comment not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.triggerSiYuanSyncAsync(user.ID, updated.EntryID, "annotation", "")
	writeJSON(w, http.StatusOK, updated)
}
