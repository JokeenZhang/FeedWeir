package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// CleanupExpiredSessions purges expired authentication sessions across all users.
func (s *Store) CleanupExpiredSessions(ctx context.Context) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= CURRENT_TIMESTAMP`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// CompactSyncTombstones removes deletion tombstones older than maxAge and advances sync_meta.min_valid_seq safely.
func (s *Store) CompactSyncTombstones(ctx context.Context, maxAge time.Duration) (deletedEntries int64, deletedAnnotations int64, newMinSeq int64, err error) {
	if maxAge <= 0 {
		return 0, 0, 0, nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	cutoff := time.Now().UTC().Add(-maxAge).Format("2006-01-02 15:04:05")
	var maxEntrySeq, maxAnnSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sync_seq), 0) FROM deleted_entries WHERE deleted_at < ?`, cutoff).Scan(&maxEntrySeq); err != nil {
		return 0, 0, 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sync_seq), 0) FROM deleted_annotations WHERE deleted_at < ?`, cutoff).Scan(&maxAnnSeq); err != nil {
		return 0, 0, 0, err
	}

	if res, dErr := tx.ExecContext(ctx, `DELETE FROM deleted_entries WHERE deleted_at < ?`, cutoff); dErr != nil {
		return 0, 0, 0, dErr
	} else {
		deletedEntries, _ = res.RowsAffected()
	}
	if res, dErr := tx.ExecContext(ctx, `DELETE FROM deleted_annotations WHERE deleted_at < ?`, cutoff); dErr != nil {
		return 0, 0, 0, dErr
	} else {
		deletedAnnotations, _ = res.RowsAffected()
	}

	maxPurgedSeq := maxEntrySeq
	if maxAnnSeq > maxPurgedSeq {
		maxPurgedSeq = maxAnnSeq
	}
	if maxPurgedSeq > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO sync_meta(key, value) VALUES ('min_valid_seq', 0)`); err != nil {
			return 0, 0, 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sync_meta SET value = MAX(value, ?) WHERE key = 'min_valid_seq'`, maxPurgedSeq); err != nil {
			return 0, 0, 0, err
		}
	}
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM sync_meta WHERE key = 'min_valid_seq'), 0)`).Scan(&newMinSeq)

	if err := tx.Commit(); err != nil {
		return 0, 0, 0, err
	}
	return deletedEntries, deletedAnnotations, newMinSeq, nil
}

// CleanupOldProcessedMutations deletes expired idempotency keys older than maxAge.
func (s *Store) CleanupOldProcessedMutations(ctx context.Context, maxAge time.Duration) (int64, error) {
	if maxAge <= 0 {
		return 0, nil
	}
	cutoff := time.Now().UTC().Add(-maxAge)
	res, err := s.DB.ExecContext(ctx, `DELETE FROM processed_mutations WHERE processed_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// DeletedEntryRef identifies a deleted article owned by a specific user for sync tombstones.
type DeletedEntryRef struct {
	UserID  int64
	EntryID int64
}

// NextSyncSeqTx reserves count consecutive monotonic sequence numbers in sync_meta within tx and returns the first assigned sequence.
func NextSyncSeqTx(ctx context.Context, tx *sql.Tx, count int64) (int64, error) {
	if count <= 0 {
		return 0, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO sync_meta(key, value) VALUES ('last_seq', 0)`); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sync_meta SET value = value + ? WHERE key = 'last_seq'`, count); err != nil {
		return 0, err
	}
	var endSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT value FROM sync_meta WHERE key = 'last_seq'`).Scan(&endSeq); err != nil {
		return 0, err
	}
	return endSeq - count + 1, nil
}

// RecordDeletedEntriesTx records per-user deletion tombstones with strictly increasing sync_seq values within tx.
func RecordDeletedEntriesTx(ctx context.Context, tx *sql.Tx, items []DeletedEntryRef) (int64, error) {
	if len(items) == 0 {
		return 0, nil
	}
	firstSeq, err := NextSyncSeqTx(ctx, tx, int64(len(items)))
	if err != nil {
		return 0, err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO deleted_entries(user_id, entry_id, sync_seq, deleted_at)
		VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, entry_id) DO UPDATE SET
			sync_seq = excluded.sync_seq,
			deleted_at = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	var lastSeq int64
	for i, item := range items {
		seq := firstSeq + int64(i)
		if _, err := stmt.ExecContext(ctx, item.UserID, item.EntryID, seq); err != nil {
			return 0, err
		}
		lastSeq = seq
	}
	return lastSeq, nil
}

