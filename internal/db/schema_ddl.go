package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/feedweir/feedweir/internal/applog"
)

const schemaV2SQL = `
CREATE TABLE IF NOT EXISTS users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	role TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
	disabled INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS sessions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	token_hash TEXT NOT NULL UNIQUE,
	client_name TEXT NOT NULL DEFAULT '',
	client_type TEXT NOT NULL DEFAULT 'web',
	last_used_at DATETIME,
	expires_at DATETIME NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS folders (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL DEFAULT 1 REFERENCES users(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	sort_order INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE(user_id, name)
);

CREATE TABLE IF NOT EXISTS feeds (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL DEFAULT 1 REFERENCES users(id) ON DELETE CASCADE,
	folder_id INTEGER REFERENCES folders(id) ON DELETE SET NULL,
	title TEXT NOT NULL,
	feed_url TEXT NOT NULL,
	site_url TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	icon_url TEXT NOT NULL DEFAULT '',
	etag TEXT NOT NULL DEFAULT '',
	last_modified TEXT NOT NULL DEFAULT '',
	auto_fulltext INTEGER NOT NULL DEFAULT 0,
	use_proxy INTEGER NOT NULL DEFAULT 0,
	default_view TEXT NOT NULL DEFAULT 'global' CHECK (default_view IN ('global', 'feed', 'fulltext', 'embed')),
	margin_notes_mode TEXT NOT NULL DEFAULT 'global' CHECK (margin_notes_mode IN ('global', 'on', 'off')),
	is_pinned INTEGER NOT NULL DEFAULT 0,
	refresh_interval_min INTEGER NOT NULL DEFAULT 30,
	last_fetched_at DATETIME,
	next_fetch_at DATETIME,
	last_error TEXT NOT NULL DEFAULT '',
	error_count INTEGER NOT NULL DEFAULT 0,
	scraper_selector TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	request_cookie TEXT NOT NULL DEFAULT '',
	archived_at DATETIME,
	unsubscribed_at DATETIME,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE(user_id, feed_url)
);

CREATE TABLE IF NOT EXISTS entries (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL DEFAULT 1 REFERENCES users(id) ON DELETE CASCADE,
	feed_id INTEGER REFERENCES feeds(id) ON DELETE SET NULL,
	feed_title_snapshot TEXT NOT NULL DEFAULT '',
	guid TEXT NOT NULL,
	title TEXT NOT NULL,
	url TEXT NOT NULL DEFAULT '',
	author TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	content_html TEXT NOT NULL DEFAULT '',
	fulltext_html TEXT NOT NULL DEFAULT '',
	has_fulltext INTEGER NOT NULL DEFAULT 0,
	thumbnail_url TEXT NOT NULL DEFAULT '',
	enclosure_url TEXT NOT NULL DEFAULT '',
	enclosure_type TEXT NOT NULL DEFAULT '',
	enclosure_length INTEGER NOT NULL DEFAULT 0,
	published_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	is_read INTEGER NOT NULL DEFAULT 0,
	is_read_later INTEGER NOT NULL DEFAULT 0,
	is_media_archived INTEGER NOT NULL DEFAULT 0,
	is_media_pinned INTEGER NOT NULL DEFAULT 0,
	archived_at DATETIME,
	opened_at DATETIME,
	last_opened_at DATETIME,
	canonical_url_hash TEXT NOT NULL DEFAULT '',
	sync_seq INTEGER NOT NULL DEFAULT 0,
	read_updated_at DATETIME,
	read_later_updated_at DATETIME,
	updated_at DATETIME,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE(feed_id, guid)
);

CREATE INDEX IF NOT EXISTS idx_entries_user_published ON entries(user_id, published_at DESC);
CREATE INDEX IF NOT EXISTS idx_entries_feed_published ON entries(feed_id, published_at DESC);
CREATE INDEX IF NOT EXISTS idx_entries_read_later ON entries(user_id, is_read_later, published_at DESC);
CREATE INDEX IF NOT EXISTS idx_entries_is_read ON entries(user_id, is_read, published_at DESC);

CREATE TABLE IF NOT EXISTS tags (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL DEFAULT 1 REFERENCES users(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	color TEXT NOT NULL DEFAULT '#3b82f6',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE(user_id, name)
);

CREATE TABLE IF NOT EXISTS entry_tags (
	entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
	tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (entry_id, tag_id)
);

CREATE TABLE IF NOT EXISTS entry_annotations (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
	view_mode TEXT NOT NULL DEFAULT 'feed' CHECK (view_mode IN ('feed', 'fulltext')),
	quote_text TEXT NOT NULL,
	prefix_context TEXT NOT NULL DEFAULT '',
	suffix_context TEXT NOT NULL DEFAULT '',
	color TEXT NOT NULL DEFAULT 'yellow' CHECK (color IN ('yellow', 'green', 'blue', 'pink')),
	note TEXT NOT NULL DEFAULT '',
	sync_seq INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_entry_annotations_user_entry ON entry_annotations(user_id, entry_id, id ASC);
CREATE INDEX IF NOT EXISTS idx_entry_annotations_user_updated ON entry_annotations(user_id, updated_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS deleted_annotations (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	annotation_id INTEGER NOT NULL,
	sync_seq INTEGER NOT NULL,
	deleted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (user_id, annotation_id)
);
CREATE INDEX IF NOT EXISTS idx_deleted_annotations_user_seq ON deleted_annotations(user_id, sync_seq);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS user_settings (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	key TEXT NOT NULL,
	value TEXT NOT NULL,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (user_id, key)
);

CREATE TABLE IF NOT EXISTS user_secrets (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	key TEXT NOT NULL,
	value TEXT NOT NULL,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (user_id, key)
);

CREATE TABLE IF NOT EXISTS backups (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	filename TEXT NOT NULL UNIQUE,
	size_bytes INTEGER NOT NULL,
	trigger_type TEXT NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS sync_meta (
	key TEXT PRIMARY KEY,
	value INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS deleted_entries (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	entry_id INTEGER NOT NULL,
	sync_seq INTEGER NOT NULL,
	deleted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (user_id, entry_id)
);

CREATE TABLE IF NOT EXISTS processed_mutations (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	client_mutation_id TEXT NOT NULL,
	sync_seq INTEGER NOT NULL DEFAULT 0,
	processed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (user_id, client_mutation_id)
);
CREATE INDEX IF NOT EXISTS idx_processed_mutations_processed_at ON processed_mutations(processed_at);

CREATE TABLE IF NOT EXISTS share_links (
	code TEXT PRIMARY KEY,
	creator_user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	loc_type TEXT NOT NULL DEFAULT 'entry',
	source_entry_id INTEGER NOT NULL DEFAULT 0,
	source_feed_id INTEGER NOT NULL DEFAULT 0,
	article_url TEXT NOT NULL DEFAULT '',
	feed_url TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	pos INTEGER NOT NULL DEFAULT 0,
	quote TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_share_links_creator_created ON share_links(creator_user_id, created_at);

CREATE TABLE IF NOT EXISTS asset_url_cache (
	source_url TEXT PRIMARY KEY,
	asset_path TEXT NOT NULL,
	etag TEXT NOT NULL DEFAULT '',
	last_modified TEXT NOT NULL DEFAULT '',
	verified_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_asset_url_cache_asset_path ON asset_url_cache(asset_path);

CREATE INDEX IF NOT EXISTS idx_deleted_entries_user_seq ON deleted_entries(user_id, sync_seq);

CREATE TABLE IF NOT EXISTS pruned_entry_guids (
	feed_id INTEGER NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
	guid TEXT NOT NULL,
	pruned_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (feed_id, guid)
);

CREATE VIRTUAL TABLE IF NOT EXISTS entries_fts USING fts5(
	title,
	summary,
	content_text,
	fulltext_text,
	content='',
	contentless_delete=1
);
`

