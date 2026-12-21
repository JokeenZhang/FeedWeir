package api

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
)

func (s *Server) handleListEntryLinks(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil || entryID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	res, err := s.store.ListEntryLinks(r.Context(), user.ID, entryID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "entry not found")
			return
		}
		applog.L("links").Error("list entry links failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"entry_id", entryID,
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusInternalServerError, "failed to load entry links")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCreateEntryLink(w http.ResponseWriter, r *http.Request) {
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
		TargetEntryID int64  `json:"target_entry_id"`
		Note          string `json:"note"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	created, err := s.store.CreateManualEntryLink(r.Context(), user.ID, entryID, body.TargetEntryID, body.Note)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrInvalidEntryLink):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "entry not found")
		default:
			applog.L("links").Error("create manual entry link failed",
				"req_id", applog.RequestID(r.Context()),
				"user_id", user.ID,
				"source_entry_id", entryID,
				"target_entry_id", body.TargetEntryID,
				"error", applog.RedactError(err),
			)
			writeErr(w, http.StatusInternalServerError, "failed to save entry link")
		}
		return
	}
	applog.L("links").Info("manual entry link saved",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"source_entry_id", entryID,
		"target_entry_id", body.TargetEntryID,
		"link_id", created.ID,
	)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleDeleteEntryLink(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil || entryID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	linkID, err := parseIDParam(r, "linkId")
	if err != nil || linkID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid link id")
		return
	}
	if err := s.store.DeleteManualEntryLink(r.Context(), user.ID, entryID, linkID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "link not found")
			return
		}
		applog.L("links").Error("delete manual entry link failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"source_entry_id", entryID,
			"link_id", linkID,
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusInternalServerError, "failed to delete entry link")
		return
	}
	applog.L("links").Info("manual entry link deleted",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"source_entry_id", entryID,
		"link_id", linkID,
	)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