// GetLatestSyncSeq returns the current global monotonic sync sequence cursor.
func (s *Store) GetLatestSyncSeq(ctx context.Context) (int64, error) {
	var seq int64
	err := s.readDB().QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM sync_meta WHERE key = 'last_seq'), 0)`).Scan(&seq)
	return seq, err
}

// TouchEntriesSyncSeqTx advances sync_seq and updated_at for each entry ID in order within tx.
func TouchEntriesSyncSeqTx(ctx context.Context, tx *sql.Tx, entryIDs []int64) (int64, error) {
	if len(entryIDs) == 0 {
		return 0, nil
	}
	firstSeq, err := NextSyncSeqTx(ctx, tx, int64(len(entryIDs)))
	if err != nil {
		return 0, err
	}
	stmt, err := tx.PrepareContext(ctx, `UPDATE entries SET sync_seq = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	var lastSeq int64
	for i, id := range entryIDs {
		seq := firstSeq + int64(i)
		if _, err := stmt.ExecContext(ctx, seq, id); err != nil {
			return 0, err
		}
		lastSeq = seq
	}
	return lastSeq, nil
}

// TouchEntrySyncSeq advances sync_seq and updated_at for a single entry in a transaction.
func (s *Store) TouchEntrySyncSeq(ctx context.Context, entryID int64) (int64, error) {
	return s.TouchEntriesSyncSeq(ctx, []int64{entryID})
}