func (s *Store) ensureContentlessFTS(ctx context.Context) error {
	var ftsSQL string
	if err := s.DB.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='entries_fts'`).Scan(&ftsSQL); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var legacyCount int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='entries_fts_legacy'`).Scan(&legacyCount); err != nil {
		return err
	}
	compactDDL := strings.Join(strings.Fields(strings.ToLower(ftsSQL)), "")
	if legacyCount == 0 && strings.Contains(compactDDL, "contentless_delete=1") {
		return nil
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	hasLegacy := legacyCount > 0
	if !hasLegacy && ftsSQL != "" {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE entries_fts RENAME TO entries_fts_legacy`); err != nil {
			return fmt.Errorf("rename legacy entries_fts: %w", err)
		}
		hasLegacy = true
	}

	createSQL := `CREATE VIRTUAL TABLE IF NOT EXISTS entries_fts USING fts5(
		title,
		summary,
		content_text,
		fulltext_text,
		content='',
		contentless_delete=1
	)`
	if _, err := tx.ExecContext(ctx, createSQL); err != nil {
		return fmt.Errorf("create contentless entries_fts: %w", err)
	}

	if hasLegacy {
		// Copy existing extracted plain text from legacy FTS table while dropping orphans.
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO entries_fts(rowid, title, summary, content_text, fulltext_text)
			SELECT l.rowid, COALESCE(l.title, ''), COALESCE(l.summary, ''), COALESCE(l.content_text, ''), COALESCE(l.fulltext_text, '')
			FROM entries_fts_legacy l
			WHERE EXISTS (SELECT 1 FROM entries e WHERE e.id = l.rowid)
		`); err != nil {
			return fmt.Errorf("copy legacy entries_fts rows: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DROP TABLE entries_fts_legacy`); err != nil {
			return fmt.Errorf("drop legacy entries_fts: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	applog.L("db").Info("migrated entries_fts to contentless_delete=1")
	_ = s.IncrementalVacuum(ctx, 0)
	_ = s.CheckpointWAL(ctx, "TRUNCATE")
	return nil
}

func (s *Store) ensurePerformanceIndexes(ctx context.Context) error {
	stmts := []string{
		`CREATE INDEX IF NOT EXISTS idx_feeds_user_unsub ON feeds(user_id, unsubscribed_at)`,
		`CREATE INDEX IF NOT EXISTS idx_feeds_user_archived ON feeds(user_id, archived_at)`,
		`CREATE INDEX IF NOT EXISTS idx_entries_user_unread_feed ON entries(user_id, feed_id) WHERE is_read = 0`,
		`CREATE INDEX IF NOT EXISTS idx_entries_user_feed_archived ON entries(user_id, feed_id, archived_at)`,
		`CREATE INDEX IF NOT EXISTS idx_entries_user_canon_url_hash ON entries(user_id, canonical_url_hash, feed_id, archived_at, created_at) WHERE canonical_url_hash != ''`,
		`CREATE INDEX IF NOT EXISTS idx_entry_tags_tag_entry ON entry_tags(tag_id, entry_id)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions(user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_expires_at ON sessions(expires_at)`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureSessionColumns(ctx context.Context) error {
	rows, err := s.DB.QueryContext(ctx, `PRAGMA table_info(sessions)`)
	if err != nil {
		return err
	}
	hasClientName := false
	hasClientType := false
	hasLastUsedAt := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
			switch name {
			case "client_name":
				hasClientName = true
			case "client_type":
				hasClientType = true
			case "last_used_at":
				hasLastUsedAt = true
			}
		}
	}
	rows.Close()
	if !hasClientName {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE sessions ADD COLUMN client_name TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if !hasClientType {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE sessions ADD COLUMN client_type TEXT NOT NULL DEFAULT 'web'`); err != nil {
			return err
		}
	}
	if !hasLastUsedAt {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE sessions ADD COLUMN last_used_at DATETIME`); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureEntryColumns(ctx context.Context) error {
	rows, err := s.DB.QueryContext(ctx, `PRAGMA table_info(entries)`)
	if err != nil {
		return err
	}
	hasSnapshot := false
	hasMediaPinned := false
	hasUpdatedAt := false
	hasSyncSeq := false
	hasReadUpdatedAt := false
	hasReadLaterUpdatedAt := false
	hasArchivedAt := false
	hasOpenedAt := false
	hasLastOpenedAt := false
	hasCanonicalURLHash := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
			switch name {
			case "feed_title_snapshot":
				hasSnapshot = true
			case "is_media_pinned":
				hasMediaPinned = true
			case "updated_at":
				hasUpdatedAt = true
			case "sync_seq":
				hasSyncSeq = true
			case "read_updated_at":
				hasReadUpdatedAt = true
			case "read_later_updated_at":
				hasReadLaterUpdatedAt = true
			case "archived_at":
				hasArchivedAt = true
			case "opened_at":
				hasOpenedAt = true
			case "last_opened_at":
				hasLastOpenedAt = true
			case "canonical_url_hash":
				hasCanonicalURLHash = true
			}
		}
	}
	rows.Close()
	if !hasSnapshot {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entries ADD COLUMN feed_title_snapshot TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if !hasMediaPinned {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entries ADD COLUMN is_media_pinned INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE entries SET is_media_pinned = 1 WHERE is_media_archived = 1`); err != nil {
			return err
		}
		// One-time upgrade of legacy untouched default (retention_days=0) to 180 days.
		_, _ = s.DB.ExecContext(ctx, `UPDATE settings SET value = '180' WHERE key = 'retention_days' AND value = '0'`)
		var avMode int
		if err := s.DB.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&avMode); err == nil && avMode == 0 {
			if _, avErr := s.DB.ExecContext(ctx, `PRAGMA auto_vacuum = INCREMENTAL`); avErr == nil {
				_, _ = s.DB.ExecContext(ctx, `VACUUM`)
			}
		}
	}
	if !hasUpdatedAt {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entries ADD COLUMN updated_at DATETIME`); err != nil {
			return err
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE entries SET updated_at = created_at WHERE updated_at IS NULL`); err != nil {
			return err
		}
	}
	if !hasSyncSeq {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entries ADD COLUMN sync_seq INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if !hasReadUpdatedAt {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entries ADD COLUMN read_updated_at DATETIME`); err != nil {
			return err
		}
	}
	if !hasReadLaterUpdatedAt {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entries ADD COLUMN read_later_updated_at DATETIME`); err != nil {
			return err
		}
	}
	if !hasArchivedAt {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entries ADD COLUMN archived_at DATETIME`); err != nil {
			return err
		}
	}
	if !hasOpenedAt {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entries ADD COLUMN opened_at DATETIME`); err != nil {
			return err
		}
	}
	if !hasLastOpenedAt {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entries ADD COLUMN last_opened_at DATETIME`); err != nil {
			return err
		}
	}
	if !hasCanonicalURLHash {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entries ADD COLUMN canonical_url_hash TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureSyncTables(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `
		CREATE INDEX IF NOT EXISTS idx_entries_user_sync_seq ON entries(user_id, sync_seq);
		CREATE INDEX IF NOT EXISTS idx_entries_user_last_opened ON entries(user_id, last_opened_at);
		CREATE TABLE IF NOT EXISTS sync_meta (
			key TEXT PRIMARY KEY,
			value INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS deleted_entries (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			entry_id INTEGER NOT NULL,
			sync_seq INTEGER NOT NULL,
			deleted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, entry_id)
		);
		CREATE INDEX IF NOT EXISTS idx_deleted_entries_user_seq ON deleted_entries(user_id, sync_seq);
		CREATE TABLE IF NOT EXISTS processed_mutations (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			client_mutation_id TEXT NOT NULL,
			sync_seq INTEGER NOT NULL DEFAULT 0,
			processed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, client_mutation_id)
		);
		CREATE INDEX IF NOT EXISTS idx_processed_mutations_processed_at ON processed_mutations(processed_at);
		CREATE TABLE IF NOT EXISTS share_links (
			code TEXT PRIMARY KEY,
			creator_user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			loc_type TEXT NOT NULL DEFAULT 'entry',
			source_entry_id INTEGER NOT NULL DEFAULT 0,
			source_feed_id INTEGER NOT NULL DEFAULT 0,
			article_url TEXT NOT NULL DEFAULT '',
			feed_url TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			pos INTEGER NOT NULL DEFAULT 0,
			quote TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_share_links_creator_created ON share_links(creator_user_id, created_at);
	`); err != nil {
		return err
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO sync_meta(key, value) VALUES ('last_seq', 0)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO sync_meta(key, value) VALUES ('min_valid_seq', 0)`); err != nil {
		return err
	}

	var curSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT value FROM sync_meta WHERE key = 'last_seq'`).Scan(&curSeq); err != nil {
		return err
	}
	var maxEntrySeq, maxDelSeq int64
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sync_seq), 0) FROM entries`).Scan(&maxEntrySeq)
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sync_seq), 0) FROM deleted_entries`).Scan(&maxDelSeq)
	if maxEntrySeq > curSeq {
		curSeq = maxEntrySeq
	}
	if maxDelSeq > curSeq {
		curSeq = maxDelSeq
	}

	rows, err := tx.QueryContext(ctx, `SELECT id FROM entries WHERE sync_seq = 0 ORDER BY id ASC`)
	if err != nil {
		return err
	}
	var zeroIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		zeroIDs = append(zeroIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	if len(zeroIDs) > 0 {
		stmt, err := tx.PrepareContext(ctx, `UPDATE entries SET sync_seq = ?, updated_at = COALESCE(updated_at, created_at) WHERE id = ?`)
		if err != nil {
			return err
		}
		for _, id := range zeroIDs {
			curSeq++
			if _, err := stmt.ExecContext(ctx, curSeq, id); err != nil {
				stmt.Close()
				return err
			}
		}
		stmt.Close()
	}

	if _, err := tx.ExecContext(ctx, `UPDATE sync_meta SET value = ? WHERE key = 'last_seq'`, curSeq); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ensureFeedColumns(ctx context.Context) error {
	rows, err := s.DB.QueryContext(ctx, `PRAGMA table_info(feeds)`)
	if err != nil {
		return err
	}
	hasDefaultView := false
	hasMarginNotesMode := false
	hasPinned := false
	hasNextFetchAt := false
	hasScraperSelector := false
	hasUserAgent := false
	hasRequestCookie := false
	hasArchivedAt := false
	hasUnsubscribedAt := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
			switch name {
			case "default_view":
				hasDefaultView = true
			case "margin_notes_mode":
				hasMarginNotesMode = true
			case "is_pinned":
				hasPinned = true
			case "next_fetch_at":
				hasNextFetchAt = true
			case "scraper_selector":
				hasScraperSelector = true
			case "user_agent":
				hasUserAgent = true
			case "request_cookie":
				hasRequestCookie = true
			case "archived_at":
				hasArchivedAt = true
			case "unsubscribed_at":
				hasUnsubscribedAt = true
			}
		}
	}
	rows.Close()
	if !hasDefaultView {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE feeds ADD COLUMN default_view TEXT NOT NULL DEFAULT 'global' CHECK (default_view IN ('global', 'feed', 'fulltext', 'embed'))`); err != nil {
			return err
		}
	}
	if !hasMarginNotesMode {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE feeds ADD COLUMN margin_notes_mode TEXT NOT NULL DEFAULT 'global' CHECK (margin_notes_mode IN ('global', 'on', 'off'))`); err != nil {
			return err
		}
	}
	if !hasPinned {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE feeds ADD COLUMN is_pinned INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if !hasNextFetchAt {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE feeds ADD COLUMN next_fetch_at DATETIME`); err != nil {
			return err
		}
	}
	if !hasScraperSelector {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE feeds ADD COLUMN scraper_selector TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if !hasUserAgent {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE feeds ADD COLUMN user_agent TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if !hasRequestCookie {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE feeds ADD COLUMN request_cookie TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if !hasArchivedAt {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE feeds ADD COLUMN archived_at DATETIME`); err != nil {
			return err
		}
	}
	if !hasUnsubscribedAt {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE feeds ADD COLUMN unsubscribed_at DATETIME`); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureAssetURLCacheTable(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS asset_url_cache (
			source_url TEXT PRIMARY KEY,
			asset_path TEXT NOT NULL,
			etag TEXT NOT NULL DEFAULT '',
			last_modified TEXT NOT NULL DEFAULT '',
			verified_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_asset_url_cache_asset_path ON asset_url_cache(asset_path);
	`)
	return err
}

