package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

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

	folders, err := s.listFoldersForUser(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	feeds, totalUnread, readLaterCount, err := s.listFeedsForUser(ctx, user.ID)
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
	syncSeq, err := s.store.GetLatestSyncSeq(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"server_version":   serverAPIVersion,
		"user":             user,
		"sync_seq":         syncSeq,
		"total_unread":     totalUnread,
		"read_later_count": readLaterCount,
		"folders":          folders,
		"feeds":            feeds,
		"tags":             tags,
		"settings":         settings,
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
	folders, err := s.listFoldersForUser(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	feeds, totalUnread, readLaterCount, err := s.listFeedsForUser(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tags, err := s.listTagsForUser(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"entries":           changes.Entries,
		"deleted_entry_ids": changes.DeletedEntryIDs,
		"has_more":          changes.HasMore,
		"next_seq":          changes.NextSeq,
		"latest_seq":        changes.LatestSeq,
		"reset_required":    changes.ResetRequired,
		"total_unread":      totalUnread,
		"read_later_count":  readLaterCount,
		"folders":           folders,
		"feeds":             feeds,
		"tags":              tags,
	})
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

	results := make([]syncMutationResult, 0, len(body.Mutations))
	var archiveCandidates []int64

	for _, m := range body.Mutations {
		resItem := syncMutationResult{ClientMutationID: m.ClientMutationID}
		switch m.Op {
		case "set_read":
			if m.EntryID <= 0 || m.Value == nil {
				resItem.Error = "entry_id and value are required"
				results = append(results, resItem)
				continue
			}
			owned, err := entryOwnedInTx(ctx, tx, user.ID, m.EntryID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if !owned {
				resItem.Error = "entry not found"
				results = append(results, resItem)
				continue
			}
			valInt := boolToInt(*m.Value)
			updRes, err := tx.ExecContext(ctx, `UPDATE entries SET is_read = ? WHERE id = ? AND user_id = ? AND is_read != ?`, valInt, m.EntryID, user.ID, valInt)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if n, _ := updRes.RowsAffected(); n > 0 {
				seq, err := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{m.EntryID})
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				resItem.SyncSeq = seq
			}
			resItem.OK = true

		case "set_read_later":
			if m.EntryID <= 0 || m.Value == nil {
				resItem.Error = "entry_id and value are required"
				results = append(results, resItem)
				continue
			}
			owned, err := entryOwnedInTx(ctx, tx, user.ID, m.EntryID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if !owned {
				resItem.Error = "entry not found"
				results = append(results, resItem)
				continue
			}
			valInt := boolToInt(*m.Value)
			updRes, err := tx.ExecContext(ctx, `UPDATE entries SET is_read_later = ? WHERE id = ? AND user_id = ? AND is_read_later != ?`, valInt, m.EntryID, user.ID, valInt)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if n, _ := updRes.RowsAffected(); n > 0 {
				seq, err := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{m.EntryID})
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				resItem.SyncSeq = seq
				if *m.Value {
					archiveCandidates = append(archiveCandidates, m.EntryID)
				}
			}
			resItem.OK = true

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
			case "", "all", "read_later", "feed", "folder", "tag":
				seq, err := s.markReadTx(ctx, tx, user.ID, nil, m.Scope, m.TargetID)
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				resItem.OK = true
				resItem.SyncSeq = seq
			default:
				resItem.Error = "unsupported scope"
			}

		default:
			resItem.Error = "unsupported op"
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
