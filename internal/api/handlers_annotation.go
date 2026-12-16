package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/feedweir/feedweir/internal/db"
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
