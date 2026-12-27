package db

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// UserRetentionPolicy describes the effective cache retention window for a user.
type UserRetentionPolicy struct {
	GlobalReadDays      int `json:"global_read_days"`
	GlobalUnreadDays    int `json:"global_unread_days"`
	MaxDays             int `json:"max_days"`
	EffectiveReadDays   int `json:"effective_read_days"`
	EffectiveUnreadDays int `json:"effective_unread_days"`
}

func clampRetentionDays(globalDays int, userVal string, maxCap int) int {
	effective := globalDays
	if trimmed := strings.TrimSpace(userVal); trimmed != "" {
		if parsed, err := strconv.Atoi(trimmed); err == nil && parsed >= 0 {
			effective = parsed
		}
	}
	if maxCap > 0 && (effective == 0 || effective > maxCap) {
		return maxCap
	}
	return effective
}

// ResolveUserRetentionPolicy computes effective read/unread retention days for userID, falling back to globals and clamping to admin max_user_retention_days.
func (s *Store) ResolveUserRetentionPolicy(ctx context.Context, userID int64) (UserRetentionPolicy, error) {
	globalMap, err := s.GetGlobalSettings(ctx)
	if err != nil {
		return UserRetentionPolicy{}, err
	}
	userMap, err := s.GetUserSettings(ctx, userID)
	if err != nil {
		return UserRetentionPolicy{}, err
	}
	globalRead, _ := strconv.Atoi(globalMap["retention_days"])
	globalUnread, _ := strconv.Atoi(globalMap["unread_retention_days"])
	maxCap, _ := strconv.Atoi(globalMap["max_user_retention_days"])

	return UserRetentionPolicy{
		GlobalReadDays:      globalRead,
		GlobalUnreadDays:    globalUnread,
		MaxDays:             maxCap,
		EffectiveReadDays:   clampRetentionDays(globalRead, userMap["user_retention_days"], maxCap),
		EffectiveUnreadDays: clampRetentionDays(globalUnread, userMap["user_unread_retention_days"], maxCap),
	}, nil
}

// PruneOldEntries deletes expired ordinary read and unread entries (never deleting read-later, tagged, or media-pinned entries),
// then deletes any unreferenced local assets and runs incremental vacuum + optimize.
func (s *Store) PruneOldEntries(ctx context.Context, readRetentionDays, unreadRetentionDays int) (int64, int, error) {
	return s.pruneOldEntriesFiltered(ctx, 0, readRetentionDays, unreadRetentionDays, true)
}

// PruneOldEntriesForUser prunes expired ordinary entries strictly for userID using the given day thresholds.
func (s *Store) PruneOldEntriesForUser(ctx context.Context, userID int64, readRetentionDays, unreadRetentionDays int) (int64, int, error) {
	if userID <= 0 {
		return 0, 0, fmt.Errorf("user_id is required")
	}
	return s.pruneOldEntriesFiltered(ctx, userID, readRetentionDays, unreadRetentionDays, true)
}