func (s *Store) ensureAnnotationsTable(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS entry_annotations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			view_mode TEXT NOT NULL DEFAULT 'feed' CHECK (view_mode IN ('feed', 'fulltext')),
			quote_text TEXT NOT NULL,
			prefix_context TEXT NOT NULL DEFAULT '',
			suffix_context TEXT NOT NULL DEFAULT '',
			color TEXT NOT NULL DEFAULT 'yellow' CHECK (color IN ('yellow', 'green', 'blue', 'pink')),
			note TEXT NOT NULL DEFAULT '',
			sync_seq INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_entry_annotations_user_entry ON entry_annotations(user_id, entry_id, id ASC);
		CREATE INDEX IF NOT EXISTS idx_entry_annotations_user_updated ON entry_annotations(user_id, updated_at DESC, id DESC);
		CREATE TABLE IF NOT EXISTS deleted_annotations (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			annotation_id INTEGER NOT NULL,
			sync_seq INTEGER NOT NULL,
			deleted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, annotation_id)
		);
		CREATE INDEX IF NOT EXISTS idx_deleted_annotations_user_seq ON deleted_annotations(user_id, sync_seq);
		CREATE TABLE IF NOT EXISTS entry_annotation_comments (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			annotation_id INTEGER NOT NULL REFERENCES entry_annotations(id) ON DELETE CASCADE,
			content TEXT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_entry_annotation_comments_ann ON entry_annotation_comments(annotation_id, id ASC);
	`); err != nil {
		return err
	}

	rows, err := s.DB.QueryContext(ctx, `PRAGMA table_info(entry_annotations)`)
	if err != nil {
		return err
	}
	hasSyncSeq := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil && name == "sync_seq" {
			hasSyncSeq = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if !hasSyncSeq {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE entry_annotations ADD COLUMN sync_seq INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if _, err := s.DB.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_entry_annotations_user_seq ON entry_annotations(user_id, sync_seq)`); err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO entry_annotation_comments(user_id, annotation_id, content, created_at, updated_at)
		SELECT a.user_id, a.id, TRIM(a.note), a.created_at, a.updated_at
		FROM entry_annotations a
		WHERE TRIM(a.note) != ''
		  AND NOT EXISTS (SELECT 1 FROM entry_annotation_comments c WHERE c.annotation_id = a.id)
	`)
	return err
}

func (s *Store) ensureUserSecretsTable(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS user_secrets (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			key TEXT NOT NULL,
			value TEXT NOT NULL,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, key)
		);
	`)
	return err
}

