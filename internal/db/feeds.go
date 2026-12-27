package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

func CanonicalFeedURLKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return trimmed
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	if scheme == "http" && strings.HasSuffix(host, ":80") {
		host = strings.TrimSuffix(host, ":80")
	} else if scheme == "https" && strings.HasSuffix(host, ":443") {
		host = strings.TrimSuffix(host, ":443")
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	var b strings.Builder
	b.WriteString(scheme)
	b.WriteString("://")
	b.WriteString(host)
	b.WriteString(path)
	if u.RawQuery != "" {
		b.WriteByte('?')
		b.WriteString(u.RawQuery)
	}
	return b.String()
}

// UnsubscribedFeedRecord captures a previously unsubscribed feed URL for deferred OPML import prompts.
type UnsubscribedFeedRecord struct {
	CanonicalURL   string
	FeedURL        string
	Title          string
	CleanupMode    string
	UnsubscribedAt time.Time
}

func recordUnsubscribedFeedTx(ctx context.Context, tx *sql.Tx, userID int64, feedURL, title, cleanupMode string) error {
	canon := CanonicalFeedURLKey(feedURL)
	if userID <= 0 || canon == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO unsubscribed_feed_history(user_id, canonical_url, feed_url, title, cleanup_mode, unsubscribed_at)
		VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, canonical_url) DO UPDATE SET
			feed_url = excluded.feed_url,
			title = CASE WHEN excluded.title != '' THEN excluded.title ELSE unsubscribed_feed_history.title END,
			cleanup_mode = excluded.cleanup_mode,
			unsubscribed_at = CURRENT_TIMESTAMP
	`, userID, canon, feedURL, strings.TrimSpace(title), cleanupMode)
	return err
}

// ClearUnsubscribedFeedHistory removes feedURL from a user's unsubscribed history once re-subscribed.
func (s *Store) ClearUnsubscribedFeedHistory(ctx context.Context, userID int64, feedURL string) error {
	canon := CanonicalFeedURLKey(feedURL)
	if userID <= 0 || canon == "" {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM unsubscribed_feed_history WHERE user_id = ? AND canonical_url = ?`, userID, canon)
	return err
}

// ListUnsubscribedFeedHistory returns a map keyed by canonical feed URL for userID.
func (s *Store) ListUnsubscribedFeedHistory(ctx context.Context, userID int64) (map[string]UnsubscribedFeedRecord, error) {
	out := make(map[string]UnsubscribedFeedRecord)
	if userID <= 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT canonical_url, feed_url, title, cleanup_mode, unsubscribed_at
		FROM unsubscribed_feed_history
		WHERE user_id = ?
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var rec UnsubscribedFeedRecord
		if err := rows.Scan(&rec.CanonicalURL, &rec.FeedURL, &rec.Title, &rec.CleanupMode, &rec.UnsubscribedAt); err != nil {
			return nil, err
		}
		out[rec.CanonicalURL] = rec
	}
	return out, rows.Err()
}

// DeleteFeedPreservingProtected deletes a user's feed and its unprotected entries while keeping saved/tagged/fulltext/archived entries intact.
func (s *Store) DeleteFeedPreservingProtected(ctx context.Context, userID, feedID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var feedTitle, feedURL string
	if err := tx.QueryRowContext(ctx, `SELECT title, feed_url FROM feeds WHERE id = ? AND user_id = ?`, feedID, userID).Scan(&feedTitle, &feedURL); err != nil {
		return err
	}

	protRows, err := tx.QueryContext(ctx, `
		SELECT id FROM entries
		WHERE feed_id = ? AND user_id = ?
		  AND (
			is_read_later = 1
			OR is_media_pinned = 1
			OR id IN (SELECT entry_id FROM entry_tags)
			OR id IN (SELECT entry_id FROM entry_annotations)
			OR id IN (SELECT source_entry_id FROM entry_links)
			OR id IN (SELECT target_entry_id FROM entry_links)
		  )
		ORDER BY id ASC
	`, feedID, userID)
	if err != nil {
		return err
	}
	var protectedIDs []int64
	for protRows.Next() {
		var id int64
		if err := protRows.Scan(&id); err != nil {
			protRows.Close()
			return err
		}
		protectedIDs = append(protectedIDs, id)
	}
	protRows.Close()
	if err := protRows.Err(); err != nil {
		return err
	}

	if len(protectedIDs) > 0 {
		firstSeq, err := NextSyncSeqTx(ctx, tx, int64(len(protectedIDs)))
		if err != nil {
			return err
		}
		protStmt, err := tx.PrepareContext(ctx, `
			UPDATE entries
			SET feed_title_snapshot = CASE WHEN feed_title_snapshot = '' THEN ? ELSE feed_title_snapshot END,
			    feed_id = NULL,
			    sync_seq = ?,
			    updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND user_id = ?
		`)
		if err != nil {
			return err
		}
		for i, id := range protectedIDs {
			if _, err := protStmt.ExecContext(ctx, feedTitle, firstSeq+int64(i), id, userID); err != nil {
				protStmt.Close()
				return err
			}
		}
		protStmt.Close()

		// Bump sync_seq for annotations attached to preserved entries in chunks to stay below SQLite's bind variable limit.
		const chunkSize = 500
		var annIDs []int64
		for start := 0; start < len(protectedIDs); start += chunkSize {
			end := start + chunkSize
			if end > len(protectedIDs) {
				end = len(protectedIDs)
			}
			batch := protectedIDs[start:end]
			placeholders := strings.TrimRight(strings.Repeat("?,", len(batch)), ",")
			annArgs := make([]any, 0, len(batch)+1)
			annArgs = append(annArgs, userID)
			for _, id := range batch {
				annArgs = append(annArgs, id)
			}
			annRows, err := tx.QueryContext(ctx, fmt.Sprintf(`
				SELECT id FROM entry_annotations
				WHERE user_id = ? AND entry_id IN (%s)
				ORDER BY id ASC
			`, placeholders), annArgs...)
			if err != nil {
				return err
			}
			for annRows.Next() {
				var aid int64
				if err := annRows.Scan(&aid); err != nil {
					annRows.Close()
					return err
				}
				annIDs = append(annIDs, aid)
			}
			annRows.Close()
			if err := annRows.Err(); err != nil {
				return err
			}
		}
		if len(annIDs) > 0 {
			firstAnnSeq, err := NextSyncSeqTx(ctx, tx, int64(len(annIDs)))
			if err != nil {
				return err
			}
			annStmt, err := tx.PrepareContext(ctx, `
				UPDATE entry_annotations
				SET sync_seq = ?, updated_at = CURRENT_TIMESTAMP
				WHERE id = ? AND user_id = ?
			`)
			if err != nil {
				return err
			}
			for i, aid := range annIDs {
				if _, err := annStmt.ExecContext(ctx, firstAnnSeq+int64(i), aid, userID); err != nil {
					annStmt.Close()
					return err
				}
			}
			annStmt.Close()
		}
	}

	assets, err := deleteFeedEntriesTx(ctx, tx, userID, feedID)
	if err != nil {
		return err
	}

	if err := recordUnsubscribedFeedTx(ctx, tx, userID, feedURL, feedTitle, "unprotected"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM feeds WHERE id = ? AND user_id = ?`, feedID, userID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.CleanupUnreferencedAssets(ctx, assets)
	return nil
}

func deleteFeedEntriesTx(ctx context.Context, tx *sql.Tx, userID, feedID int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, content_html, fulltext_html, thumbnail_url FROM entries WHERE feed_id = ? AND user_id = ?`, feedID, userID)
	if err != nil {
		return nil, err
	}
	var delIDs []int64
	var assets AssetPathCollector
	for rows.Next() {
		var id int64
		var cHTML, fHTML, thumb string
		if err := rows.Scan(&id, &cHTML, &fHTML, &thumb); err != nil {
			rows.Close()
			return nil, err
		}
		delIDs = append(delIDs, id)
		assets.Add(cHTML, fHTML, thumb)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var deletedRefs []DeletedEntryRef
	for _, id := range delIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM entries_fts WHERE rowid = ?`, id); err != nil {
			return nil, err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM entries WHERE id = ? AND user_id = ?`, id, userID)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deletedRefs = append(deletedRefs, DeletedEntryRef{UserID: userID, EntryID: id})
		}
	}
	if _, err := RecordDeletedEntriesTx(ctx, tx, deletedRefs); err != nil {
		return nil, err
	}
	return assets.Paths(), nil
}

