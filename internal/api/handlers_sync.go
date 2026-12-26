package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/db"
)

const serverAPIVersion = "1.0"

func (s *Server) handleSyncBootstrap(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	// Capture sync_seq before snapshot queries so clients never receive a cursor ahead of the returned state.
	syncSeq, err := s.store.GetLatestSyncSeq(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	folders, err := s.listFoldersForUser(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	feeds, totalUnread, readLaterCount, pinnedUnread, err := s.listFeedsForUser(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tags, err := s.listTagsForUser(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	settings, err := s.store.GetEffectiveSettings(ctx, user.ID, user.Role == auth.RoleAdmin)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	annotationsCount, err := s.store.CountUserAnnotations(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"server_version":    serverAPIVersion,
		"user":              user,
		"sync_seq":          syncSeq,
		"total_unread":      totalUnread,
		"read_later_count":  readLaterCount,
		"pinned_unread":     pinnedUnread,
		"annotations_count": annotationsCount,
		"folders":           folders,
		"feeds":             feeds,
		"tags":              tags,
		"settings":          settings,
		"capabilities": map[string]bool{
			"mark_read_published_before": true,
			"mark_unread":                true,
			"markdown_export":            true,
			"cross_feed_dedup":           true,
		},
	})
}

func (s *Server) handleSyncChanges(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()

	var sinceSeq int64
	if raw := strings.TrimSpace(q.Get("since_seq")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			writeErr(w, http.StatusBadRequest, "invalid since_seq")
			return
		}
		sinceSeq = parsed
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	includeContent := q.Get("include_content") != "false" && q.Get("include_content") != "0"

	changes, err := s.store.ListEntriesSince(ctx, user.ID, sinceSeq, limit, includeContent)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if changes.ResetRequired {
		applog.L("sync").Info("sync reset required for client cursor",
			"req_id", applog.RequestID(ctx),
			"user_id", user.ID,
			"since_seq", sinceSeq,
			"latest_seq", changes.LatestSeq,
		)
	}
	folders, err := s.listFoldersForUser(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	feeds, totalUnread, readLaterCount, pinnedUnread, err := s.listFeedsForUser(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tags, err := s.listTagsForUser(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	annotationsCount, err := s.store.CountUserAnnotations(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := map[string]any{
		"entries":                changes.Entries,
		"deleted_entry_ids":      changes.DeletedEntryIDs,
		"annotations":            changes.Annotations,
		"deleted_annotation_ids": changes.DeletedAnnotationIDs,
		"has_more":               changes.HasMore,
		"next_seq":               changes.NextSeq,
		"latest_seq":             changes.LatestSeq,
		"reset_required":         changes.ResetRequired,
		"total_unread":           totalUnread,
		"read_later_count":       readLaterCount,
		"pinned_unread":          pinnedUnread,
		"annotations_count":      annotationsCount,
		"folders":                folders,
		"feeds":                  feeds,
		"tags":                   tags,
		"refresh_running":        s.isUserRefreshRunning(user.ID),
	}
	if !changes.ResetRequired {
		rawSettingsSeq, sErr := s.store.GetUserSecret(ctx, user.ID, db.SecretSettingsSyncSeq)
		if sErr != nil {
			writeErr(w, http.StatusInternalServerError, sErr.Error())
			return
		}
		var settingsSeq int64
		if rawSettingsSeq != "" {
			settingsSeq, _ = strconv.ParseInt(rawSettingsSeq, 10, 64)
		}
		if sinceSeq == 0 || (settingsSeq > sinceSeq && settingsSeq <= changes.NextSeq) {
			effSettings, eErr := s.store.GetEffectiveSettings(ctx, user.ID, user.Role == auth.RoleAdmin)
			if eErr != nil {
				writeErr(w, http.StatusInternalServerError, eErr.Error())
				return
			}
			resp["settings"] = effSettings
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type syncMutationInput struct {
	ClientMutationID string `json:"client_mutation_id"`
	Op               string `json:"op"`
	EntryID          int64  `json:"entry_id"`
	Scope            string `json:"scope"`
	TargetID         int64  `json:"target_id"`
	Value            *bool  `json:"value"`
	TagID            int64  `json:"tag_id"`
	ClientTS         string `json:"client_ts"`
}

type syncMutationResult struct {
	ClientMutationID string `json:"client_mutation_id"`
	OK               bool   `json:"ok"`
	Error            string `json:"error,omitempty"`
	SyncSeq          int64  `json:"sync_seq,omitempty"`
	ConflictSkipped  bool   `json:"conflict_skipped,omitempty"`
}

func parseClampedRFC3339(raw string, now time.Time) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	parsed, err := time.Parse(time.RFC3339Nano, trimmed)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, trimmed)
		if err != nil {
			return time.Time{}, err
		}
	}
	clamped := parsed.UTC()
	maxFuture := now.UTC().Add(5 * time.Minute)
	if clamped.After(maxFuture) {
		clamped = maxFuture
	}
	return clamped, nil
}

func parseEffectiveClientTS(raw string, now time.Time) time.Time {
	clamped, err := parseClampedRFC3339(raw, now)
	if err != nil {
		return now
	}
	return clamped
}

func (s *Server) handleSyncMutations(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Mutations []syncMutationInput `json:"mutations"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(body.Mutations) > 500 {
		writeErr(w, http.StatusBadRequest, "mutations batch exceeds maximum of 500")
		return
	}
	if len(body.Mutations) == 0 {
		latest, err := s.store.GetLatestSyncSeq(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"results":  []syncMutationResult{},
			"sync_seq": latest,
		})
		return
	}

	ctx := r.Context()
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC()
	results := make([]syncMutationResult, 0, len(body.Mutations))
	var archiveCandidates []int64

	for _, m := range body.Mutations {
		resItem := syncMutationResult{ClientMutationID: m.ClientMutationID}
		mutID := strings.TrimSpace(m.ClientMutationID)
		if len(mutID) > 128 {
			resItem.Error = "client_mutation_id exceeds maximum length of 128"
			results = append(results, resItem)
			continue
		}
		if mutID != "" {
			var existingSeq int64
			err := tx.QueryRowContext(ctx,
				`SELECT sync_seq FROM processed_mutations WHERE user_id = ? AND client_mutation_id = ?`,
				user.ID, mutID,
			).Scan(&existingSeq)
			if err == nil {
				resItem.OK = true
				resItem.SyncSeq = existingSeq
				results = append(results, resItem)
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		}

		switch m.Op {
		case "set_read":
			if m.EntryID <= 0 || m.Value == nil {
				resItem.Error = "entry_id and value are required"
				results = append(results, resItem)
				continue
			}
			var existingRead int
			var readUpdatedAt sql.NullTime
			err := tx.QueryRowContext(ctx,
				`SELECT is_read, read_updated_at FROM entries WHERE id = ? AND user_id = ?`,
				m.EntryID, user.ID,
			).Scan(&existingRead, &readUpdatedAt)
			if errors.Is(err, sql.ErrNoRows) {
				resItem.Error = "entry not found"
				results = append(results, resItem)
				continue
			}
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			effTS := parseEffectiveClientTS(m.ClientTS, now)
			if readUpdatedAt.Valid && effTS.Before(readUpdatedAt.Time.UTC()) {
				resItem.OK = true
				resItem.ConflictSkipped = true
			} else {
				valInt := boolToInt(*m.Value)
				if existingRead != valInt {
					if _, err := tx.ExecContext(ctx,
						`UPDATE entries SET is_read = ?, read_updated_at = ? WHERE id = ? AND user_id = ?`,
						valInt, effTS, m.EntryID, user.ID,
					); err != nil {
						writeErr(w, http.StatusInternalServerError, err.Error())
						return
					}
					seq, err := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{m.EntryID})
					if err != nil {
						writeErr(w, http.StatusInternalServerError, err.Error())
						return
					}
					resItem.SyncSeq = seq
				} else if !readUpdatedAt.Valid || effTS.After(readUpdatedAt.Time.UTC()) {
					if _, err := tx.ExecContext(ctx,
						`UPDATE entries SET read_updated_at = ? WHERE id = ? AND user_id = ?`,
						effTS, m.EntryID, user.ID,
					); err != nil {
						writeErr(w, http.StatusInternalServerError, err.Error())
						return
					}
				}
				resItem.OK = true
			}

		case "set_read_later":
			if m.EntryID <= 0 || m.Value == nil {
				resItem.Error = "entry_id and value are required"
				results = append(results, resItem)
				continue
			}
			var existingRL int
			var rlUpdatedAt sql.NullTime
			err := tx.QueryRowContext(ctx,
				`SELECT is_read_later, read_later_updated_at FROM entries WHERE id = ? AND user_id = ?`,
				m.EntryID, user.ID,
			).Scan(&existingRL, &rlUpdatedAt)
			if errors.Is(err, sql.ErrNoRows) {
				resItem.Error = "entry not found"
				results = append(results, resItem)
				continue
			}
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			effTS := parseEffectiveClientTS(m.ClientTS, now)
			if rlUpdatedAt.Valid && effTS.Before(rlUpdatedAt.Time.UTC()) {
				resItem.OK = true
				resItem.ConflictSkipped = true
			} else {
				valInt := boolToInt(*m.Value)
				if existingRL != valInt {
					if _, err := tx.ExecContext(ctx,
						`UPDATE entries SET is_read_later = ?, read_later_updated_at = ? WHERE id = ? AND user_id = ?`,
						valInt, effTS, m.EntryID, user.ID,
					); err != nil {
						writeErr(w, http.StatusInternalServerError, err.Error())
						return
					}
					seq, err := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{m.EntryID})
					if err != nil {
						writeErr(w, http.StatusInternalServerError, err.Error())
						return
					}
					resItem.SyncSeq = seq
					if *m.Value {
						archiveCandidates = append(archiveCandidates, m.EntryID)
					}
				} else if !rlUpdatedAt.Valid || effTS.After(rlUpdatedAt.Time.UTC()) {
					if _, err := tx.ExecContext(ctx,
						`UPDATE entries SET read_later_updated_at = ? WHERE id = ? AND user_id = ?`,
						effTS, m.EntryID, user.ID,
					); err != nil {
						writeErr(w, http.StatusInternalServerError, err.Error())
						return
					}
				}
				resItem.OK = true
			}

		case "attach_tag":
			if m.EntryID <= 0 || m.TagID <= 0 {
				resItem.Error = "entry_id and tag_id are required"
				results = append(results, resItem)
				continue
			}
			ownedEntry, err := entryOwnedInTx(ctx, tx, user.ID, m.EntryID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if !ownedEntry {
				resItem.Error = "entry not found"
				results = append(results, resItem)
				continue
			}
			ownedTag, err := tagOwnedInTx(ctx, tx, user.ID, m.TagID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if !ownedTag {
				resItem.Error = "tag not found"
				results = append(results, resItem)
				continue
			}
			insRes, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, m.EntryID, m.TagID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if n, _ := insRes.RowsAffected(); n > 0 {
				seq, err := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{m.EntryID})
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				resItem.SyncSeq = seq
				archiveCandidates = append(archiveCandidates, m.EntryID)
			}
			resItem.OK = true

		case "detach_tag":
			if m.EntryID <= 0 || m.TagID <= 0 {
				resItem.Error = "entry_id and tag_id are required"
				results = append(results, resItem)
				continue
			}
			ownedEntry, err := entryOwnedInTx(ctx, tx, user.ID, m.EntryID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if !ownedEntry {
				resItem.Error = "entry not found"
				results = append(results, resItem)
				continue
			}
			delRes, err := tx.ExecContext(ctx, `DELETE FROM entry_tags WHERE entry_id = ? AND tag_id = ?`, m.EntryID, m.TagID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if n, _ := delRes.RowsAffected(); n > 0 {
				seq, err := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{m.EntryID})
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				resItem.SyncSeq = seq
			}
			resItem.OK = true

		case "mark_scope_read":
			switch m.Scope {
			case "", "all", "pinned", "archived", "read_later", "feed", "folder", "tag":
				var mrOpts markReadOptions
				if strings.TrimSpace(m.ClientTS) != "" {
					effTS := parseEffectiveClientTS(m.ClientTS, now)
					mrOpts.Before = &effTS
					// Preserve offline client_ts LWW write semantics for sync/mutations.
					mrOpts.WriteReadUpdatedAt = &effTS
				}
				res, err := s.markReadTx(ctx, tx, user.ID, nil, m.Scope, m.TargetID, mrOpts)
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				resItem.OK = true
				resItem.SyncSeq = res.LastSeq
			default:
				resItem.Error = "unsupported scope"
			}

		default:
			resItem.Error = "unsupported op"
		}
		if resItem.OK && mutID != "" {
			if _, err := tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO processed_mutations(user_id, client_mutation_id, sync_seq, processed_at) VALUES (?, ?, ?, ?)`,
				user.ID, mutID, resItem.SyncSeq, now,
			); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		results = append(results, resItem)
	}

	var latestSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM sync_meta WHERE key = 'last_seq'), 0)`).Scan(&latestSeq); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	if len(archiveCandidates) > 0 && s.store.GetSetting(ctx, "archive_media_on_save") == "true" {
		seen := make(map[int64]struct{}, len(archiveCandidates))
		for _, eid := range archiveCandidates {
			if _, ok := seen[eid]; ok {
				continue
			}
			seen[eid] = struct{}{}
			s.triggerArchiveMediaAsync(eid, false)
		}
	}

	rejected := 0
	var firstReject string
	for _, item := range results {
		if !item.OK {
			rejected++
			if firstReject == "" {
				firstReject = item.Error
			}
		}
	}
	if rejected > 0 {
		applog.L("sync").Warn("sync mutations had rejections",
			"req_id", applog.RequestID(ctx),
			"user_id", user.ID,
			"total", len(results),
			"rejected", rejected,
			"first_error", firstReject,
		)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"results":  results,
		"sync_seq": latestSeq,
	})
}

func entryOwnedInTx(ctx context.Context, tx *sql.Tx, userID, entryID int64) (bool, error) {
	var dummy int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, entryID, userID).Scan(&dummy)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func tagOwnedInTx(ctx context.Context, tx *sql.Tx, userID, tagID int64) (bool, error) {
	var dummy int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM tags WHERE id = ? AND user_id = ?`, tagID, userID).Scan(&dummy)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