// TouchEntriesSyncSeq advances sync_seq and updated_at for multiple entries atomically.
func (s *Store) TouchEntriesSyncSeq(ctx context.Context, entryIDs []int64) (int64, error) {
	if len(entryIDs) == 0 {
		return 0, nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	lastSeq, err := TouchEntriesSyncSeqTx(ctx, tx, entryIDs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return lastSeq, nil
}

// SyncChangesResult holds a paginated slice of user-scoped entry updates and tombstones since since_seq.
type SyncChangesResult struct {
	Entries              []Entry
	DeletedEntryIDs      []int64
	Annotations          []EntryAnnotation
	DeletedAnnotationIDs []int64
	LatestSeq            int64
	NextSeq              int64
	HasMore              bool
	ResetRequired        bool
}

// ListEntriesSince returns ordered incremental changes and deletion tombstones strictly scoped to userID within a single read-only snapshot.
func (s *Store) ListEntriesSince(ctx context.Context, userID, sinceSeq int64, limit int, includeContent bool) (*SyncChangesResult, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("user_id is required")
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	if sinceSeq < 0 {
		sinceSeq = 0
	}

	// Warm the public_id key before opening the read transaction to avoid nested DB reads on MaxOpenConns(1).
	if _, err := s.loadPublicIDKey(ctx); err != nil {
		return nil, err
	}

	tx, err := s.readDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var latestSeq, minValidSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM sync_meta WHERE key = 'last_seq'), 0)`).Scan(&latestSeq); err != nil {
		return nil, err
	}
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM sync_meta WHERE key = 'min_valid_seq'), 0)`).Scan(&minValidSeq)

	res := &SyncChangesResult{
		Entries:              []Entry{},
		DeletedEntryIDs:      []int64{},
		Annotations:          []EntryAnnotation{},
		DeletedAnnotationIDs: []int64{},
		LatestSeq:            latestSeq,
		NextSeq:              latestSeq,
	}
	if sinceSeq > latestSeq || (sinceSeq > 0 && sinceSeq < minValidSeq) {
		res.ResetRequired = true
		return res, nil
	}

	type syncEvent struct {
		id        int64
		seq       int64
		isDeleted bool
	}
	evRows, err := tx.QueryContext(ctx, `
		SELECT id, sync_seq, is_deleted FROM (
			SELECT id, sync_seq, 0 AS is_deleted FROM entries WHERE user_id = ? AND sync_seq > ?
			UNION ALL
			SELECT entry_id AS id, sync_seq, 1 AS is_deleted FROM deleted_entries WHERE user_id = ? AND sync_seq > ?
		)
		ORDER BY sync_seq ASC, is_deleted ASC, id ASC
		LIMIT ?
	`, userID, sinceSeq, userID, sinceSeq, limit+1)
	if err != nil {
		return nil, err
	}
	var events []syncEvent
	for evRows.Next() {
		var ev syncEvent
		var delFlag int
		if err := evRows.Scan(&ev.id, &ev.seq, &delFlag); err != nil {
			evRows.Close()
			return nil, err
		}
		ev.isDeleted = delFlag != 0
		events = append(events, ev)
	}
	evRows.Close()
	if err := evRows.Err(); err != nil {
		return nil, err
	}

	if len(events) > limit {
		res.HasMore = true
		events = events[:limit]
	}

	if len(events) == 0 {
		if res.NextSeq < sinceSeq {
			res.NextSeq = sinceSeq
		}
	} else {
		var entryIDs []int64
		for _, ev := range events {
			if ev.isDeleted {
				res.DeletedEntryIDs = append(res.DeletedEntryIDs, ev.id)
			} else {
				entryIDs = append(entryIDs, ev.id)
			}
		}

		if len(entryIDs) > 0 {
			cols := entrySelectColumns
			if !includeContent {
				cols = entrySelectColumnsNoContent
			}
			placeholders := make([]string, len(entryIDs))
			args := make([]any, 0, len(entryIDs)+1)
			args = append(args, userID)
			for i, id := range entryIDs {
				placeholders[i] = "?"
				args = append(args, id)
			}
			query := fmt.Sprintf(`
				SELECT %s
				FROM entries e
				LEFT JOIN feeds f ON f.id = e.feed_id
				WHERE e.user_id = ? AND e.id IN (%s)
				ORDER BY e.sync_seq ASC, e.id ASC
			`, cols, strings.Join(placeholders, ","))
			rows, err := tx.QueryContext(ctx, query, args...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				e, scanErr := scanEntry(rows)
				if scanErr != nil {
					rows.Close()
					return nil, scanErr
				}
				e.PublicID = s.EncodeEntryPublicID(ctx, e.UserID, e.ID)
				res.Entries = append(res.Entries, e)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, err
			}

			if len(res.Entries) > 0 {
				fetchedIDs := make([]int64, len(res.Entries))
				for i := range res.Entries {
					fetchedIDs[i] = res.Entries[i].ID
				}
				tagMap, err := loadTagsForEntriesQuery(ctx, tx, fetchedIDs)
				if err != nil {
					return nil, err
				}
				for i := range res.Entries {
					if tags, ok := tagMap[res.Entries[i].ID]; ok {
						res.Entries[i].Tags = tags
					}
				}
			}
		}

		if res.HasMore {
			res.NextSeq = events[len(events)-1].seq
		} else {
			res.NextSeq = latestSeq
			if res.NextSeq < sinceSeq {
				res.NextSeq = sinceSeq
			}
		}
	}

	var annRows *sql.Rows
	if sinceSeq == 0 {
		annRows, err = tx.QueryContext(ctx, `
			SELECT id, user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context, color, note, sync_seq, created_at, updated_at
			FROM entry_annotations
			WHERE user_id = ? AND sync_seq <= ?
			ORDER BY sync_seq ASC, id ASC
		`, userID, res.NextSeq)
	} else {
		annRows, err = tx.QueryContext(ctx, `
			SELECT id, user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context, color, note, sync_seq, created_at, updated_at
			FROM entry_annotations
			WHERE user_id = ? AND sync_seq > ? AND sync_seq <= ?
			ORDER BY sync_seq ASC, id ASC
		`, userID, sinceSeq, res.NextSeq)
	}
	if err != nil {
		return nil, err
	}
	for annRows.Next() {
		var a EntryAnnotation
		if scanErr := annRows.Scan(
			&a.ID, &a.UserID, &a.EntryID, &a.ViewMode, &a.QuoteText,
			&a.PrefixContext, &a.SuffixContext, &a.Color, &a.Note, &a.SyncSeq, &a.CreatedAt, &a.UpdatedAt,
		); scanErr != nil {
			annRows.Close()
			return nil, scanErr
		}
		res.Annotations = append(res.Annotations, a)
	}
	annRows.Close()
	if err := annRows.Err(); err != nil {
		return nil, err
	}
	if len(res.Annotations) > 0 {
		annIDs := make([]int64, len(res.Annotations))
		for i := range res.Annotations {
			annIDs[i] = res.Annotations[i].ID
			res.Annotations[i].Comments = []AnnotationComment{}
		}
		commentMap, cErr := loadCommentsForAnnotationsQuery(ctx, tx, annIDs)
		if cErr != nil {
			return nil, cErr
		}
		for i := range res.Annotations {
			if comments, ok := commentMap[res.Annotations[i].ID]; ok {
				res.Annotations[i].Comments = comments
			}
		}
	}

	delAnnRows, err := tx.QueryContext(ctx, `
		SELECT annotation_id
		FROM deleted_annotations
		WHERE user_id = ? AND sync_seq > ? AND sync_seq <= ?
		ORDER BY sync_seq ASC, annotation_id ASC
	`, userID, sinceSeq, res.NextSeq)
	if err != nil {
		return nil, err
	}
	for delAnnRows.Next() {
		var aid int64
		if scanErr := delAnnRows.Scan(&aid); scanErr != nil {
			delAnnRows.Close()
			return nil, scanErr
		}
		res.DeletedAnnotationIDs = append(res.DeletedAnnotationIDs, aid)
	}
	delAnnRows.Close()
	if err := delAnnRows.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