// UnsubscribeFeedKeepData marks a feed unsubscribed while preserving all historical entries and assets.
func (s *Store) UnsubscribeFeedKeepData(ctx context.Context, userID, feedID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var feedTitle, feedURL string
	if err := tx.QueryRowContext(ctx, `SELECT title, feed_url FROM feeds WHERE id = ? AND user_id = ?`, feedID, userID).Scan(&feedTitle, &feedURL); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE feeds
		SET unsubscribed_at = COALESCE(unsubscribed_at, CURRENT_TIMESTAMP),
		    archived_at = NULL,
		    is_pinned = 0,
		    next_fetch_at = NULL,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ?
	`, feedID, userID); err != nil {
		return err
	}
	if err := recordUnsubscribedFeedTx(ctx, tx, userID, feedURL, feedTitle, "none"); err != nil {
		return err
	}
	return tx.Commit()
}

// RestoreUnsubscribedFeed reactivates an unsubscribed feed with all preserved historical entries intact.
func (s *Store) RestoreUnsubscribedFeed(ctx context.Context, userID, feedID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var feedURL string
	if err := tx.QueryRowContext(ctx, `SELECT feed_url FROM feeds WHERE id = ? AND user_id = ? AND unsubscribed_at IS NOT NULL`, feedID, userID).Scan(&feedURL); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE feeds
		SET unsubscribed_at = NULL,
		    archived_at = NULL,
		    next_fetch_at = NULL,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ? AND unsubscribed_at IS NOT NULL
	`, feedID, userID); err != nil {
		return err
	}
	if canon := CanonicalFeedURLKey(feedURL); canon != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM unsubscribed_feed_history WHERE user_id = ? AND canonical_url = ?`, userID, canon); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteFeedAndAllEntries deletes a feed and every entry belonging to it (including protected ones), recording tombstones and reclaiming assets.
func (s *Store) DeleteFeedAndAllEntries(ctx context.Context, userID, feedID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var feedTitle, feedURL string
	if err := tx.QueryRowContext(ctx, `SELECT title, feed_url FROM feeds WHERE id = ? AND user_id = ?`, feedID, userID).Scan(&feedTitle, &feedURL); err != nil {
		return err
	}

	annRows, err := tx.QueryContext(ctx, `
		SELECT id FROM entry_annotations
		WHERE user_id = ? AND entry_id IN (SELECT id FROM entries WHERE feed_id = ? AND user_id = ?)
		ORDER BY id ASC
	`, userID, feedID, userID)
	if err != nil {
		return err
	}
	var annIDs []int64
	for annRows.Next() {
		var aid int64
		if scanErr := annRows.Scan(&aid); scanErr != nil {
			annRows.Close()
			return scanErr
		}
		annIDs = append(annIDs, aid)
	}
	annRows.Close()
	if err := annRows.Err(); err != nil {
		return err
	}
	if len(annIDs) > 0 {
		if _, err := RecordDeletedAnnotationsTx(ctx, tx, userID, annIDs); err != nil {
			return err
		}
	}

	assets, err := deleteFeedEntriesTx(ctx, tx, userID, feedID)
	if err != nil {
		return err
	}

	if err := recordUnsubscribedFeedTx(ctx, tx, userID, feedURL, feedTitle, "all"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM feeds WHERE id = ? AND user_id = ?`, feedID, userID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.CleanupUnreferencedAssets(ctx, assets)
	return nil
}

