package db

import (
	"context"
	"fmt"

	"github.com/feedweir/feedweir/internal/applog"
)

func (s *Store) migrateV1ToV2(ctx context.Context) error {
	applog.L("db").Info("migrating database schema", "from_version", 1, "to_version", 2)
	// Ensure feed_title_snapshot exists on legacy entries if migrating from early v1
	if err := s.ensureEntryColumns(ctx); err != nil {
		return err
	}

	if _, err := s.DB.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer func() {
		_, _ = s.DB.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
	}()

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// 1. users -> users_v2 (existing id=1 becomes admin)
	stmts := []string{
		`CREATE TABLE users_v2 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
			disabled INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`INSERT INTO users_v2(id, username, password_hash, role, disabled, created_at, updated_at)
		 SELECT id, username, password_hash, CASE WHEN id = 1 THEN 'admin' ELSE 'user' END, 0, created_at, updated_at FROM users;`,
		`DROP TABLE users;`,
		`ALTER TABLE users_v2 RENAME TO users;`,

		// 2. folders -> folders_v2
		`CREATE TABLE folders_v2 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL DEFAULT 1 REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			sort_order INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(user_id, name)
		);`,
		`INSERT INTO folders_v2(id, user_id, name, sort_order, created_at)
		 SELECT id, 1, name, sort_order, created_at FROM folders;`,
		`DROP TABLE folders;`,
		`ALTER TABLE folders_v2 RENAME TO folders;`,

		// 3. feeds -> feeds_v2
		`CREATE TABLE feeds_v2 (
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
			is_pinned INTEGER NOT NULL DEFAULT 0,
			refresh_interval_min INTEGER NOT NULL DEFAULT 30,
			last_fetched_at DATETIME,
			next_fetch_at DATETIME,
			last_error TEXT NOT NULL DEFAULT '',
			error_count INTEGER NOT NULL DEFAULT 0,
			scraper_selector TEXT NOT NULL DEFAULT '',
			user_agent TEXT NOT NULL DEFAULT '',
			request_cookie TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(user_id, feed_url)
		);`,
		`INSERT INTO feeds_v2(
			id, user_id, folder_id, title, feed_url, site_url, description, icon_url,
			etag, last_modified, auto_fulltext, use_proxy, refresh_interval_min,
			last_fetched_at, last_error, error_count, created_at, updated_at
		) SELECT
			id, 1, folder_id, title, feed_url, site_url, description, icon_url,
			etag, last_modified, auto_fulltext, use_proxy, refresh_interval_min,
			last_fetched_at, last_error, error_count, created_at, updated_at
		FROM feeds;`,
		`DROP TABLE feeds;`,
		`ALTER TABLE feeds_v2 RENAME TO feeds;`,

		// 4. entries -> entries_v2
		`CREATE TABLE entries_v2 (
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
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(feed_id, guid)
		);`,
		`INSERT INTO entries_v2(
			id, user_id, feed_id, feed_title_snapshot, guid, title, url, author, summary,
			content_html, fulltext_html, has_fulltext, thumbnail_url,
			enclosure_url, enclosure_type, enclosure_length, published_at,
			is_read, is_read_later, is_media_archived, is_media_pinned, created_at
		) SELECT
			id, 1, feed_id, feed_title_snapshot, guid, title, url, author, summary,
			content_html, fulltext_html, has_fulltext, thumbnail_url,
			enclosure_url, enclosure_type, enclosure_length, published_at,
			is_read, is_read_later, is_media_archived, is_media_archived, created_at
		FROM entries;`,
		`DROP TABLE entries;`,
		`ALTER TABLE entries_v2 RENAME TO entries;`,

		// 5. tags -> tags_v2
		`CREATE TABLE tags_v2 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL DEFAULT 1 REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			color TEXT NOT NULL DEFAULT '#3b82f6',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(user_id, name)
		);`,
		`INSERT INTO tags_v2(id, user_id, name, color, created_at)
		 SELECT id, 1, name, color, created_at FROM tags;`,
		`DROP TABLE tags;`,
		`ALTER TABLE tags_v2 RENAME TO tags;`,

		// 6. Recreate indexes & user_settings
		`CREATE INDEX IF NOT EXISTS idx_entries_user_published ON entries(user_id, published_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_entries_feed_published ON entries(feed_id, published_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_entries_read_later ON entries(user_id, is_read_later, published_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_entries_is_read ON entries(user_id, is_read, published_at DESC);`,
		`CREATE TABLE IF NOT EXISTS user_settings (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			key TEXT NOT NULL,
			value TEXT NOT NULL,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, key)
		);`,
	}

	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("v1->v2 migration step failed: %w", err)
		}
	}

	// Copy user-scoped setting keys to user_settings for user_id=1 (if user 1 exists)
	var hasUser1 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id = 1`).Scan(&hasUser1); err != nil {
		return fmt.Errorf("v1->v2 migration user check failed: %w", err)
	}
	if hasUser1 > 0 {
		for key := range userSettingDefaults() {
			if _, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO user_settings(user_id, key, value, updated_at)
				SELECT 1, key, value, updated_at FROM settings WHERE key = ?
			`, key); err != nil {
				return fmt.Errorf("v1->v2 migration copy setting %q failed: %w", key, err)
			}
		}
	}

	// Verify foreign key integrity before committing so any violation rolls back atomically
	fkRows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	hasFKViolation := fkRows.Next()
	fkRows.Close()
	if hasFKViolation {
		return fmt.Errorf("foreign key violation detected after v1->v2 migration")
	}

	if _, err := tx.ExecContext(ctx, `PRAGMA user_version = 2`); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	if _, err := s.DB.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return err
	}

	if err := s.ensureSessionColumns(ctx); err != nil {
		return err
	}
	if err := s.ensureFeedColumns(ctx); err != nil {
		return err
	}
	if err := s.ensureEntryColumns(ctx); err != nil {
		return err
	}
	if err := s.ensureSyncTables(ctx); err != nil {
		return err
	}
	if err := s.ensureAssetURLCacheTable(ctx); err != nil {
		return err
	}
	if err := s.ensureAnnotationsTable(ctx); err != nil {
		return err
	}
	if err := s.ensureEntryLinksTable(ctx); err != nil {
		return err
	}
	if err := s.ensureEntryEmbeddingsTable(ctx); err != nil {
		return err
	}
	if err := s.ensureUserSecretsTable(ctx); err != nil {
		return err
	}
	if err := s.ensureUnsubscribedHistoryTable(ctx); err != nil {
		return err
	}
	if err := s.ensureFeedArchiveRulesTable(ctx); err != nil {
		return err
	}
	if err := s.ensureIngestRulesTable(ctx); err != nil {
		return err
	}
	if err := s.ensureSiYuanTables(ctx); err != nil {
		return err
	}
	if err := s.ensurePrunedEntryGUIDsTable(ctx); err != nil {
		return err
	}
	if err := s.ensurePerformanceIndexes(ctx); err != nil {
		return err
	}
	if err := s.ensureContentlessFTS(ctx); err != nil {
		return err
	}

	return s.ensureDefaultSettings(ctx)
}