func (s *Store) ensureUnsubscribedHistoryTable(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS unsubscribed_feed_history (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			canonical_url TEXT NOT NULL,
			feed_url TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			cleanup_mode TEXT NOT NULL DEFAULT 'none',
			unsubscribed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, canonical_url)
		);
		CREATE INDEX IF NOT EXISTS idx_unsub_history_user ON unsubscribed_feed_history(user_id, unsubscribed_at DESC);
	`)
	return err
}

// GetOrCreateInternalSecret returns an internal secret stored in settings (never exposed via GetGlobalSettings).
func (s *Store) GetOrCreateInternalSecret(ctx context.Context, key string) (string, error) {
	if IsGlobalSettingKey(key) || IsUserSettingKey(key) {
		return "", fmt.Errorf("key %q collides with user-visible setting", key)
	}
	var val string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if err == nil && strings.TrimSpace(val) != "" {
		return val, nil
	}
	buf := make([]byte, 32)
	if _, rErr := rand.Read(buf); rErr != nil {
		return "", rErr
	}
	generated := hex.EncodeToString(buf)
	if _, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO settings(key, value) VALUES (?, ?)`, key, generated); err != nil {
		return "", err
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&val); err != nil {
		return "", err
	}
	return val, nil
}

func (s *Store) ensurePrunedEntryGUIDsTable(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS pruned_entry_guids (
			feed_id INTEGER NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
			guid TEXT NOT NULL,
			pruned_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (feed_id, guid)
		)
	`)
	return err
}

// ListPrunedGUIDsForFeed returns the set of entry GUIDs previously deleted by retention pruning for feedID.