// DeleteUserAndCleanupFTS deletes a user account, all its FTS5 entries, cascades owned rows, and reclaims unreferenced assets.
func (s *Store) DeleteUserAndCleanupFTS(ctx context.Context, userID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var role string
	if err := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id = ?`, userID).Scan(&role); err != nil {
		return err
	}
	if role == "admin" {
		return ErrProtectedAdmin
	}

	rows, err := tx.QueryContext(ctx, `SELECT id, content_html, fulltext_html, thumbnail_url FROM entries WHERE user_id = ?`, userID)
	if err != nil {
		return err
	}
	var entryIDs []int64
	var assets AssetPathCollector
	for rows.Next() {
		var id int64
		var cHTML, fHTML, thumb string
		if err := rows.Scan(&id, &cHTML, &fHTML, &thumb); err != nil {
			rows.Close()
			return err
		}
		entryIDs = append(entryIDs, id)
		assets.Add(cHTML, fHTML, thumb)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, eid := range entryIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM entries_fts WHERE rowid = ?`, eid); err != nil {
			return err
		}
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ? AND role != 'admin'`, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.CleanupUnreferencedAssets(ctx, assets.Paths())
	return nil
}

// Folder represents a subscription folder.
type Folder struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Name      string    `json:"name"`
	SortOrder int       `json:"sort_order"`
	CreatedAt time.Time `json:"created_at"`
}

// Feed represents an RSS/Atom/JSON subscription.
type Feed struct {
	ID                 int64      `json:"id"`
	PublicID           string     `json:"public_id,omitempty"`
	UserID             int64      `json:"user_id"`
	FolderID           *int64     `json:"folder_id"`
	Title              string     `json:"title"`
	FeedURL            string     `json:"feed_url"`
	SiteURL            string     `json:"site_url"`
	Description        string     `json:"description"`
	IconURL            string     `json:"icon_url"`
	ETag               string     `json:"etag,omitempty"`
	LastModified       string     `json:"last_modified,omitempty"`
	AutoFulltext       bool       `json:"auto_fulltext"`
	UseProxy           bool       `json:"use_proxy"`
	DefaultView        string     `json:"default_view"`
	MarginNotesMode    string     `json:"margin_notes_mode"`
	IsPinned           bool       `json:"is_pinned"`
	IsArchived         bool       `json:"is_archived"`
	ArchivedAt         *time.Time `json:"archived_at,omitempty"`
	RefreshIntervalMin int        `json:"refresh_interval_min"`
	LastFetchedAt      *time.Time `json:"last_fetched_at"`
	NextFetchAt        *time.Time `json:"next_fetch_at"`
	LastError          string     `json:"last_error"`
	ErrorCount         int        `json:"error_count"`
	ScraperSelector    string     `json:"scraper_selector"`
	UserAgent          string     `json:"user_agent"`
	RequestCookie      string     `json:"-"`
	HasCookie          bool       `json:"has_cookie"`
	UnreadCount        int        `json:"unread_count"`
	EntryCount         int        `json:"entry_count,omitempty"`
	ArchiveRulesCount  int        `json:"archive_rules_count,omitempty"`
	ArchivedEntryCount int        `json:"archived_entry_count,omitempty"`
	UnsubscribedAt     *time.Time `json:"unsubscribed_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// FeedListCounts holds the global unread/saved counters returned alongside the feeds list.
type FeedListCounts struct {
	TotalUnread    int
	ReadLaterCount int
	PinnedUnread   int
}

// FeedCreateParams carries validated values for inserting or reactivating a subscription feed.
type FeedCreateParams struct {
	FolderID           *int64
	Title              string
	FeedURL            string
	SiteURL            string
	AutoFulltext       bool
	UseProxy           bool
	DefaultView        string
	MarginNotesMode    string
	RefreshIntervalMin int
	ScraperSelector    string
	UserAgent          string
	RequestCookie      string
}

// FeedPatch carries optional field updates for an existing feed.
type FeedPatch struct {
	Title              *string
	FolderID           *int64
	ClearFolder        bool
	AutoFulltext       *bool
	UseProxy           *bool
	DefaultView        *string
	MarginNotesMode    *string
	IsPinned           *bool
	IsArchived         *bool
	RefreshIntervalMin *int
	ScraperSelector    *string
	UserAgent          *string
	RequestCookie      *string
	ClearCookie        bool
}

// FeedMatch holds canonical duplicate lookup results for a user's feeds.
type FeedMatch struct {
	ID             int64
	ArchivedAt     sql.NullTime
	UnsubscribedAt sql.NullTime
}

// FeedFetchParams holds per-feed HTTP/scraper settings used during fulltext or media fetching.
type FeedFetchParams struct {
	UseProxy        bool
	ScraperSelector string
	UserAgent       string
	RequestCookie   string
	FeedURL         string
	SiteURL         string
}

// ResubscribeItem describes one validated feed candidate in a batch resubscribe operation.
type ResubscribeItem struct {
	FeedURL    string
	CanonKey   string
	Title      string
	SiteURL    string
	FolderName string
}

// ResubscribeResult summarizes the outcome of a batch resubscribe transaction.
type ResubscribeResult struct {
	Imported int
	Restored int
	Skipped  int
	FeedIDs  []int64
}

// RecoveryFeedCandidate identifies an active feed targeted during unified recovery.
type RecoveryFeedCandidate struct {
	ID    int64
	Title string
}

// RecoveryMediaCandidate carries columns needed to detect unarchived external media during recovery.
type RecoveryMediaCandidate struct {
	EntryID      int64
	ContentHTML  string
	FulltextHTML string
	ThumbnailURL string
	UseProxy     bool
}

// MCPFeedItem represents a compact user-scoped feed row exposed by the MCP list_feeds tool.
type MCPFeedItem struct {
	ID          int64  `json:"id"`
	FolderID    *int64 `json:"folder_id,omitempty"`
	FolderName  string `json:"folder_name,omitempty"`
	Title       string `json:"title"`
	FeedURL     string `json:"feed_url"`
	SiteURL     string `json:"site_url,omitempty"`
	IsPinned    bool   `json:"is_pinned"`
	IsArchived  bool   `json:"is_archived"`
	UnreadCount int    `json:"unread_count"`
}