// SyncMutationInput describes one offline client mutation replayed against the server.
type SyncMutationInput struct {
	ClientMutationID string `json:"client_mutation_id"`
	Op               string `json:"op"`
	EntryID          int64  `json:"entry_id"`
	TagID            int64  `json:"tag_id"`
	Value            *bool  `json:"value"`
	Scope            string `json:"scope"`
	TargetID         int64  `json:"target_id"`
	ClientTS         string `json:"client_ts"`
}

// SyncMutationResult captures the outcome of one replayed offline mutation.
type SyncMutationResult struct {
	ClientMutationID string `json:"client_mutation_id"`
	OK               bool   `json:"ok"`
	SyncSeq          int64  `json:"sync_seq,omitempty"`
	ConflictSkipped  bool   `json:"conflict_skipped,omitempty"`
	Error            string `json:"error,omitempty"`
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

// ApplySyncMutations executes a batch of offline client mutations atomically for userID.
func (s *Store) ApplySyncMutations(
	ctx context.Context,
	userID int64,
	mutations []SyncMutationInput,
	now time.Time,
	parseClientTS func(raw string, now time.Time) time.Time,
) ([]SyncMutationResult, int64, []int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	results := make([]SyncMutationResult, 0, len(mutations))
	var archiveCandidates []int64

	for _, m := range mutations {
		resItem := SyncMutationResult{ClientMutationID: m.ClientMutationID}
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
				userID, mutID,
			).Scan(&existingSeq)
			if err == nil {
				resItem.OK = true
				resItem.SyncSeq = existingSeq
				results = append(results, resItem)
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return nil, 0, nil, err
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
				m.EntryID, userID,
			).Scan(&existingRead, &readUpdatedAt)
			if errors.Is(err, sql.ErrNoRows) {
				resItem.Error = "entry not found"
				results = append(results, resItem)
				continue
			}
			if err != nil {
				return nil, 0, nil, err
			}
			effTS := parseClientTS(m.ClientTS, now)
			if readUpdatedAt.Valid && effTS.Before(readUpdatedAt.Time.UTC()) {
				resItem.OK = true
				resItem.ConflictSkipped = true
			} else {
				valInt := boolToInt(*m.Value)
				if existingRead != valInt {
					if _, err := tx.ExecContext(ctx,
						`UPDATE entries SET is_read = ?, read_updated_at = ? WHERE id = ? AND user_id = ?`,
						valInt, effTS, m.EntryID, userID,
					); err != nil {
						return nil, 0, nil, err
					}
					seq, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{m.EntryID})
					if err != nil {
						return nil, 0, nil, err
					}
					resItem.SyncSeq = seq
				} else if !readUpdatedAt.Valid || effTS.After(readUpdatedAt.Time.UTC()) {
					if _, err := tx.ExecContext(ctx,
						`UPDATE entries SET read_updated_at = ? WHERE id = ? AND user_id = ?`,
						effTS, m.EntryID, userID,
					); err != nil {
						return nil, 0, nil, err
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
				m.EntryID, userID,
			).Scan(&existingRL, &rlUpdatedAt)
			if errors.Is(err, sql.ErrNoRows) {
				resItem.Error = "entry not found"
				results = append(results, resItem)
				continue
			}
			if err != nil {
				return nil, 0, nil, err
			}
			effTS := parseClientTS(m.ClientTS, now)
			if rlUpdatedAt.Valid && effTS.Before(rlUpdatedAt.Time.UTC()) {
				resItem.OK = true
				resItem.ConflictSkipped = true
			} else {
				valInt := boolToInt(*m.Value)
				if existingRL != valInt {
					if _, err := tx.ExecContext(ctx,
						`UPDATE entries SET is_read_later = ?, read_later_updated_at = ? WHERE id = ? AND user_id = ?`,
						valInt, effTS, m.EntryID, userID,
					); err != nil {
						return nil, 0, nil, err
					}
					seq, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{m.EntryID})
					if err != nil {
						return nil, 0, nil, err
					}
					resItem.SyncSeq = seq
					if *m.Value {
						archiveCandidates = append(archiveCandidates, m.EntryID)
					}
				} else if !rlUpdatedAt.Valid || effTS.After(rlUpdatedAt.Time.UTC()) {
					if _, err := tx.ExecContext(ctx,
						`UPDATE entries SET read_later_updated_at = ? WHERE id = ? AND user_id = ?`,
						effTS, m.EntryID, userID,
					); err != nil {
						return nil, 0, nil, err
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
			ownedEntry, err := entryOwnedInTx(ctx, tx, userID, m.EntryID)
			if err != nil {
				return nil, 0, nil, err
			}
			if !ownedEntry {
				resItem.Error = "entry not found"
				results = append(results, resItem)
				continue
			}
			ownedTag, err := tagOwnedInTx(ctx, tx, userID, m.TagID)
			if err != nil {
				return nil, 0, nil, err
			}
			if !ownedTag {
				resItem.Error = "tag not found"
				results = append(results, resItem)
				continue
			}
			insRes, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, m.EntryID, m.TagID)
			if err != nil {
				return nil, 0, nil, err
			}
			if n, _ := insRes.RowsAffected(); n > 0 {
				seq, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{m.EntryID})
				if err != nil {
					return nil, 0, nil, err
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
			ownedEntry, err := entryOwnedInTx(ctx, tx, userID, m.EntryID)
			if err != nil {
				return nil, 0, nil, err
			}
			if !ownedEntry {
				resItem.Error = "entry not found"
				results = append(results, resItem)
				continue
			}
			delRes, err := tx.ExecContext(ctx, `DELETE FROM entry_tags WHERE entry_id = ? AND tag_id = ?`, m.EntryID, m.TagID)
			if err != nil {
				return nil, 0, nil, err
			}
			if n, _ := delRes.RowsAffected(); n > 0 {
				seq, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{m.EntryID})
				if err != nil {
					return nil, 0, nil, err
				}
				resItem.SyncSeq = seq
			}
			resItem.OK = true

		case "mark_scope_read":
			switch m.Scope {
			case "", "all", "pinned", "archived", "read_later", "feed", "folder", "tag":
				var mrOpts MarkReadOptions
				if strings.TrimSpace(m.ClientTS) != "" {
					effTS := parseClientTS(m.ClientTS, now)
					mrOpts.Before = &effTS
					// Preserve offline client_ts LWW write semantics for sync/mutations.
					mrOpts.WriteReadUpdatedAt = &effTS
				}
				mrRes, err := MarkReadTx(ctx, tx, userID, nil, m.Scope, m.TargetID, mrOpts)
				if err != nil {
					return nil, 0, nil, err
				}
				resItem.OK = true
				resItem.SyncSeq = mrRes.LastSeq
			default:
				resItem.Error = "unsupported scope"
			}

		default:
			resItem.Error = "unsupported op"
		}
		if resItem.OK && mutID != "" {
			if _, err := tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO processed_mutations(user_id, client_mutation_id, sync_seq, processed_at) VALUES (?, ?, ?, ?)`,
				userID, mutID, resItem.SyncSeq, now,
			); err != nil {
				return nil, 0, nil, err
			}
		}
		results = append(results, resItem)
	}

	var latestSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM sync_meta WHERE key = 'last_seq'), 0)`).Scan(&latestSeq); err != nil {
		return nil, 0, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, nil, err
	}
	return results, latestSeq, archiveCandidates, nil
}