// PruneOldEntriesForAllUsers resolves each user's retention policy (including admin cap) and prunes expired ordinary entries per user.
func (s *Store) PruneOldEntriesForAllUsers(ctx context.Context) (int64, int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM users ORDER BY id ASC`)
	if err != nil {
		return 0, 0, err
	}
	var userIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, 0, err
		}
		userIDs = append(userIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	var totalDeleted int64
	var totalAssets int
	for _, uid := range userIDs {
		policy, err := s.ResolveUserRetentionPolicy(ctx, uid)
		if err != nil {
			return totalDeleted, totalAssets, err
		}
		del, assets, err := s.pruneOldEntriesFiltered(ctx, uid, policy.EffectiveReadDays, policy.EffectiveUnreadDays, false)
		if err != nil {
			return totalDeleted, totalAssets, err
		}
		totalDeleted += del
		totalAssets += assets
	}
	if totalDeleted > 0 {
		_, _ = s.DB.ExecContext(ctx, `PRAGMA incremental_vacuum(200)`)
		_, _ = s.DB.ExecContext(ctx, `PRAGMA optimize`)
	}
	return totalDeleted, totalAssets, nil
}

func (s *Store) pruneOldEntriesFiltered(ctx context.Context, userID int64, readRetentionDays, unreadRetentionDays int, runVacuum bool) (int64, int, error) {
	if readRetentionDays <= 0 && unreadRetentionDays <= 0 {
		return 0, 0, nil
	}
	now := time.Now().UTC()
	var clauses []string
	var args []any
	if readRetentionDays > 0 {
		clauses = append(clauses, `(is_read = 1 AND published_at < ?)`)
		args = append(args, now.AddDate(0, 0, -readRetentionDays))
	}
	if unreadRetentionDays > 0 {
		clauses = append(clauses, `(is_read = 0 AND published_at < ?)`)
		args = append(args, now.AddDate(0, 0, -unreadRetentionDays))
	}

	userFilter := ""
	if userID > 0 {
		userFilter = "user_id = ? AND "
		args = append([]any{userID}, args...)
	}

	query := fmt.Sprintf(`
		SELECT id, user_id, feed_id, guid, content_html, fulltext_html, thumbnail_url FROM entries
		WHERE %sis_read_later = 0
		  AND is_media_pinned = 0
		  AND id NOT IN (SELECT entry_id FROM entry_tags)
		  AND id NOT IN (SELECT entry_id FROM entry_annotations)
		  AND id NOT IN (SELECT source_entry_id FROM entry_links)
		  AND id NOT IN (SELECT target_entry_id FROM entry_links)
		  AND (%s)
	`, userFilter, strings.Join(clauses, " OR "))

	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, 0, err
	}
	type pruneCandidate struct {
		id     int64
		userID int64
		feedID sql.NullInt64
		guid   string
	}
	var candidates []pruneCandidate
	var assets AssetPathCollector
	for rows.Next() {
		var c pruneCandidate
		var cHTML, fHTML, thumb string
		if err := rows.Scan(&c.id, &c.userID, &c.feedID, &c.guid, &cHTML, &fHTML, &thumb); err != nil {
			rows.Close()
			return 0, 0, err
		}
		candidates = append(candidates, c)
		assets.Add(cHTML, fHTML, thumb)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	if len(candidates) == 0 {
		return 0, 0, nil
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var deleted int64
	var deletedRefs []DeletedEntryRef
	for _, c := range candidates {
		res, err := tx.ExecContext(ctx, `
			DELETE FROM entries
			WHERE id = ?
			  AND is_read_later = 0
			  AND is_media_pinned = 0
			  AND id NOT IN (SELECT entry_id FROM entry_tags)
			  AND id NOT IN (SELECT entry_id FROM entry_annotations)
			  AND id NOT IN (SELECT source_entry_id FROM entry_links)
			  AND id NOT IN (SELECT target_entry_id FROM entry_links)
		`, c.id)
		if err != nil {
			return 0, 0, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			continue
		}
		deleted += n
		if c.feedID.Valid && c.feedID.Int64 > 0 && strings.TrimSpace(c.guid) != "" {
			if _, err := tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO pruned_entry_guids(feed_id, guid) VALUES (?, ?)`,
				c.feedID.Int64, strings.TrimSpace(c.guid),
			); err != nil {
				return 0, 0, err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM entries_fts WHERE rowid = ?`, c.id); err != nil {
			return 0, 0, err
		}
		deletedRefs = append(deletedRefs, DeletedEntryRef{UserID: c.userID, EntryID: c.id})
	}
	if _, err := RecordDeletedEntriesTx(ctx, tx, deletedRefs); err != nil {
		return 0, 0, err
	}
	// Bound pruned_entry_guids growth so long-running NAS instances don't accumulate tombstones forever.
	tombstoneDays := readRetentionDays * 3
	if unreadRetentionDays*3 > tombstoneDays {
		tombstoneDays = unreadRetentionDays * 3
	}
	if tombstoneDays < 180 {
		tombstoneDays = 180
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM pruned_entry_guids WHERE pruned_at < datetime('now', ?)`,
		fmt.Sprintf("-%d days", tombstoneDays),
	); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	removedAssets := s.CleanupUnreferencedAssets(ctx, assets.Paths())
	if runVacuum && deleted > 0 {
		_, _ = s.DB.ExecContext(ctx, `PRAGMA incremental_vacuum(200)`)
		_, _ = s.DB.ExecContext(ctx, `PRAGMA optimize`)
	}
	return deleted, removedAssets, nil
}

func (s *Store) ListPrunedGUIDsForFeed(ctx context.Context, feedID int64) (map[string]struct{}, error) {
	out := make(map[string]struct{})
	if s == nil || s.DB == nil || feedID <= 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT guid FROM pruned_entry_guids WHERE feed_id = ?`, feedID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var guid string
		if scanErr := rows.Scan(&guid); scanErr != nil {
			return out, scanErr
		}
		if guid != "" {
			out[guid] = struct{}{}
		}
	}
	return out, rows.Err()
}