// ListMCPFeeds returns active non-virtual feeds owned by userID with optional archived and folder filters.
func (s *Store) ListMCPFeeds(ctx context.Context, userID int64, includeArchived bool, folderID int64) ([]MCPFeedItem, error) {
	var conds []string
	var qArgs []any
	conds = append(conds, "f.user_id = ?", "f.unsubscribed_at IS NULL", ExcludeVirtualFeedAliasSQL)
	qArgs = append(qArgs, userID)
	if !includeArchived {
		conds = append(conds, "f.archived_at IS NULL")
	}
	if folderID > 0 {
		conds = append(conds, "f.folder_id = ?")
		qArgs = append(qArgs, folderID)
	}

	rows, err := s.readDB().QueryContext(ctx, `
		SELECT f.id, f.folder_id, COALESCE(fl.name, ''), f.title, f.feed_url, f.site_url,
		       f.is_pinned, f.archived_at IS NOT NULL,
		       COALESCE((SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0 AND e.archived_at IS NULL), 0) AS unread_count
		FROM feeds f
		LEFT JOIN folders fl ON fl.id = f.folder_id AND fl.user_id = f.user_id
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY f.is_pinned DESC, f.title COLLATE NOCASE ASC
	`, qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	feeds := []MCPFeedItem{}
	for rows.Next() {
		var item MCPFeedItem
		var fid sql.NullInt64
		var pinned, archived int
		if err := rows.Scan(&item.ID, &fid, &item.FolderName, &item.Title, &item.FeedURL, &item.SiteURL, &pinned, &archived, &item.UnreadCount); err != nil {
			return nil, err
		}
		if fid.Valid {
			v := fid.Int64
			item.FolderID = &v
		}
		item.IsPinned = pinned != 0
		item.IsArchived = archived != 0
		feeds = append(feeds, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return feeds, nil
}

// DiagnosticFeedError captures sanitized metadata for a failing feed in diagnostics bundles.
type DiagnosticFeedError struct {
	ID            int64
	Title         string
	FeedURL       string
	ErrorCount    int
	LastError     string
	LastFetchedAt *time.Time
	NextFetchAt   *time.Time
}

// ListFoldersForUser lists all folders belonging to userID in display order.
func (s *Store) ListFoldersForUser(ctx context.Context, userID int64) ([]Folder, error) {
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id, user_id, name, sort_order, created_at
		FROM folders WHERE user_id = ?
		ORDER BY sort_order ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Folder{}
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.ID, &f.UserID, &f.Name, &f.SortOrder, &f.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

// FolderOwnedByUser reports whether folderID belongs to userID.
func (s *Store) FolderOwnedByUser(ctx context.Context, userID, folderID int64) (bool, error) {
	var owned int
	err := s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM folders WHERE id = ? AND user_id = ?`, folderID, userID).Scan(&owned)
	if err != nil {
		return false, err
	}
	return owned > 0, nil
}

// CreateFolder inserts a new folder owned by userID and returns the created record.
func (s *Store) CreateFolder(ctx context.Context, userID int64, name string, sortOrder int) (*Folder, error) {
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO folders(user_id, name, sort_order) VALUES (?, ?, ?)`,
		userID, name, sortOrder,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	var f Folder
	if err := s.DB.QueryRowContext(ctx,
		`SELECT id, user_id, name, sort_order, created_at FROM folders WHERE id = ? AND user_id = ?`,
		id, userID,
	).Scan(&f.ID, &f.UserID, &f.Name, &f.SortOrder, &f.CreatedAt); err != nil {
		return nil, err
	}
	return &f, nil
}

// UpdateFolder updates optional fields on a user's folder and returns the updated record.
// ErrFolderNameConflict distinguishes a unique-name failure from other errors.
var ErrFolderNameConflict = errors.New("folder name conflict")

func (s *Store) UpdateFolder(ctx context.Context, userID, folderID int64, name *string, sortOrder *int) (*Folder, error) {
	if name != nil {
		if _, err := s.DB.ExecContext(ctx, `UPDATE folders SET name = ? WHERE id = ? AND user_id = ?`, *name, folderID, userID); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return nil, fmt.Errorf("%w: %v", ErrFolderNameConflict, err)
			}
			return nil, err
		}
	}
	if sortOrder != nil {
		if _, err := s.DB.ExecContext(ctx, `UPDATE folders SET sort_order = ? WHERE id = ? AND user_id = ?`, *sortOrder, folderID, userID); err != nil {
			return nil, err
		}
	}
	var f Folder
	err := s.DB.QueryRowContext(ctx,
		`SELECT id, user_id, name, sort_order, created_at FROM folders WHERE id = ? AND user_id = ?`,
		folderID, userID,
	).Scan(&f.ID, &f.UserID, &f.Name, &f.SortOrder, &f.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// DeleteFolder deletes a user-owned folder; returns sql.ErrNoRows when not found.
func (s *Store) DeleteFolder(ctx context.Context, userID, folderID int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM folders WHERE id = ? AND user_id = ?`, folderID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ListFeedsWithCountsForUser returns all active/archived feeds plus global unread/saved counters for userID.
func (s *Store) ListFeedsWithCountsForUser(ctx context.Context, userID int64) ([]Feed, FeedListCounts, error) {
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT f.id, f.user_id, f.folder_id, f.title, f.feed_url, f.site_url, f.description, f.icon_url,
		       f.auto_fulltext, f.use_proxy, f.default_view, f.margin_notes_mode, f.is_pinned, f.archived_at, f.refresh_interval_min,
		       f.last_fetched_at, f.next_fetch_at, f.last_error, f.error_count,
		       f.scraper_selector, f.user_agent, (CASE WHEN f.request_cookie != '' THEN 1 ELSE 0 END) AS has_cookie,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0 AND e.archived_at IS NULL) AS unread_count,
		       (SELECT COUNT(*) FROM feed_archive_rules r WHERE r.feed_id = f.id AND r.user_id = f.user_id AND r.enabled = 1) AS archive_rules_count,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.archived_at IS NOT NULL) AS archived_entry_count,
		       f.created_at, f.updated_at
		FROM feeds f
		WHERE f.user_id = ? AND f.unsubscribed_at IS NULL
		ORDER BY (f.archived_at IS NOT NULL) ASC, f.is_pinned DESC, f.title COLLATE NOCASE ASC, f.id ASC
	`, userID)
	if err != nil {
		return nil, FeedListCounts{}, err
	}
	defer rows.Close()
	feeds := []Feed{}
	for rows.Next() {
		var f Feed
		var autoFT, useProxy, isPinned, hasCookie int
		if err := rows.Scan(
			&f.ID, &f.UserID, &f.FolderID, &f.Title, &f.FeedURL, &f.SiteURL, &f.Description, &f.IconURL,
			&autoFT, &useProxy, &f.DefaultView, &f.MarginNotesMode, &isPinned, &f.ArchivedAt, &f.RefreshIntervalMin,
			&f.LastFetchedAt, &f.NextFetchAt, &f.LastError, &f.ErrorCount,
			&f.ScraperSelector, &f.UserAgent, &hasCookie, &f.UnreadCount, &f.ArchiveRulesCount, &f.ArchivedEntryCount, &f.CreatedAt, &f.UpdatedAt,
		); err != nil {
			return nil, FeedListCounts{}, err
		}
		f.AutoFulltext = autoFT != 0
		f.UseProxy = useProxy != 0
		f.IsArchived = f.ArchivedAt != nil
		f.IsPinned = isPinned != 0 && !f.IsArchived
		f.HasCookie = hasCookie != 0
		feeds = append(feeds, f)
	}
	if err := rows.Err(); err != nil {
		return nil, FeedListCounts{}, err
	}
	rows.Close()
	for i := range feeds {
		feeds[i].PublicID = s.EncodeFeedPublicID(ctx, feeds[i].UserID, feeds[i].ID)
	}

	var counts FeedListCounts
	// Exclude archived feeds and per-entry archived items from the global unread counter.
	_ = s.readDB().QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM entries e
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE e.user_id = ? AND e.is_read = 0 AND e.archived_at IS NULL AND (f.id IS NULL OR f.archived_at IS NULL)
	`, userID).Scan(&counts.TotalUnread)
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ? AND is_read_later = 1`, userID).Scan(&counts.ReadLaterCount)
	_ = s.readDB().QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM entries e
		JOIN feeds f ON f.id = e.feed_id
		WHERE e.user_id = ? AND e.is_read = 0 AND e.archived_at IS NULL AND f.is_pinned = 1 AND f.unsubscribed_at IS NULL AND f.archived_at IS NULL
	`, userID).Scan(&counts.PinnedUnread)
	return feeds, counts, nil
}

// GetFeedByIDForUser loads a single user-owned feed including counts and encoded public_id.
func (s *Store) GetFeedByIDForUser(ctx context.Context, userID, feedID int64) (*Feed, error) {
	var f Feed
	var autoFT, useProxy, isPinned, hasCookie int
	err := s.readDB().QueryRowContext(ctx, `
		SELECT f.id, f.user_id, f.folder_id, f.title, f.feed_url, f.site_url, f.description, f.icon_url,
		       f.auto_fulltext, f.use_proxy, f.default_view, f.margin_notes_mode, f.is_pinned, f.archived_at, f.refresh_interval_min,
		       f.last_fetched_at, f.next_fetch_at, f.last_error, f.error_count,
		       f.scraper_selector, f.user_agent, (CASE WHEN f.request_cookie != '' THEN 1 ELSE 0 END) AS has_cookie,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0 AND e.archived_at IS NULL) AS unread_count,
		       (SELECT COUNT(*) FROM feed_archive_rules r WHERE r.feed_id = f.id AND r.user_id = f.user_id AND r.enabled = 1) AS archive_rules_count,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.archived_at IS NOT NULL) AS archived_entry_count,
		       f.unsubscribed_at, f.created_at, f.updated_at
		FROM feeds f WHERE f.id = ? AND f.user_id = ?
	`, feedID, userID).Scan(
		&f.ID, &f.UserID, &f.FolderID, &f.Title, &f.FeedURL, &f.SiteURL, &f.Description, &f.IconURL,
		&autoFT, &useProxy, &f.DefaultView, &f.MarginNotesMode, &isPinned, &f.ArchivedAt, &f.RefreshIntervalMin,
		&f.LastFetchedAt, &f.NextFetchAt, &f.LastError, &f.ErrorCount,
		&f.ScraperSelector, &f.UserAgent, &hasCookie, &f.UnreadCount, &f.ArchiveRulesCount, &f.ArchivedEntryCount, &f.UnsubscribedAt, &f.CreatedAt, &f.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	f.AutoFulltext = autoFT != 0
	f.UseProxy = useProxy != 0
	f.IsArchived = f.ArchivedAt != nil
	f.IsPinned = isPinned != 0 && !f.IsArchived
	f.HasCookie = hasCookie != 0
	f.PublicID = s.EncodeFeedPublicID(ctx, f.UserID, f.ID)
	return &f, nil
}

// ListUnsubscribedFeedsForUser returns previously unsubscribed feeds for userID ordered by unsubscribe time.
func (s *Store) ListUnsubscribedFeedsForUser(ctx context.Context, userID int64) ([]Feed, error) {
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT f.id, f.user_id, f.folder_id, f.title, f.feed_url, f.site_url, f.description, f.icon_url,
		       f.auto_fulltext, f.use_proxy, f.default_view, f.margin_notes_mode, f.is_pinned, f.refresh_interval_min,
		       f.last_fetched_at, f.next_fetch_at, f.last_error, f.error_count,
		       f.scraper_selector, f.user_agent, (CASE WHEN f.request_cookie != '' THEN 1 ELSE 0 END) AS has_cookie,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0 AND e.archived_at IS NULL) AS unread_count,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id) AS entry_count,
		       f.unsubscribed_at, f.created_at, f.updated_at
		FROM feeds f
		WHERE f.user_id = ? AND f.unsubscribed_at IS NOT NULL
		ORDER BY f.unsubscribed_at DESC, f.id DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Feed{}
	for rows.Next() {
		var f Feed
		var autoFT, useProxy, isPinned, hasCookie int
		if err := rows.Scan(
			&f.ID, &f.UserID, &f.FolderID, &f.Title, &f.FeedURL, &f.SiteURL, &f.Description, &f.IconURL,
			&autoFT, &useProxy, &f.DefaultView, &f.MarginNotesMode, &isPinned, &f.RefreshIntervalMin,
			&f.LastFetchedAt, &f.NextFetchAt, &f.LastError, &f.ErrorCount,
			&f.ScraperSelector, &f.UserAgent, &hasCookie, &f.UnreadCount, &f.EntryCount,
			&f.UnsubscribedAt, &f.CreatedAt, &f.UpdatedAt,
		); err != nil {
			return nil, err
		}
		f.AutoFulltext = autoFT != 0
		f.UseProxy = useProxy != 0
		f.IsPinned = isPinned != 0
		f.HasCookie = hasCookie != 0
		list = append(list, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range list {
		list[i].PublicID = s.EncodeFeedPublicID(ctx, list[i].UserID, list[i].ID)
	}
	return list, nil
}

// FindFeedMatchByCanonicalURL returns the best matching feed for userID (preferring active, then archived, then unsubscribed).
func (s *Store) FindFeedMatchByCanonicalURL(ctx context.Context, userID int64, canonKey string) (*FeedMatch, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, feed_url, archived_at, unsubscribed_at
		FROM feeds
		WHERE user_id = ?
		ORDER BY (unsubscribed_at IS NOT NULL) ASC, (archived_at IS NOT NULL) ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var eid int64
		var eurl string
		var archived, unsub sql.NullTime
		if scanErr := rows.Scan(&eid, &eurl, &archived, &unsub); scanErr != nil {
			return nil, scanErr
		}
		if CanonicalFeedURLKey(eurl) == canonKey {
			return &FeedMatch{
				ID:             eid,
				ArchivedAt:     archived,
				UnsubscribedAt: unsub,
			}, nil
		}
	}
	return nil, rows.Err()
}

// ReactivateFeed restores a previously unsubscribed feed in place using non-empty overrides from p.
func (s *Store) ReactivateFeed(ctx context.Context, userID, feedID int64, p FeedCreateParams) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE feeds
		SET unsubscribed_at = NULL,
		    archived_at = NULL,
		    folder_id = COALESCE(?, folder_id),
		    title = CASE WHEN ? != '' THEN ? ELSE title END,
		    site_url = CASE WHEN ? != '' THEN ? ELSE site_url END,
		    auto_fulltext = ?,
		    use_proxy = ?,
		    default_view = ?,
		    margin_notes_mode = ?,
		    refresh_interval_min = ?,
		    scraper_selector = CASE WHEN ? != '' THEN ? ELSE scraper_selector END,
		    user_agent = CASE WHEN ? != '' THEN ? ELSE user_agent END,
		    request_cookie = CASE WHEN ? != '' THEN ? ELSE request_cookie END,
		    next_fetch_at = NULL,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ?
	`, p.FolderID, p.Title, p.Title, p.SiteURL, p.SiteURL,
		boolToInt(p.AutoFulltext), boolToInt(p.UseProxy), p.DefaultView, p.MarginNotesMode, p.RefreshIntervalMin,
		p.ScraperSelector, p.ScraperSelector, p.UserAgent, p.UserAgent, p.RequestCookie, p.RequestCookie,
		feedID, userID)
	return err
}

