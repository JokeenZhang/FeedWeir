package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/readability"
)

func (s *Server) handleListEntries(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	scope := q.Get("scope")
	if scope == "" {
		scope = "all"
	}
	targetID, _ := strconv.ParseInt(q.Get("target_id"), 10, 64)
	onlyUnread := q.Get("only_unread") == "true" || q.Get("only_unread") == "1"
	includeArchived := q.Get("include_archived") == "true" || q.Get("include_archived") == "1"
	archivedOnly := q.Get("archived_only") == "true" || q.Get("archived_only") == "1"
	sortAsc := q.Get("sort_asc") == "true" || q.Get("sort_asc") == "1"
	omitContent := q.Get("omit_content") == "true" || q.Get("omit_content") == "1"
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	var since *time.Time
	if rawSince := strings.TrimSpace(q.Get("since")); rawSince != "" {
		parsedSince, pErr := time.Parse(time.RFC3339, rawSince)
		if pErr != nil {
			writeErr(w, http.StatusBadRequest, "invalid since timestamp")
			return
		}
		sinceUTC := parsedSince.UTC()
		since = &sinceUTC
	}

	entries, total, err := s.store.ListEntries(r.Context(), db.EntryFilter{
		UserID:          user.ID,
		Scope:           scope,
		TargetID:        targetID,
		OnlyUnread:      onlyUnread,
		IncludeArchived: includeArchived,
		ArchivedOnly:    archivedOnly,
		SortAsc:         sortAsc,
		OmitContent:     omitContent,
		Since:           since,
		Query:           q.Get("q"),
		Limit:           limit,
		Offset:          offset,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entries == nil {
		entries = []db.Entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"total":   total,
	})
}

func (s *Server) resolveEntryIDParam(r *http.Request, userID int64) (int64, int, string) {
	rawID := strings.TrimSpace(r.PathValue("id"))
	// Cross-type feed public_id must return 404 per client-api-compatibility contract §5.
	if db.IsPublicIDFormat(db.PublicIDKindFeed, rawID) {
		return 0, http.StatusNotFound, "entry not found"
	}
	if db.IsPublicIDFormat(db.PublicIDKindEntry, rawID) {
		decoded, decOK := s.store.DecodeEntryPublicID(r.Context(), userID, rawID)
		if !decOK {
			return 0, http.StatusNotFound, "entry not found"
		}
		return decoded, 0, ""
	}
	parsed, err := parseIDParam(r, "id")
	if err != nil || parsed <= 0 {
		return 0, http.StatusBadRequest, "invalid entry id"
	}
	return parsed, 0, ""
}

func (s *Server) handleGetEntry(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, errStatus, errMsg := s.resolveEntryIDParam(r, user.ID)
	if errStatus != 0 {
		writeErr(w, errStatus, errMsg)
		return
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleExportEntryMarkdown(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, errStatus, errMsg := s.resolveEntryIDParam(r, user.ID)
	if errStatus != 0 {
		writeErr(w, errStatus, errMsg)
		return
	}
	q := r.URL.Query()
	rawMode := strings.ToLower(strings.TrimSpace(q.Get("mode")))
	var renderMode exporter.MarkdownRenderMode
	switch rawMode {
	case "", "full":
		renderMode = exporter.MarkdownModeFull
	case "highlights":
		renderMode = exporter.MarkdownModeHighlights
	default:
		writeErr(w, http.StatusBadRequest, "invalid mode")
		return
	}
	rawDownload := strings.ToLower(strings.TrimSpace(q.Get("download")))
	isDownload := rawDownload == "1" || rawDownload == "true"

	ctx := r.Context()
	entry, err := s.store.GetEntryForUser(ctx, user.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	anns, err := s.store.ListEntryAnnotations(ctx, user.ID, id)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		anns = nil
	}

	md := exporter.RenderEntryMarkdown(*entry, anns, exporter.MarkdownOptions{
		AssetMode: exporter.AssetModePortableStrip,
		Mode:      renderMode,
		UseUTC:    true,
	})
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if isDownload {
		asciiFallback := fmt.Sprintf("feedweir-entry-%d.md", id)
		if renderMode == exporter.MarkdownModeHighlights {
			asciiFallback = fmt.Sprintf("feedweir-entry-%d-highlights.md", id)
		}
		w.Header().Set("Content-Disposition", exporter.FormatAttachmentDisposition(asciiFallback, entry.Title))
	}
	applog.L("api").Info("entry markdown exported",
		"req_id", applog.RequestID(ctx),
		"user_id", user.ID,
		"entry_id", id,
		"mode", string(renderMode),
		"download", isDownload,
		"bytes", len(md),
	)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(md))
}

func (s *Server) handleUpdateEntry(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	var body struct {
		IsRead      *bool `json:"is_read"`
		IsReadLater *bool `json:"is_read_later"`
		IsArchived  *bool `json:"is_archived"`
		Opened      *bool `json:"opened"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	existing, err := s.store.GetEntryForUser(r.Context(), user.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}

	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	changed := false
	now := time.Now().UTC()
	if body.IsRead != nil {
		if _, err := tx.ExecContext(r.Context(), `UPDATE entries SET is_read = ?, read_updated_at = ? WHERE id = ? AND user_id = ?`, boolToInt(*body.IsRead), now, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		changed = true
	}
	if body.IsReadLater != nil {
		if _, err := tx.ExecContext(r.Context(), `UPDATE entries SET is_read_later = ?, read_later_updated_at = ? WHERE id = ? AND user_id = ?`, boolToInt(*body.IsReadLater), now, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		changed = true
	}
	if body.IsArchived != nil {
		if *body.IsArchived {
			if _, err := tx.ExecContext(r.Context(), `UPDATE entries SET archived_at = COALESCE(archived_at, CURRENT_TIMESTAMP) WHERE id = ? AND user_id = ?`, id, user.ID); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		} else {
			if _, err := tx.ExecContext(r.Context(), `UPDATE entries SET archived_at = NULL WHERE id = ? AND user_id = ?`, id, user.ID); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		changed = true
	}
	// Record opened_at/last_opened_at without bumping sync_seq so HarmonyOS incremental sync stays quiet.
	if body.Opened != nil && *body.Opened {
		if _, err := tx.ExecContext(r.Context(), `UPDATE entries SET opened_at = COALESCE(opened_at, ?), last_opened_at = ? WHERE id = ? AND user_id = ?`, now, now, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if changed {
		if _, err := db.TouchEntriesSyncSeqTx(r.Context(), tx, []int64{id}); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if body.IsReadLater != nil && *body.IsReadLater && s.store.GetSetting(r.Context(), "archive_media_on_save") == "true" {
		s.triggerArchiveMediaAsync(id, false)
	}
	if body.IsReadLater != nil && *body.IsReadLater {
		s.triggerSiYuanSyncAsync(user.ID, id, "read_later", "")
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, id)
	if err != nil || entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

const (
	maxMarkReadUndoIDs = 2000
	markReadChunkSize  = 500
)

type markReadOptions struct {
	Before          *time.Time
	PublishedBefore *time.Time
	Since           *time.Time
	Query           string
	// Non-nil only for offline sync/mutations mark_scope_read; nil writes max(nowUTC, existing+1s).
	WriteReadUpdatedAt *time.Time
	CollectUndoIDs     bool
}

type markReadResult struct {
	LastSeq        int64
	MarkedCount    int
	MarkedEntryIDs []int64
	MaxWrittenTS   time.Time
}

type readTargetRow struct {
	id            int64
	readUpdatedAt sql.NullTime
}

func nextMonotonicReadUpdatedAt(nowUTC time.Time, existing sql.NullTime) time.Time {
	if existing.Valid && !existing.Time.UTC().Before(nowUTC) {
		return existing.Time.UTC().Add(time.Second)
	}
	return nowUTC
}

func isValidMarkReadScope(scope string) bool {
	switch scope {
	case "", "all", "today", "pinned", "archived", "read_later", "feed", "folder", "tag", "history":
		return true
	default:
		return false
	}
}

func scopeRequiresTargetID(scope string) bool {
	return scope == "feed" || scope == "folder" || scope == "tag"
}

func parseStrictRFC3339UTC(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return parsed.UTC(), nil
	}
	parsed, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return time.Time{}, err
	}
	return parsed.UTC(), nil
}

func dedupePositiveIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func queryEntriesForReadToggleTx(ctx context.Context, tx *sql.Tx, userID int64, currentIsRead int, ids []int64) ([]readTargetRow, error) {
	var targets []readTargetRow
	for start := 0; start < len(ids); start += markReadChunkSize {
		end := start + markReadChunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+2)
		args = append(args, userID, currentIsRead)
		for i, id := range chunk {
			placeholders[i] = "?"
			args = append(args, id)
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT id, read_updated_at FROM entries WHERE user_id = ? AND is_read = ? AND id IN (`+strings.Join(placeholders, ",")+`)`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var t readTargetRow
			if err := rows.Scan(&t.id, &t.readUpdatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			targets = append(targets, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

func (s *Server) markReadTx(ctx context.Context, tx *sql.Tx, userID int64, entryIDs []int64, scope string, targetID int64, opts markReadOptions) (markReadResult, error) {
	var targets []readTargetRow
	nowUTC := time.Now().UTC()
	if len(entryIDs) > 0 {
		deduped := dedupePositiveIDs(entryIDs)
		if len(deduped) == 0 {
			return markReadResult{MaxWrittenTS: nowUTC}, nil
		}
		var err error
		targets, err = queryEntriesForReadToggleTx(ctx, tx, userID, 0, deduped)
		if err != nil {
			return markReadResult{}, err
		}
	} else {
		var fromSQL string
		var where []string
		var args []any
		switch scope {
		case "all", "":
			fromSQL = `FROM entries e LEFT JOIN feeds f ON f.id = e.feed_id`
			where = []string{"e.user_id = ?", "e.is_read = 0", "e.archived_at IS NULL", "(f.id IS NULL OR f.archived_at IS NULL)"}
			args = []any{userID}
		case "today":
			fromSQL = `FROM entries e LEFT JOIN feeds f ON f.id = e.feed_id`
			cutoff := nowUTC.Add(-24 * time.Hour)
			if opts.Since != nil {
				cutoff = opts.Since.UTC()
			}
			where = []string{
				"e.user_id = ?",
				"e.is_read = 0",
				"e.archived_at IS NULL",
				"(f.id IS NULL OR f.archived_at IS NULL)",
				"replace(substr(e.published_at, 1, 19), 'T', ' ') >= ?",
			}
			args = []any{userID, cutoff.Format("2006-01-02 15:04:05")}
		case "pinned":
			fromSQL = `FROM entries e JOIN feeds f ON f.id = e.feed_id`
			where = []string{"e.user_id = ?", "e.is_read = 0", "e.archived_at IS NULL", "f.is_pinned = 1", "f.unsubscribed_at IS NULL", "f.archived_at IS NULL"}
			args = []any{userID}
		case "archived":
			fromSQL = `FROM entries e JOIN feeds f ON f.id = e.feed_id`
			where = []string{"e.user_id = ?", "e.is_read = 0", "e.archived_at IS NULL", "f.archived_at IS NOT NULL", "f.unsubscribed_at IS NULL"}
			args = []any{userID}
		case "read_later":
			fromSQL = `FROM entries e`
			where = []string{"e.user_id = ?", "e.is_read_later = 1", "e.is_read = 0"}
			args = []any{userID}
		case "feed":
			fromSQL = `FROM entries e`
			where = []string{"e.user_id = ?", "e.feed_id = ?", "e.is_read = 0", "e.archived_at IS NULL"}
			args = []any{userID, targetID}
		case "folder":
			fromSQL = `FROM entries e`
			where = []string{"e.user_id = ?", "e.is_read = 0", "e.archived_at IS NULL", "e.feed_id IN (SELECT id FROM feeds WHERE user_id = ? AND folder_id = ? AND unsubscribed_at IS NULL AND archived_at IS NULL)"}
			args = []any{userID, userID, targetID}
		case "tag":
			fromSQL = `FROM entries e`
			where = []string{"e.user_id = ?", "e.is_read = 0", "e.id IN (SELECT et.entry_id FROM entry_tags et JOIN tags t ON t.id = et.tag_id WHERE et.tag_id = ? AND t.user_id = ?)"}
			args = []any{userID, targetID, userID}
		case "history":
			fromSQL = `FROM entries e`
			where = []string{"e.user_id = ?", "e.is_read = 0", "(e.last_opened_at IS NOT NULL OR e.opened_at IS NOT NULL)"}
			args = []any{userID}
		default:
			return markReadResult{MaxWrittenTS: nowUTC}, nil
		}
		if opts.PublishedBefore != nil {
			pubCutoff := opts.PublishedBefore.UTC().Format("2006-01-02 15:04:05")
			where = append(where, "replace(substr(e.published_at, 1, 19), 'T', ' ') <= ?")
			args = append(args, pubCutoff)
		}
		if opts.Before != nil {
			cutoffStr := opts.Before.UTC().Format("2006-01-02 15:04:05")
			// Normalize both SQLite DEFAULT CURRENT_TIMESTAMP ("YYYY-MM-DD HH:MM:SS") and RFC3339 ('T' separator) timestamps.
			where = append(
				where,
				"replace(substr(COALESCE(e.created_at, e.published_at), 1, 19), 'T', ' ') <= ?",
				"(e.read_updated_at IS NULL OR replace(substr(e.read_updated_at, 1, 19), 'T', ' ') <= ?)",
			)
			args = append(args, cutoffStr, cutoffStr)
		}
		if q := strings.TrimSpace(opts.Query); q != "" {
			searchClause, searchArgs := db.BuildEntrySearchWhereClause(q)
			if searchClause == "" {
				// Non-empty query yielded no searchable tokens (e.g. quotes only): match nothing instead of marking entire scope read.
				return markReadResult{MaxWrittenTS: nowUTC}, nil
			}
			where = append(where, searchClause)
			args = append(args, searchArgs...)
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT e.id, e.read_updated_at `+fromSQL+` WHERE `+strings.Join(where, " AND "),
			args...,
		)
		if err != nil {
			return markReadResult{}, err
		}
		for rows.Next() {
			var t readTargetRow
			if err := rows.Scan(&t.id, &t.readUpdatedAt); err != nil {
				rows.Close()
				return markReadResult{}, err
			}
			targets = append(targets, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return markReadResult{}, err
		}
	}

	res := markReadResult{
		MarkedCount:  len(targets),
		MaxWrittenTS: nowUTC,
	}
	if len(targets) == 0 {
		return res, nil
	}

	firstSeq, err := db.NextSyncSeqTx(ctx, tx, int64(len(targets)))
	if err != nil {
		return markReadResult{}, err
	}
	stmt, err := tx.PrepareContext(ctx, `UPDATE entries SET is_read = 1, read_updated_at = ?, sync_seq = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`)
	if err != nil {
		return markReadResult{}, err
	}
	defer stmt.Close()

	collectIDs := opts.CollectUndoIDs && len(targets) <= maxMarkReadUndoIDs
	if collectIDs {
		res.MarkedEntryIDs = make([]int64, 0, len(targets))
	}
	var lastSeq int64
	for i, target := range targets {
		seq := firstSeq + int64(i)
		updatedTS := nextMonotonicReadUpdatedAt(nowUTC, target.readUpdatedAt)
		if opts.WriteReadUpdatedAt != nil {
			updatedTS = opts.WriteReadUpdatedAt.UTC()
		}
		if _, err := stmt.ExecContext(ctx, updatedTS, seq, target.id, userID); err != nil {
			return markReadResult{}, err
		}
		if updatedTS.After(res.MaxWrittenTS) {
			res.MaxWrittenTS = updatedTS
		}
		if collectIDs {
			res.MarkedEntryIDs = append(res.MarkedEntryIDs, target.id)
		}
		lastSeq = seq
	}
	res.LastSeq = lastSeq
	return res, nil
}

func (s *Server) handleMarkRead(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		EntryIDs        []int64 `json:"entry_ids"`
		Scope           string  `json:"scope"`
		TargetID        int64   `json:"target_id"`
		Before          string  `json:"before"`
		PublishedBefore string  `json:"published_before"`
		Since           string  `json:"since"`
		Query           string  `json:"q"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	nowUTC := time.Now().UTC()
	var opts markReadOptions
	opts.Query = body.Query
	opts.CollectUndoIDs = true

	if rawBefore := strings.TrimSpace(body.Before); rawBefore != "" {
		clamped, err := parseClampedRFC3339(rawBefore, nowUTC)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid before timestamp")
			return
		}
		opts.Before = &clamped
	}
	rawPubBefore := strings.TrimSpace(body.PublishedBefore)
	rawSince := strings.TrimSpace(body.Since)
	if rawPubBefore != "" {
		if len(body.EntryIDs) > 0 {
			writeErr(w, http.StatusBadRequest, "published_before cannot be combined with entry_ids")
			return
		}
		if body.Scope == "today" || rawSince != "" {
			writeErr(w, http.StatusBadRequest, "published_before cannot be combined with today scope or since")
			return
		}
		parsedPubBefore, err := parseStrictRFC3339UTC(rawPubBefore)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid published_before timestamp")
			return
		}
		if parsedPubBefore.After(nowUTC.Add(5 * time.Minute)) {
			writeErr(w, http.StatusBadRequest, "published_before cannot be in the far future")
			return
		}
		opts.PublishedBefore = &parsedPubBefore
	}
	if rawSince != "" {
		parsedSince, err := parseStrictRFC3339UTC(rawSince)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid since timestamp")
			return
		}
		opts.Since = &parsedSince
	}
	// Validate scope and target_id only for scope-based requests to preserve legacy entry_ids calls.
	if len(body.EntryIDs) == 0 {
		if !isValidMarkReadScope(body.Scope) {
			writeErr(w, http.StatusBadRequest, "invalid scope")
			return
		}
		if scopeRequiresTargetID(body.Scope) && body.TargetID <= 0 {
			writeErr(w, http.StatusBadRequest, "target_id is required for scope")
			return
		}
	}

	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	res, err := s.markReadTx(r.Context(), tx, user.ID, body.EntryIDs, body.Scope, body.TargetID, opts)
	if err != nil {
		applog.L("api").Error("mark read transaction failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"scope", body.Scope,
			"target_id", body.TargetID,
			"has_published_before", opts.PublishedBefore != nil,
			"has_query", strings.TrimSpace(opts.Query) != "",
			"err", err,
		)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	undoable := res.MarkedCount > 0 && res.MarkedCount <= maxMarkReadUndoIDs
	serverTime := res.MaxWrittenTS
	if serverTime.IsZero() {
		serverTime = nowUTC
	}
	applog.L("api").Info("entries marked read",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"scope", body.Scope,
		"target_id", body.TargetID,
		"has_published_before", opts.PublishedBefore != nil,
		"has_query", strings.TrimSpace(opts.Query) != "",
		"marked_count", res.MarkedCount,
		"undoable", undoable,
	)

	resp := map[string]any{
		"ok":           true,
		"marked_count": res.MarkedCount,
		"undoable":     undoable,
		"server_time":  serverTime.UTC().Format(time.RFC3339Nano),
	}
	if undoable {
		resp["marked_entry_ids"] = res.MarkedEntryIDs
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleMarkUnread(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		EntryIDs []int64 `json:"entry_ids"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(body.EntryIDs) == 0 || len(body.EntryIDs) > maxMarkReadUndoIDs {
		writeErr(w, http.StatusBadRequest, "entry_ids length must be between 1 and 2000")
		return
	}
	seen := make(map[int64]struct{}, len(body.EntryIDs))
	deduped := make([]int64, 0, len(body.EntryIDs))
	for _, id := range body.EntryIDs {
		if id <= 0 {
			writeErr(w, http.StatusBadRequest, "entry_ids must contain only positive integers")
			return
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		deduped = append(deduped, id)
	}

	nowUTC := time.Now().UTC()
	ctx := r.Context()
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	targets, err := queryEntriesForReadToggleTx(ctx, tx, user.ID, 1, deduped)
	if err != nil {
		applog.L("api").Error("mark unread query failed",
			"req_id", applog.RequestID(ctx),
			"user_id", user.ID,
			"requested_count", len(deduped),
			"err", err,
		)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	maxWrittenTS := nowUTC
	if len(targets) > 0 {
		firstSeq, err := db.NextSyncSeqTx(ctx, tx, int64(len(targets)))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		stmt, err := tx.PrepareContext(ctx, `UPDATE entries SET is_read = 0, read_updated_at = ?, sync_seq = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		defer stmt.Close()

		for i, target := range targets {
			seq := firstSeq + int64(i)
			updatedTS := nextMonotonicReadUpdatedAt(nowUTC, target.readUpdatedAt)
			if _, err := stmt.ExecContext(ctx, updatedTS, seq, target.id, user.ID); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if updatedTS.After(maxWrittenTS) {
				maxWrittenTS = updatedTS
			}
		}
	}

	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	applog.L("api").Info("entries marked unread",
		"req_id", applog.RequestID(ctx),
		"user_id", user.ID,
		"requested_count", len(deduped),
		"restored_count", len(targets),
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"restored_count": len(targets),
		"server_time":    maxWrittenTS.UTC().Format(time.RFC3339Nano),
	})
}

func (s *Server) handleFetchFulltext(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, id)
	if err != nil || entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	force := r.URL.Query().Get("force") == "true"
	if entry.HasFulltext && strings.TrimSpace(entry.FulltextHTML) != "" && !force {
		writeJSON(w, http.StatusOK, entry)
		return
	}
	if strings.TrimSpace(entry.URL) == "" {
		writeErr(w, http.StatusBadRequest, "该文章没有原文链接")
		return
	}
	if isNonArticleSearchURL(entry.URL) {
		if len([]rune(readability.ExtractPlainText(entry.ContentHTML))) >= 120 {
			writeErr(w, http.StatusUnprocessableEntity, "当前订阅源已包含完整正文，原文链接为搜狗搜索页无需抓取")
		} else {
			writeErr(w, http.StatusUnprocessableEntity, "原文链接为搜索跳转页，无法直接抓取网页全文，请切换至「网页」模式查看")
		}
		return
	}

	var useProxy int
	var scraperSelector, customUA, customCookie, feedURL, siteURL string
	if entry.FeedID > 0 {
		_ = s.store.DB.QueryRowContext(r.Context(), `
			SELECT use_proxy, scraper_selector, user_agent, request_cookie, feed_url, site_url
			FROM feeds WHERE id = ? AND user_id = ?
		`, entry.FeedID, user.ID).Scan(&useProxy, &scraperSelector, &customUA, &customCookie, &feedURL, &siteURL)
	}
	proxyURL, fallbackProxy := s.resolveRequestProxy(r.Context(), useProxy != 0)
	opts := readability.FetchOptions{
		ProxyURL:           proxyURL,
		AllowPrivate:       s.cfg.AllowPrivateFeeds,
		UserAgent:          customUA,
		Cookie:             customCookie,
		AllowedCookieHosts: fetcher.BuildAllowedCookieHosts(feedURL, siteURL),
		ScraperSelector:    scraperSelector,
	}

	res, err := readability.FetchAndExtractWithOptions(r.Context(), entry.URL, opts)
	if err != nil && opts.ProxyURL == "" {
		if fallbackProxy != "" && fetcher.ShouldRetryWithProxy(err, 0) {
			applog.L("api").Info("fulltext direct fetch failed, retrying via proxy",
				"req_id", applog.RequestID(r.Context()),
				"entry_id", entry.ID,
				"feed_id", entry.FeedID,
				"host", applog.RedactURL(entry.URL),
				"proxy_host", applog.RedactURL(fallbackProxy),
				"error", applog.RedactError(err),
			)
			opts.ProxyURL = fallbackProxy
			res, err = readability.FetchAndExtractWithOptions(r.Context(), entry.URL, opts)
		}
	}
	var rendererErr error
	if err != nil {
		if rendererURL, rendererToken := s.effectiveRenderer(r.Context()); rendererURL != "" {
			applog.L("api").Info("fulltext http fetch failed, falling back to renderer",
				"req_id", applog.RequestID(r.Context()),
				"entry_id", entry.ID,
				"feed_id", entry.FeedID,
				"host", applog.RedactURL(entry.URL),
				"renderer_host", applog.RedactURL(rendererURL),
				"error", applog.RedactError(err),
			)
			if rRes, rErr := readability.FetchViaRenderer(r.Context(), rendererURL, rendererToken, entry.URL, opts); rErr == nil {
				res, err = rRes, nil
			} else {
				rendererErr = rErr
			}
		}
	}
	if err != nil {
		warnAttrs := []any{
			"req_id", applog.RequestID(r.Context()),
			"entry_id", entry.ID,
			"feed_id", entry.FeedID,
			"host", applog.RedactURL(entry.URL),
			"error", applog.RedactError(err),
		}
		if rendererErr != nil {
			warnAttrs = append(warnAttrs, "renderer_error", applog.RedactError(rendererErr))
		}
		applog.L("api").Warn("fulltext extraction failed", warnAttrs...)
		writeErr(w, http.StatusBadGateway, formatFulltextError(err, entry.ContentHTML))
		return
	}

	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	resUpdate, err := tx.ExecContext(r.Context(), `
		UPDATE entries SET fulltext_html = ?, has_fulltext = 1 WHERE id = ? AND user_id = ?
	`, res.ContentHTML, id, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if affected, _ := resUpdate.RowsAffected(); affected == 0 {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	var curTitle, curSummary, curContentHTML string
	if err := tx.QueryRowContext(r.Context(),
		`SELECT title, summary, content_html FROM entries WHERE id = ? AND user_id = ?`,
		id, user.ID,
	).Scan(&curTitle, &curSummary, &curContentHTML); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "entry not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := db.TouchEntriesSyncSeqTx(r.Context(), tx, []int64{id}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := db.SyncEntryFTSTx(r.Context(), tx, id, curTitle, curSummary, readability.ExtractPlainText(curContentHTML), res.PlainText); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	if s.store.GetSetting(r.Context(), "archive_all_media") != "false" ||
		(s.store.GetSetting(r.Context(), "archive_media_on_save") == "true" && (entry.IsReadLater || entry.IsMediaPinned || len(entry.Tags) > 0)) {
		s.triggerArchiveMediaAsync(id, true)
	}

	updated, _ := s.store.GetEntryForUser(r.Context(), user.ID, id)
	writeJSON(w, http.StatusOK, updated)
}

func isNonArticleSearchURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	path := strings.ToLower(strings.TrimRight(u.Path, "/"))
	return host == "weixin.sogou.com" && path == "/weixin"
}

func formatFulltextError(err error, contentHTML string) string {
	var upErr *readability.UpstreamStatusError
	if errors.As(err, &upErr) {
		switch upErr.StatusCode {
		case 403, 429, 520, 521, 522, 523:
			return fmt.Sprintf("源站开启了反爬或访问验证（HTTP %d），无法直接抓取全文，建议切换至「网页」模式查看", upErr.StatusCode)
		case 404, 410:
			return fmt.Sprintf("原文页面不存在或已删除（HTTP %d）", upErr.StatusCode)
		default:
			return fmt.Sprintf("源站返回异常状态（HTTP %d）", upErr.StatusCode)
		}
	}
	if errors.Is(err, readability.ErrNonHTMLResponse) || errors.Is(err, readability.ErrEmptyContent) {
		if len([]rune(readability.ExtractPlainText(contentHTML))) >= 120 {
			return "当前订阅源已包含较完整正文，原网页未返回可解析内容，可直接阅读当前内容或切换至「网页」模式"
		}
		return "原网页为空或未解析出正文内容，建议切换至「网页」模式查看"
	}
	if errors.Is(err, httputil.ErrBlockedHost) {
		return "原文地址指向受限内网地址，已按安全策略拦截"
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "x509:") || strings.Contains(msg, "tls:") {
		return "源站 HTTPS 证书异常，无法安全抓取全文，建议切换至「网页」模式"
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) || strings.Contains(msg, "timeout") {
		return "抓取原文超时，若为海外站点可在订阅设置中开启代理后重试"
	}
	return "抓取全文失败：" + err.Error()
}

func (s *Server) handleArchiveEntryMedia(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, id)
	if err != nil || entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	var useProxy int
	if entry.FeedID > 0 {
		_ = s.store.DB.QueryRowContext(r.Context(), `SELECT use_proxy FROM feeds WHERE id = ? AND user_id = ?`, entry.FeedID, user.ID).Scan(&useProxy)
	}
	proxyURL, fallbackProxy := s.resolveRequestProxy(r.Context(), useProxy != 0)
	count, err := s.media.ArchiveEntryMediaWithFallback(r.Context(), id, proxyURL, fallbackProxy, s.cfg.AllowPrivateFeeds)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(r.Context(), `UPDATE entries SET is_media_pinned = 1 WHERE id = ? AND user_id = ?`, id, user.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := db.TouchEntriesSyncSeqTx(r.Context(), tx, []int64{id}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated, _ := s.store.GetEntryForUser(r.Context(), user.ID, id)
	s.triggerSiYuanSyncAsync(user.ID, id, "archive_media", "")
	writeJSON(w, http.StatusOK, map[string]any{"archived_count": count, "entry": updated})
}

func (s *Server) handleUnarchiveEntryMedia(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}

	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(r.Context(), `UPDATE entries SET is_media_pinned = 0 WHERE id = ? AND user_id = ?`, id, user.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := db.TouchEntriesSyncSeqTx(r.Context(), tx, []int64{id}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.store.GetEntryForUser(r.Context(), user.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if updated == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": updated})
}

func (s *Server) listTagsForUser(ctx context.Context, userID int64) ([]db.Tag, error) {
	rows, err := s.store.DB.QueryContext(ctx, `
		SELECT t.id, t.user_id, t.name, t.color, COUNT(et.entry_id) AS cnt, t.created_at
		FROM tags t
		LEFT JOIN entry_tags et ON et.tag_id = t.id
		WHERE t.user_id = ?
		GROUP BY t.id
		ORDER BY t.name COLLATE NOCASE ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := []db.Tag{}
	for rows.Next() {
		var t db.Tag
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.Count, &t.CreatedAt); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tags, nil
}

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	tags, err := s.listTagsForUser(r.Context(), user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

func (s *Server) handleCreateTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "标签名称不能为空")
		return
	}
	color := strings.TrimSpace(body.Color)
	if color == "" {
		color = "#0ea5e9"
	}
	res, err := s.store.DB.ExecContext(r.Context(), `INSERT INTO tags(user_id, name, color) VALUES (?, ?, ?)`, user.ID, name, color)
	if err != nil {
		writeErr(w, http.StatusConflict, "标签名称已存在")
		return
	}
	id, _ := res.LastInsertId()
	var t db.Tag
	_ = s.store.DB.QueryRowContext(r.Context(), `SELECT id, user_id, name, color, created_at FROM tags WHERE id = ? AND user_id = ?`, id, user.ID).
		Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt)
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleUpdateTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid tag id")
		return
	}
	var body struct {
		Name  *string `json:"name"`
		Color *string `json:"color"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		if _, err := s.store.DB.ExecContext(r.Context(), `UPDATE tags SET name = ? WHERE id = ? AND user_id = ?`, strings.TrimSpace(*body.Name), id, user.ID); err != nil {
			writeErr(w, http.StatusConflict, "标签名称已存在或更新失败")
			return
		}
	}
	if body.Color != nil && strings.TrimSpace(*body.Color) != "" {
		if _, err := s.store.DB.ExecContext(r.Context(), `UPDATE tags SET color = ? WHERE id = ? AND user_id = ?`, strings.TrimSpace(*body.Color), id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	var t db.Tag
	if err := s.store.DB.QueryRowContext(r.Context(), `SELECT id, user_id, name, color, created_at FROM tags WHERE id = ? AND user_id = ?`, id, user.ID).
		Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
		writeErr(w, http.StatusNotFound, "tag not found")
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleDeleteTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid tag id")
		return
	}
	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(r.Context(), `
		SELECT et.entry_id
		FROM entry_tags et
		JOIN entries e ON e.id = et.entry_id
		WHERE et.tag_id = ? AND e.user_id = ?
	`, id, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var affectedEntryIDs []int64
	for rows.Next() {
		var eid int64
		if err := rows.Scan(&eid); err != nil {
			rows.Close()
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		affectedEntryIDs = append(affectedEntryIDs, eid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	res, err := tx.ExecContext(r.Context(), `DELETE FROM tags WHERE id = ? AND user_id = ?`, id, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, http.StatusNotFound, "tag not found")
		return
	}
	if len(affectedEntryIDs) > 0 {
		if _, err := db.TouchEntriesSyncSeqTx(r.Context(), tx, affectedEntryIDs); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAttachEntryTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	var body struct {
		TagID int64 `json:"tag_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, entryID)
	if err != nil || entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	var ownedTag int
	var attachedTagName string
	if err := s.store.DB.QueryRowContext(r.Context(), `SELECT COUNT(*), COALESCE(MAX(name), '') FROM tags WHERE id = ? AND user_id = ?`, body.TagID, user.ID).Scan(&ownedTag, &attachedTagName); err != nil || ownedTag == 0 {
		writeErr(w, http.StatusNotFound, "tag not found")
		return
	}

	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(r.Context(), `INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, entryID, body.TagID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if _, err := db.TouchEntriesSyncSeqTx(r.Context(), tx, []int64{entryID}); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.store.GetSetting(r.Context(), "archive_media_on_save") == "true" {
		s.triggerArchiveMediaAsync(entryID, false)
	}
	s.triggerSiYuanSyncAsync(user.ID, entryID, "tag", attachedTagName)
	updated, _ := s.store.GetEntryForUser(r.Context(), user.ID, entryID)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleBatchAttachTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		EntryIDs []int64 `json:"entry_ids"`
		TagID    int64   `json:"tag_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(body.EntryIDs) == 0 || body.TagID <= 0 {
		writeErr(w, http.StatusBadRequest, "请选择文章和标签")
		return
	}
	var ownedTag int
	var batchTagName string
	if err := s.store.DB.QueryRowContext(r.Context(), `SELECT COUNT(*), COALESCE(MAX(name), '') FROM tags WHERE id = ? AND user_id = ?`, body.TagID, user.ID).Scan(&ownedTag, &batchTagName); err != nil || ownedTag == 0 {
		writeErr(w, http.StatusNotFound, "tag not found")
		return
	}

	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	var appliedIDs []int64
	var touchedIDs []int64
	for _, eid := range body.EntryIDs {
		var ownedEntry int
		if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM entries WHERE id = ? AND user_id = ?`, eid, user.ID).Scan(&ownedEntry); err != nil || ownedEntry == 0 {
			continue
		}
		res, err := tx.ExecContext(r.Context(), `INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, eid, body.TagID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		appliedIDs = append(appliedIDs, eid)
		if n, _ := res.RowsAffected(); n > 0 {
			touchedIDs = append(touchedIDs, eid)
		}
	}
	if len(touchedIDs) > 0 {
		if _, err := db.TouchEntriesSyncSeqTx(r.Context(), tx, touchedIDs); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.store.GetSetting(r.Context(), "archive_media_on_save") == "true" {
		for _, eid := range appliedIDs {
			s.triggerArchiveMediaAsync(eid, false)
		}
	}
	for _, eid := range appliedIDs {
		s.triggerSiYuanSyncAsync(user.ID, eid, "tag", batchTagName)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(appliedIDs)})
}

func (s *Server) handleDetachEntryTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	tagID, err := parseIDParam(r, "tagId")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid tag id")
		return
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, entryID)
	if err != nil || entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(r.Context(), `DELETE FROM entry_tags WHERE entry_id = ? AND tag_id = ?`, entryID, tagID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if _, err := db.TouchEntriesSyncSeqTx(r.Context(), tx, []int64{entryID}); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated, _ := s.store.GetEntryForUser(r.Context(), user.ID, entryID)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) triggerArchiveMediaAsync(entryID int64, force bool) {
	s.archiveMu.Lock()
	if _, running := s.archiveActive[entryID]; running {
		if force {
			s.archiveActive[entryID] = true
		}
		s.archiveMu.Unlock()
		return
	}
	s.archiveActive[entryID] = false
	s.archiveMu.Unlock()

	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		select {
		case s.archiveSem <- struct{}{}:
			defer func() { <-s.archiveSem }()
		case <-s.baseCtx.Done():
			s.archiveMu.Lock()
			delete(s.archiveActive, entryID)
			s.archiveMu.Unlock()
			return
		}

		runForce := force
		for {
			ctx, cancel := context.WithTimeout(s.baseCtx, 45*time.Second)
			entry, err := s.store.GetEntry(ctx, entryID)
			if err == nil && entry != nil && (!entry.IsMediaArchived || runForce) {
				var useProxy int
				if entry.FeedID > 0 {
					_ = s.store.DB.QueryRowContext(ctx, `SELECT use_proxy FROM feeds WHERE id = ?`, entry.FeedID).Scan(&useProxy)
				}
				proxyURL, fallbackProxy := s.resolveRequestProxy(ctx, useProxy != 0)
				if _, archErr := s.media.ArchiveEntryMediaDetailed(ctx, entryID, proxyURL, fallbackProxy, s.cfg.AllowPrivateFeeds); archErr != nil && s.baseCtx.Err() == nil {
					applog.L("media").Warn("async media archive failed", "entry_id", entryID, "error", applog.RedactError(archErr))
				}
			}
			cancel()

			s.archiveMu.Lock()
			needRerun := s.archiveActive[entryID]
			if needRerun && s.baseCtx.Err() == nil {
				s.archiveActive[entryID] = false
				runForce = true
				s.archiveMu.Unlock()
				continue
			}
			delete(s.archiveActive, entryID)
			s.archiveMu.Unlock()
			return
		}
	}()
}