// CreateFeed inserts a new feed owned by userID and returns its ID.
func (s *Store) CreateFeed(ctx context.Context, userID int64, p FeedCreateParams) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO feeds(user_id, folder_id, title, feed_url, site_url, auto_fulltext, use_proxy, default_view, margin_notes_mode, refresh_interval_min, scraper_selector, user_agent, request_cookie)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, userID, p.FolderID, p.Title, p.FeedURL, p.SiteURL, boolToInt(p.AutoFulltext), boolToInt(p.UseProxy), p.DefaultView, p.MarginNotesMode, p.RefreshIntervalMin, p.ScraperSelector, p.UserAgent, p.RequestCookie)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ErrFolderNotFound is returned when assigning a feed to a missing or foreign folder.
var ErrFolderNotFound = errors.New("folder not found")

// UpdateFeed applies validated patch updates to a user-owned feed inside a single transaction.
func (s *Store) UpdateFeed(ctx context.Context, userID, feedID int64, p FeedPatch) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE id = ? AND user_id = ?`, feedID, userID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return sql.ErrNoRows
	}

	if p.Title != nil {
		if t := strings.TrimSpace(*p.Title); t != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE feeds SET title = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, t, feedID, userID); err != nil {
				return err
			}
		}
	}
	if p.ClearFolder {
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET folder_id = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, feedID, userID); err != nil {
			return err
		}
	} else if p.FolderID != nil {
		var owned int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM folders WHERE id = ? AND user_id = ?`, *p.FolderID, userID).Scan(&owned); err != nil || owned == 0 {
			return ErrFolderNotFound
		}
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET folder_id = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, *p.FolderID, feedID, userID); err != nil {
			return err
		}
	}
	if p.AutoFulltext != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET auto_fulltext = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, boolToInt(*p.AutoFulltext), feedID, userID); err != nil {
			return err
		}
	}
	if p.UseProxy != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET use_proxy = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, boolToInt(*p.UseProxy), feedID, userID); err != nil {
			return err
		}
	}
	if p.DefaultView != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET default_view = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, *p.DefaultView, feedID, userID); err != nil {
			return err
		}
	}
	if p.MarginNotesMode != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET margin_notes_mode = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, *p.MarginNotesMode, feedID, userID); err != nil {
			return err
		}
	}
	if p.IsPinned != nil {
		if *p.IsPinned {
			// Pinning clears archived_at so pinned and archived remain mutually exclusive.
			if _, err := tx.ExecContext(ctx, `UPDATE feeds SET is_pinned = 1, archived_at = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, feedID, userID); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE feeds SET is_pinned = 0, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, feedID, userID); err != nil {
				return err
			}
		}
	}
	if p.IsArchived != nil {
		if *p.IsArchived {
			// Archiving clears is_pinned while preserving folder_id for effortless unarchiving.
			if _, err := tx.ExecContext(ctx, `UPDATE feeds SET archived_at = COALESCE(archived_at, CURRENT_TIMESTAMP), is_pinned = 0, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, feedID, userID); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE feeds SET archived_at = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, feedID, userID); err != nil {
				return err
			}
		}
	}
	if p.RefreshIntervalMin != nil && *p.RefreshIntervalMin > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET refresh_interval_min = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, *p.RefreshIntervalMin, feedID, userID); err != nil {
			return err
		}
	}
	if p.ScraperSelector != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET scraper_selector = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, *p.ScraperSelector, feedID, userID); err != nil {
			return err
		}
	}
	if p.UserAgent != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET user_agent = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, *p.UserAgent, feedID, userID); err != nil {
			return err
		}
	}
	if p.ClearCookie {
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET request_cookie = '', updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, feedID, userID); err != nil {
			return err
		}
	} else if p.RequestCookie != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE feeds SET request_cookie = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, *p.RequestCookie, feedID, userID); err != nil {
			return err
		}
	}
	_, _ = tx.ExecContext(ctx, `UPDATE feeds SET next_fetch_at = NULL WHERE id = ? AND user_id = ?`, feedID, userID)

	return tx.Commit()
}

// ListActiveFeedIDsForUser lists active non-virtual feed IDs owned by userID.
func (s *Store) ListActiveFeedIDsForUser(ctx context.Context, userID int64) ([]int64, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT id FROM feeds WHERE user_id = ? AND unsubscribed_at IS NULL AND `+ExcludeVirtualFeedSQL, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// GetFeedUseProxy returns whether feedID (optionally restricted to userID > 0) enables proxy usage.
func (s *Store) GetFeedUseProxy(ctx context.Context, userID, feedID int64) bool {
	if feedID <= 0 {
		return false
	}
	var useProxy int
	if userID > 0 {
		_ = s.readDB().QueryRowContext(ctx, `SELECT use_proxy FROM feeds WHERE id = ? AND user_id = ?`, feedID, userID).Scan(&useProxy)
	} else {
		_ = s.readDB().QueryRowContext(ctx, `SELECT use_proxy FROM feeds WHERE id = ?`, feedID).Scan(&useProxy)
	}
	return useProxy != 0
}

// GetFeedFetchParams returns per-feed proxy and scraper parameters scoped to userID.
func (s *Store) GetFeedFetchParams(ctx context.Context, userID, feedID int64) FeedFetchParams {
	var p FeedFetchParams
	if feedID <= 0 {
		return p
	}
	var useProxy int
	_ = s.readDB().QueryRowContext(ctx, `
		SELECT use_proxy, scraper_selector, user_agent, request_cookie, feed_url, site_url
		FROM feeds WHERE id = ? AND user_id = ?
	`, feedID, userID).Scan(&useProxy, &p.ScraperSelector, &p.UserAgent, &p.RequestCookie, &p.FeedURL, &p.SiteURL)
	p.UseProxy = useProxy != 0
	return p
}

// BatchResubscribeFeeds inserts or restores feeds for userID in a single transaction, creating folders as needed.
func (s *Store) BatchResubscribeFeeds(ctx context.Context, userID int64, items []ResubscribeItem, initialSkipped, defaultInterval int) (*ResubscribeResult, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	type existingFeedInfo struct {
		id           int64
		unsubscribed bool
	}
	existingByKey := make(map[string]existingFeedInfo)
	fRows, err := tx.QueryContext(ctx, `
		SELECT id, feed_url, unsubscribed_at
		FROM feeds
		WHERE user_id = ?
		ORDER BY (unsubscribed_at IS NOT NULL) ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	for fRows.Next() {
		var fid int64
		var fURL string
		var unsub sql.NullTime
		if scanErr := fRows.Scan(&fid, &fURL, &unsub); scanErr != nil {
			fRows.Close()
			return nil, scanErr
		}
		if key := CanonicalFeedURLKey(fURL); key != "" {
			if _, exists := existingByKey[key]; !exists {
				existingByKey[key] = existingFeedInfo{id: fid, unsubscribed: unsub.Valid}
			}
		}
	}
	fRows.Close()
	if err := fRows.Err(); err != nil {
		return nil, err
	}

	folderCache := make(map[string]int64)
	res := &ResubscribeResult{
		Skipped: initialSkipped,
		FeedIDs: []int64{},
	}

	for _, item := range items {
		var folderID *int64
		if item.FolderName != "" {
			if cachedID, ok := folderCache[item.FolderName]; ok {
				folderID = &cachedID
			} else {
				var fid int64
				qErr := tx.QueryRowContext(ctx, `SELECT id FROM folders WHERE user_id = ? AND name = ?`, userID, item.FolderName).Scan(&fid)
				if qErr == sql.ErrNoRows {
					insRes, iErr := tx.ExecContext(ctx, `INSERT INTO folders(user_id, name) VALUES (?, ?)`, userID, item.FolderName)
					if iErr != nil {
						return nil, iErr
					}
					fid, _ = insRes.LastInsertId()
				} else if qErr != nil {
					return nil, qErr
				}
				folderCache[item.FolderName] = fid
				folderID = &fid
			}
		}

		if existing, exists := existingByKey[item.CanonKey]; exists {
			if !existing.unsubscribed {
				res.Skipped++
				continue
			}
			if _, uErr := tx.ExecContext(ctx, `
				UPDATE feeds
				SET unsubscribed_at = NULL,
				    archived_at = NULL,
				    folder_id = COALESCE(?, folder_id),
				    next_fetch_at = NULL,
				    updated_at = CURRENT_TIMESTAMP
				WHERE id = ? AND user_id = ?
			`, folderID, existing.id, userID); uErr != nil {
				return nil, uErr
			}
			if _, hErr := tx.ExecContext(ctx, `DELETE FROM unsubscribed_feed_history WHERE user_id = ? AND canonical_url = ?`, userID, item.CanonKey); hErr != nil {
				return nil, hErr
			}
			existing.unsubscribed = false
			existingByKey[item.CanonKey] = existing
			res.Restored++
			res.FeedIDs = append(res.FeedIDs, existing.id)
			continue
		}

		title := item.Title
		if title == "" {
			title = item.FeedURL
		}
		insRes, iErr := tx.ExecContext(ctx, `
			INSERT INTO feeds(user_id, folder_id, title, feed_url, site_url, refresh_interval_min)
			VALUES (?, ?, ?, ?, ?, ?)
		`, userID, folderID, title, item.FeedURL, item.SiteURL, defaultInterval)
		if iErr != nil {
			return nil, iErr
		}
		newID, _ := insRes.LastInsertId()
		if _, hErr := tx.ExecContext(ctx, `DELETE FROM unsubscribed_feed_history WHERE user_id = ? AND canonical_url = ?`, userID, item.CanonKey); hErr != nil {
			return nil, hErr
		}
		existingByKey[item.CanonKey] = existingFeedInfo{id: newID, unsubscribed: false}
		res.Imported++
		res.FeedIDs = append(res.FeedIDs, newID)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return res, nil
}

// ListRecoveryCandidateFeeds returns active non-virtual feeds matching feedScope ("all" or "failed") for userID.
func (s *Store) ListRecoveryCandidateFeeds(ctx context.Context, userID int64, feedScope string) ([]RecoveryFeedCandidate, error) {
	query := `SELECT id, title FROM feeds WHERE user_id = ? AND unsubscribed_at IS NULL AND ` + ExcludeVirtualFeedSQL
	if feedScope == "failed" {
		query += ` AND (error_count > 0 OR last_error != '')`
	}
	rows, err := s.readDB().QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecoveryFeedCandidate
	for rows.Next() {
		var c RecoveryFeedCandidate
		if scanErr := rows.Scan(&c.ID, &c.Title); scanErr != nil {
			return nil, scanErr
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ResetFeedsBackoffForRecovery clears next_fetch_at for userID's recovery target feeds.
func (s *Store) ResetFeedsBackoffForRecovery(ctx context.Context, userID int64, feedScope string) error {
	if feedScope == "failed" {
		_, err := s.DB.ExecContext(ctx,
			`UPDATE feeds SET next_fetch_at = NULL WHERE user_id = ? AND unsubscribed_at IS NULL AND `+ExcludeVirtualFeedSQL+` AND (error_count > 0 OR last_error != '')`,
			userID,
		)
		return err
	}
	_, err := s.DB.ExecContext(ctx,
		`UPDATE feeds SET next_fetch_at = NULL WHERE user_id = ? AND unsubscribed_at IS NULL AND `+ExcludeVirtualFeedSQL,
		userID,
	)
	return err
}

// ListRecoveryFulltextCandidates returns entries needing fulltext extraction for auto_fulltext feeds.
func (s *Store) ListRecoveryFulltextCandidates(ctx context.Context, userID int64, windowClause string, limit int) (map[int64][]int64, []int64, int, error) {
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT e.id, e.feed_id
		FROM entries e
		JOIN feeds f ON f.id = e.feed_id
		WHERE e.user_id = ?
		  AND f.unsubscribed_at IS NULL
		  AND f.auto_fulltext = 1
		  AND e.has_fulltext = 0
		  AND e.url != ''
		  AND `+windowClause+`
		ORDER BY e.published_at DESC, e.id DESC
		LIMIT ?
	`, userID, limit)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()
	grouped := make(map[int64][]int64)
	var feedOrder []int64
	total := 0
	for rows.Next() {
		var eid, fid int64
		if scanErr := rows.Scan(&eid, &fid); scanErr != nil {
			return nil, nil, 0, scanErr
		}
		if _, exists := grouped[fid]; !exists {
			feedOrder = append(feedOrder, fid)
		}
		grouped[fid] = append(grouped[fid], eid)
		total++
	}
	return grouped, feedOrder, total, rows.Err()
}

// ListRecoveryMediaCandidates returns recent entries containing external HTTP(S) media references.
func (s *Store) ListRecoveryMediaCandidates(ctx context.Context, userID int64, windowClause string, limit int) ([]RecoveryMediaCandidate, error) {
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT e.id, e.content_html, e.fulltext_html, e.thumbnail_url, COALESCE(f.use_proxy, 0)
		FROM entries e
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE e.user_id = ?
		  AND (e.content_html LIKE '%http%' OR e.fulltext_html LIKE '%http%' OR e.thumbnail_url LIKE 'http%')
		  AND `+windowClause+`
		ORDER BY e.published_at DESC, e.id DESC
		LIMIT ?
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecoveryMediaCandidate
	for rows.Next() {
		var c RecoveryMediaCandidate
		var useProxy int
		if scanErr := rows.Scan(&c.EntryID, &c.ContentHTML, &c.FulltextHTML, &c.ThumbnailURL, &useProxy); scanErr != nil {
			return nil, scanErr
		}
		c.UseProxy = useProxy != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListErroredFeedsForDiagnostics returns up to limit active non-virtual feeds with errors for admin diagnostics.
func (s *Store) ListErroredFeedsForDiagnostics(ctx context.Context, limit int) ([]DiagnosticFeedError, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id, title, feed_url, error_count, last_error, last_fetched_at, next_fetch_at
		FROM feeds
		WHERE unsubscribed_at IS NULL AND `+ExcludeVirtualFeedSQL+` AND (error_count > 0 OR last_error != '')
		ORDER BY error_count DESC, id ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DiagnosticFeedError
	for rows.Next() {
		var rec DiagnosticFeedError
		if scanErr := rows.Scan(&rec.ID, &rec.Title, &rec.FeedURL, &rec.ErrorCount, &rec.LastError, &rec.LastFetchedAt, &rec.NextFetchAt); scanErr != nil {
			return nil, scanErr
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// CountActiveFeeds returns the total count of active non-virtual feeds across all users.
func (s *Store) CountActiveFeeds(ctx context.Context) int {
	var totalFeeds int
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE unsubscribed_at IS NULL AND `+ExcludeVirtualFeedSQL).Scan(&totalFeeds)
	return totalFeeds
}
