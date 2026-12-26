package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/readability"
)

var (
	ErrForbiddenSetting = errors.New("only admin can modify global system settings")
	ErrInvalidSetting   = errors.New("invalid setting value")
	ErrProtectedAdmin   = errors.New("cannot delete admin user")
)

// hasASCIIControlChars reports whether s contains ASCII control characters (0x00..0x1f or 0x7f).
func hasASCIIControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// CanonicalFeedURLKey normalizes a feed URL for deduplication across case, default ports, fragments, and trailing slashes.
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

// IsValidFeedDefaultView reports whether v is a valid per-feed reading mode option.
func IsValidFeedDefaultView(v string) bool {
	switch v {
	case "global", "feed", "fulltext", "embed":
		return true
	default:
		return false
	}
}

// IsValidFeedMarginNotesMode reports whether v is a valid per-feed margin notes override option.
func IsValidFeedMarginNotesMode(v string) bool {
	switch v {
	case "global", "on", "off":
		return true
	default:
		return false
	}
}

// IsValidDefaultReadMode reports whether v is a valid user-level default reading mode.
func IsValidDefaultReadMode(v string) bool {
	switch v {
	case "feed", "fulltext", "embed":
		return true
	default:
		return false
	}
}

func isValidTheme(v string) bool {
	switch v {
	case "auto", "light", "sepia", "dark":
		return true
	default:
		return false
	}
}

func isValidThemeMode(v string) bool {
	switch v {
	case "auto", "light", "dark":
		return true
	default:
		return false
	}
}

func isValidLightTheme(v string) bool {
	switch v {
	case "pure-white", "rose-paper", "warm-sand", "cream-blue",
		"blush-paper", "soft-amber", "parchment", "vintage-gold",
		"cool-mint", "slate-mist", "olive-paper", "sage-light",
		"warm-gray", "aqua-tint", "ice-blue", "blue-gray":
		return true
	default:
		return false
	}
}

func isValidDarkTheme(v string) bool {
	switch v {
	case "zinc-dark", "oled-black", "rose-dark", "espresso-dark",
		"midnight-orange", "charcoal-pink", "obsidian-mint", "deep-jade",
		"slate-mint", "teal-dark", "slate-blue", "olive-dark",
		"forest-oled", "purple-night", "magenta-oled", "navy-gold":
		return true
	default:
		return false
	}
}

func isValidFontFamily(v string) bool {
	switch v {
	case "sans", "serif", "mono":
		return true
	default:
		return false
	}
}

func isValidStartPage(v string) bool {
	if v == "all" || v == "last" || v == "read_later" || v == "pinned" || v == "today" || v == "history" {
		return true
	}
	for _, prefix := range []string{"feed:", "folder:", "tag:"} {
		if strings.HasPrefix(v, prefix) {
			id, err := strconv.ParseInt(strings.TrimPrefix(v, prefix), 10, 64)
			return err == nil && id > 0
		}
	}
	return false
}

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

func (s *Store) migrate(ctx context.Context) error {
	var userVer int
	if err := s.DB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&userVer); err != nil {
		return err
	}

	if userVer >= 2 {
		if _, err := s.DB.ExecContext(ctx, schemaV2SQL); err != nil {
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

	// Check if v1 tables already exist
	var usersTableCount int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='users'`).Scan(&usersTableCount); err != nil {
		return err
	}

	if usersTableCount == 0 {
		applog.L("db").Info("initializing database schema", "to_version", 2)
		if _, err := s.DB.ExecContext(ctx, schemaV2SQL); err != nil {
			return err
		}
		if _, err := s.DB.ExecContext(ctx, `PRAGMA user_version = 2`); err != nil {
			return err
		}
		if err := s.ensureSyncTables(ctx); err != nil {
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

	return s.migrateV1ToV2(ctx)
}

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
	if err := s.ensurePerformanceIndexes(ctx); err != nil {
		return err
	}
	if err := s.ensureContentlessFTS(ctx); err != nil {
		return err
	}

	return s.ensureDefaultSettings(ctx)
}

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

// RepairFTSIndex reconciles orphan or missing entries_fts rows in bounded batches.
func (s *Store) RepairFTSIndex(ctx context.Context, extractPlainText func(string) string) (repaired int, removedOrphans int, err error) {
	readTx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, err
	}
	var entryCount, ftsCount, hasMissing int
	if err := readTx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries`).Scan(&entryCount); err != nil {
		_ = readTx.Rollback()
		return 0, 0, err
	}
	if err := readTx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts`).Scan(&ftsCount); err != nil {
		_ = readTx.Rollback()
		return 0, 0, err
	}
	if err := readTx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM entries e LEFT JOIN entries_fts f ON f.rowid = e.id WHERE f.rowid IS NULL)`).Scan(&hasMissing); err != nil {
		_ = readTx.Rollback()
		return 0, 0, err
	}
	if entryCount == ftsCount && hasMissing == 0 {
		_ = readTx.Rollback()
		return 0, 0, nil
	}

	var missingIDs []int64
	if hasMissing != 0 {
		rows, qErr := readTx.QueryContext(ctx, `
			SELECT e.id FROM entries e
			LEFT JOIN entries_fts f ON f.rowid = e.id
			WHERE f.rowid IS NULL
			ORDER BY e.id ASC
		`)
		if qErr != nil {
			_ = readTx.Rollback()
			return 0, 0, qErr
		}
		for rows.Next() {
			var id int64
			if scanErr := rows.Scan(&id); scanErr != nil {
				rows.Close()
				_ = readTx.Rollback()
				return 0, 0, scanErr
			}
			missingIDs = append(missingIDs, id)
		}
		if rowsErr := rows.Err(); rowsErr != nil {
			rows.Close()
			_ = readTx.Rollback()
			return 0, 0, rowsErr
		}
		rows.Close()
	}
	_ = readTx.Rollback()

	if res, dErr := s.DB.ExecContext(ctx, `DELETE FROM entries_fts WHERE NOT EXISTS (SELECT 1 FROM entries e WHERE e.id = entries_fts.rowid)`); dErr != nil {
		return 0, 0, dErr
	} else {
		n, _ := res.RowsAffected()
		removedOrphans = int(n)
	}

	const batchSize = 100
	for start := 0; start < len(missingIDs); start += batchSize {
		if ctx.Err() != nil {
			return repaired, removedOrphans, ctx.Err()
		}
		end := start + batchSize
		if end > len(missingIDs) {
			end = len(missingIDs)
		}
		tx, txErr := s.DB.BeginTx(ctx, nil)
		if txErr != nil {
			return repaired, removedOrphans, txErr
		}
		for _, id := range missingIDs[start:end] {
			var title, summary, contentHTML, fulltextHTML string
			if qErr := tx.QueryRowContext(ctx,
				`SELECT title, summary, content_html, fulltext_html FROM entries WHERE id = ?`,
				id,
			).Scan(&title, &summary, &contentHTML, &fulltextHTML); qErr != nil {
				if errors.Is(qErr, sql.ErrNoRows) {
					continue
				}
				_ = tx.Rollback()
				return repaired, removedOrphans, qErr
			}
			contentText := contentHTML
			fulltextText := fulltextHTML
			if extractPlainText != nil {
				contentText = extractPlainText(contentHTML)
				fulltextText = extractPlainText(fulltextHTML)
			}
			if fErr := SyncEntryFTSTx(ctx, tx, id, title, summary, contentText, fulltextText); fErr != nil {
				_ = tx.Rollback()
				return repaired, removedOrphans, fErr
			}
			repaired++
		}
		if cErr := tx.Commit(); cErr != nil {
			return repaired, removedOrphans, cErr
		}
	}
	return repaired, removedOrphans, nil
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

// UnsubscribedFeedRecord captures a previously unsubscribed feed URL for deferred OPML import prompts.
type UnsubscribedFeedRecord struct {
	CanonicalURL   string
	FeedURL        string
	Title          string
	CleanupMode    string
	UnsubscribedAt time.Time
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

func globalSettingDefaults() map[string]string {
	return map[string]string{
		"proxy_url":               "",
		"renderer_url":            "",
		"renderer_token":          "",
		"default_refresh_min":       "30",
		"initial_fetch_max_entries": "0",
		"retention_days":            "180",
		"unread_retention_days":   "180",
		"max_user_retention_days": "0",
		"archive_all_media":       "true",
		"archive_media_on_save":   "true",
		"backup_enabled":          "true",
		"backup_hour":             "3",
		"backup_keep_count":       "14",
		"embedding_enabled":       "false",
		"embedding_base_url":      "",
		"embedding_model":         "",
		"embedding_api_key":       "",
		"embedding_dimensions":    "",
	}
}

func userSettingDefaults() map[string]string {
	defaultViewDesktop, _ := json.Marshal(map[string]any{
		"layout":             "magazine",
		"sort_asc":           false,
		"mark_read_on_scroll": false,
		"show_thumbnail":     true,
		"summary_lines":      2,
		"open_in_new_tab":    false,
		"only_unread":        false,
	})
	defaultViewMobile, _ := json.Marshal(map[string]any{
		"layout":             "magazine",
		"sort_asc":           false,
		"mark_read_on_scroll": false,
		"show_thumbnail":     true,
		"summary_lines":      2,
		"open_in_new_tab":    false,
		"only_unread":        false,
	})
	return map[string]string{
		"theme":                  "auto",
		"theme_mode":             "auto",
		"light_theme":            "pure-white",
		"dark_theme":             "zinc-dark",
		"eink_mode":              "false",
		"font_size":              "17",
		"font_family":            "sans",
		"line_height":            "1.78",
		"content_width":          "720",
		"start_page":             "all",
		"lazy_load_images":       "true",
		"hide_toolbar_on_scroll": "false",
		"click_to_page":          "false",
		"wrap_code_blocks":       "true",
		"show_feed_icons":        "true",
		"show_failed_feed_badge": "true",
		"show_reading_progress":      "false",
		"user_retention_days":        "",
		"user_unread_retention_days": "",
		"webdav_enabled":             "false",
		"webdav_url":                 "",
		"webdav_username":            "",
		"webdav_path":                "/FeedWeir",
		"webdav_mode":                "profile",
		"webdav_asset_scope":         "protected",
		"webdav_keep_count":          "10",
		"custom_css":                 "",
		"default_read_mode":      "feed",
		"view_desktop_global":      string(defaultViewDesktop),
		"view_mobile_global":       string(defaultViewMobile),
		"view_feed_overrides":      "{}",
		"annotation_margin_notes":  "false",
		"annotation_mark_style":    "underline",
		"annotation_display_mode":  "popup",
		"reader_toc_enabled":       "true",
		"reader_side_panel_tab":    "",
		"annotations_panel_pinned": "false",
		"annotations_panel_width":  "320",
		"collapsed_folder_ids":     "[]",
		"last_workspace_state":     "",
		"mcp_write_enabled":        "false",
		"reader_paper_theme":       "",
		"reader_toolbar_pins":      "",
		"list_infinite_scroll":     "true",
		"onboarding_dismissed":     "false",
		"cross_feed_dedup_enabled": "false",
	}
}

func defaultSettingsMap() map[string]string {
	res := make(map[string]string)
	for k, v := range globalSettingDefaults() {
		res[k] = v
	}
	for k, v := range userSettingDefaults() {
		res[k] = v
	}
	return res
}

var (
	globalSettingKeySet = func() map[string]struct{} {
		m := make(map[string]struct{})
		for k := range globalSettingDefaults() {
			m[k] = struct{}{}
		}
		return m
	}()
	userSettingKeySet = func() map[string]struct{} {
		m := make(map[string]struct{})
		for k := range userSettingDefaults() {
			m[k] = struct{}{}
		}
		return m
	}()
)

// IsGlobalSettingKey reports whether key belongs to system-wide settings.
func IsGlobalSettingKey(key string) bool {
	_, ok := globalSettingKeySet[key]
	return ok
}

// IsUserSettingKey reports whether key belongs to per-user preference settings.
func IsUserSettingKey(key string) bool {
	_, ok := userSettingKeySet[key]
	return ok
}

func (s *Store) ensureDefaultSettings(ctx context.Context) error {
	for k, v := range globalSettingDefaults() {
		if _, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO settings(key, value) VALUES (?, ?)`, k, v); err != nil {
			return err
		}
	}
	// Record when entry open tracking started so legacy entries with opened_at IS NULL
	// do not trigger day-one false positives in feed health low-signal checks.
	if _, err := s.DB.ExecContext(ctx,
		`INSERT OR IGNORE INTO settings(key, value) VALUES ('open_tracking_started_at', ?)`,
		time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		return err
	}
	return nil
}

// GetGlobalSettings returns global system settings merged with defaults.
func (s *Store) GetGlobalSettings(ctx context.Context) (map[string]string, error) {
	res := globalSettingDefaults()
	rows, err := s.DB.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if IsGlobalSettingKey(k) {
			res[k] = v
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Never return plaintext embedding_api_key via settings read APIs; expose boolean presence flag instead.
	if strings.TrimSpace(res["embedding_api_key"]) != "" {
		res["embedding_has_api_key"] = "true"
	} else {
		res["embedding_has_api_key"] = "false"
	}
	res["embedding_api_key"] = ""
	return res, nil
}

// GetUserSettings returns per-user preferences merged with defaults.
func (s *Store) GetUserSettings(ctx context.Context, userID int64) (map[string]string, error) {
	res := userSettingDefaults()
	seen := make(map[string]bool)
	rows, err := s.DB.QueryContext(ctx, `SELECT key, value FROM user_settings WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if IsUserSettingKey(k) {
			res[k] = v
			seen[k] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Smoothly derive theme_mode/light_theme for legacy records that only persisted "theme".
	if !seen["theme_mode"] && seen["theme"] {
		switch res["theme"] {
		case "dark":
			res["theme_mode"] = "dark"
		case "light":
			res["theme_mode"] = "light"
		case "sepia":
			res["theme_mode"] = "light"
			if !seen["light_theme"] {
				res["light_theme"] = "warm-sand"
			}
		case "auto":
			res["theme_mode"] = "auto"
		}
	}
	// Keep annotation_display_mode and legacy annotation_margin_notes consistent when only one key was persisted.
	if seen["annotation_display_mode"] && !seen["annotation_margin_notes"] {
		if res["annotation_display_mode"] == "sidebar" {
			res["annotation_margin_notes"] = "true"
		} else {
			res["annotation_margin_notes"] = "false"
		}
	} else if !seen["annotation_display_mode"] && seen["annotation_margin_notes"] {
		if res["annotation_margin_notes"] == "true" {
			res["annotation_display_mode"] = "sidebar"
		} else {
			res["annotation_display_mode"] = "popup"
		}
	}
	return res, nil
}

// GetEffectiveSettings returns user preferences plus global settings when isAdmin is true.
func (s *Store) GetEffectiveSettings(ctx context.Context, userID int64, isAdmin bool) (map[string]string, error) {
	userMap, err := s.GetUserSettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	globalMap, err := s.GetGlobalSettings(ctx)
	if err != nil {
		return nil, err
	}
	vecAvail := globalMap["embedding_enabled"] == "true" &&
		strings.TrimSpace(globalMap["embedding_base_url"]) != "" &&
		strings.TrimSpace(globalMap["embedding_model"]) != ""
	if vecAvail {
		userMap["vector_available"] = "true"
	} else {
		userMap["vector_available"] = "false"
	}
	if !isAdmin {
		return userMap, nil
	}
	for k, v := range globalMap {
		userMap[k] = v
	}
	return userMap, nil
}

// GetSetting returns a single global setting value or default.
func (s *Store) GetSetting(ctx context.Context, key string) string {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == nil {
		return v
	}
	return defaultSettingsMap()[key]
}

// GetUserSetting returns a single user-scoped setting value from user_settings or its default.
func (s *Store) GetUserSetting(ctx context.Context, userID int64, key string) string {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM user_settings WHERE user_id = ? AND key = ?`, userID, key).Scan(&v)
	if err == nil {
		return v
	}
	if !errors.Is(err, sql.ErrNoRows) {
		applog.L("db").Warn("failed to load user setting, falling back to default", "user_id", userID, "key", key, "error", applog.RedactError(err))
	}
	return userSettingDefaults()[key]
}

// SetInternalSetting persists an internal/admin-only global key without exposing it via public settings APIs.
func (s *Store) SetInternalSetting(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO settings(key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
		key, value,
	)
	return err
}

// SetInternalSettings persists multiple internal/admin-only keys atomically within one transaction.
func (s *Store) SetInternalSettings(ctx context.Context, updates map[string]string) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO settings(key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
	)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, v := range updates {
		if _, err := stmt.ExecContext(ctx, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateSettingsForUser persists user keys to user_settings and global keys (admin only) to settings.
func (s *Store) UpdateSettingsForUser(ctx context.Context, userID int64, isAdmin bool, updates map[string]string) error {
	for k, v := range updates {
		if IsGlobalSettingKey(k) && !isAdmin {
			return ErrForbiddenSetting
		}
		if k == "default_read_mode" && !IsValidDefaultReadMode(v) {
			return fmt.Errorf("%w: invalid default_read_mode %q", ErrInvalidSetting, v)
		}
		if k == "theme" && !isValidTheme(v) {
			return fmt.Errorf("%w: invalid theme %q", ErrInvalidSetting, v)
		}
		if k == "theme_mode" && !isValidThemeMode(v) {
			return fmt.Errorf("%w: invalid theme_mode %q", ErrInvalidSetting, v)
		}
		if k == "light_theme" && !isValidLightTheme(v) {
			return fmt.Errorf("%w: invalid light_theme %q", ErrInvalidSetting, v)
		}
		if k == "dark_theme" && !isValidDarkTheme(v) {
			return fmt.Errorf("%w: invalid dark_theme %q", ErrInvalidSetting, v)
		}
		if k == "font_family" && !isValidFontFamily(v) {
			return fmt.Errorf("%w: invalid font_family %q", ErrInvalidSetting, v)
		}
		if k == "line_height" {
			lh, err := strconv.ParseFloat(v, 64)
			if err != nil || math.IsNaN(lh) || math.IsInf(lh, 0) || lh < 1.3 || lh > 2.4 {
				return fmt.Errorf("%w: invalid line_height %q", ErrInvalidSetting, v)
			}
		}
		if k == "content_width" {
			cw, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || (cw != 0 && (cw < 560 || cw > 1200)) {
				return fmt.Errorf("%w: invalid content_width %q", ErrInvalidSetting, v)
			}
		}
		if k == "start_page" && !isValidStartPage(v) {
			return fmt.Errorf("%w: invalid start_page %q", ErrInvalidSetting, v)
		}
		if k == "retention_days" || k == "unread_retention_days" || k == "max_user_retention_days" {
			days, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || days < 0 || (days > 0 && days < 3) || days > 3650 {
				return fmt.Errorf("%w: %s 须为 0（不清理/不限）或 3~3650 之间的天数", ErrInvalidSetting, k)
			}
		}
		if k == "backup_hour" {
			h, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || h < 0 || h > 23 {
				return fmt.Errorf("%w: backup_hour 须为 0~23 之间的整数", ErrInvalidSetting)
			}
		}
		if k == "backup_keep_count" {
			cnt, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || cnt < 1 || cnt > 100 {
				return fmt.Errorf("%w: backup_keep_count 须为 1~100 之间的整数", ErrInvalidSetting)
			}
		}
		if k == "user_retention_days" || k == "user_unread_retention_days" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				days, err := strconv.Atoi(trimmed)
				if err != nil || days < 0 || (days > 0 && days < 3) || days > 3650 {
					return fmt.Errorf("%w: %s 须留空（跟随全局）、0（不清理）或 3~3650 之间的天数", ErrInvalidSetting, k)
				}
				maxCapStr, hasPendingCap := updates["max_user_retention_days"]
				if !hasPendingCap {
					maxCapStr = s.GetSetting(ctx, "max_user_retention_days")
				}
				if maxCap, cErr := strconv.Atoi(strings.TrimSpace(maxCapStr)); cErr == nil && maxCap > 0 {
					if days == 0 || days > maxCap {
						return fmt.Errorf("%w: 管理员限制个人保留天数上限为 %d 天，不能设为 0 或超过上限", ErrInvalidSetting, maxCap)
					}
				}
			}
		}
		if (k == "archive_all_media" || k == "archive_media_on_save" || k == "show_reading_progress" || k == "eink_mode" || k == "webdav_enabled" || k == "annotation_margin_notes" || k == "annotations_panel_pinned" || k == "show_failed_feed_badge" || k == "reader_toc_enabled" || k == "hide_toolbar_on_scroll" || k == "mcp_write_enabled" || k == "embedding_enabled" || k == "list_infinite_scroll" || k == "onboarding_dismissed" || k == "cross_feed_dedup_enabled") && v != "true" && v != "false" {
			return fmt.Errorf("%w: invalid boolean setting %s=%q", ErrInvalidSetting, k, v)
		}
		if k == "reader_side_panel_tab" && v != "" && v != "toc" && v != "annotations" {
			return fmt.Errorf("%w: invalid reader_side_panel_tab %q", ErrInvalidSetting, v)
		}
		if k == "reader_paper_theme" && v != "" && !isValidLightTheme(v) && !isValidDarkTheme(v) {
			return fmt.Errorf("%w: invalid reader_paper_theme %q", ErrInvalidSetting, v)
		}
		if k == "reader_toolbar_pins" && v != "" {
			if len(v) > 256 {
				return fmt.Errorf("%w: reader_toolbar_pins too large", ErrInvalidSetting)
			}
			var pins []string
			if err := json.Unmarshal([]byte(v), &pins); err != nil || pins == nil {
				return fmt.Errorf("%w: invalid reader_toolbar_pins JSON", ErrInvalidSetting)
			}
			if len(pins) > 3 {
				return fmt.Errorf("%w: reader_toolbar_pins allows at most 3 items", ErrInvalidSetting)
			}
			seenPins := make(map[string]struct{}, len(pins))
			for _, pin := range pins {
				switch pin {
				case "archive_media", "siyuan", "share", "tts", "fullscreen":
				default:
					return fmt.Errorf("%w: invalid reader_toolbar_pins item %q", ErrInvalidSetting, pin)
				}
				if _, dup := seenPins[pin]; dup {
					return fmt.Errorf("%w: duplicate reader_toolbar_pins item %q", ErrInvalidSetting, pin)
				}
				seenPins[pin] = struct{}{}
			}
		}
		if k == "annotation_mark_style" && v != "underline" && v != "highlight" && v != "wavy" {
			return fmt.Errorf("%w: invalid annotation_mark_style %q", ErrInvalidSetting, v)
		}
		if k == "annotation_display_mode" && v != "popup" && v != "sidebar" {
			return fmt.Errorf("%w: invalid annotation_display_mode %q", ErrInvalidSetting, v)
		}
		if k == "annotations_panel_width" {
			pw, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || pw < 260 || pw > 480 {
				return fmt.Errorf("%w: invalid annotations_panel_width %q", ErrInvalidSetting, v)
			}
		}
		if k == "collapsed_folder_ids" {
			if len(v) > 4096 {
				return fmt.Errorf("%w: collapsed_folder_ids too large", ErrInvalidSetting)
			}
			var ids []int64
			if err := json.Unmarshal([]byte(v), &ids); err != nil || ids == nil {
				return fmt.Errorf("%w: invalid collapsed_folder_ids JSON", ErrInvalidSetting)
			}
			for _, id := range ids {
				if id <= 0 {
					return fmt.Errorf("%w: invalid folder id in collapsed_folder_ids", ErrInvalidSetting)
				}
			}
		}
		if k == "last_workspace_state" {
			if len(v) > 2048 {
				return fmt.Errorf("%w: last_workspace_state too large", ErrInvalidSetting)
			}
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				if trimmed == "null" {
					return fmt.Errorf("%w: invalid last_workspace_state JSON", ErrInvalidSetting)
				}
				var ws struct {
					Scope       string   `json:"scope"`
					TargetID    int64    `json:"target_id"`
					EntryID     int64    `json:"entry_id"`
					UpdatedAt   int64    `json:"updated_at"`
					ScrollRatio *float64 `json:"scroll_ratio,omitempty"`
					ReadMode    string   `json:"read_mode,omitempty"`
					DeviceID    string   `json:"device_id,omitempty"`
					DeviceLabel string   `json:"device_label,omitempty"`
					EntryTitle  string   `json:"entry_title,omitempty"`
				}
				if err := json.Unmarshal([]byte(trimmed), &ws); err != nil {
					return fmt.Errorf("%w: invalid last_workspace_state JSON", ErrInvalidSetting)
				}
				if ws.TargetID < 0 || ws.EntryID < 0 || ws.UpdatedAt < 0 {
					return fmt.Errorf("%w: negative id or timestamp in last_workspace_state", ErrInvalidSetting)
				}
				if ws.ScrollRatio != nil && (math.IsNaN(*ws.ScrollRatio) || math.IsInf(*ws.ScrollRatio, 0) || *ws.ScrollRatio < 0 || *ws.ScrollRatio > 1) {
					return fmt.Errorf("%w: invalid scroll_ratio in last_workspace_state", ErrInvalidSetting)
				}
				switch ws.ReadMode {
				case "", "feed", "fulltext", "embed":
				default:
					return fmt.Errorf("%w: invalid read_mode in last_workspace_state", ErrInvalidSetting)
				}
				if utf8.RuneCountInString(ws.DeviceID) > 64 || hasASCIIControlChars(ws.DeviceID) {
					return fmt.Errorf("%w: invalid device_id in last_workspace_state", ErrInvalidSetting)
				}
				if utf8.RuneCountInString(ws.DeviceLabel) > 64 || hasASCIIControlChars(ws.DeviceLabel) {
					return fmt.Errorf("%w: invalid device_label in last_workspace_state", ErrInvalidSetting)
				}
				if utf8.RuneCountInString(ws.EntryTitle) > 240 || hasASCIIControlChars(ws.EntryTitle) {
					return fmt.Errorf("%w: invalid entry_title in last_workspace_state", ErrInvalidSetting)
				}
				switch ws.Scope {
				case "", "all", "today", "history", "pinned", "archived", "read_later", "feed", "folder", "tag", "annotations":
				default:
					return fmt.Errorf("%w: invalid last_workspace_state scope %q", ErrInvalidSetting, ws.Scope)
				}
			}
		}
		if k == "webdav_url" {
			trimmed := strings.TrimSpace(v)
			if len(trimmed) > 512 || strings.ContainsAny(trimmed, "\r\n\x00") {
				return fmt.Errorf("%w: invalid webdav_url", ErrInvalidSetting)
			}
			if trimmed != "" {
				u, uErr := url.Parse(trimmed)
				scheme := ""
				if u != nil {
					scheme = strings.ToLower(u.Scheme)
				}
				if uErr != nil || (scheme != "http" && scheme != "https") || u.Host == "" {
					return fmt.Errorf("%w: webdav_url 须为合法的 http:// 或 https:// 地址", ErrInvalidSetting)
				}
			}
		}
		if k == "webdav_username" {
			if len(v) > 256 || strings.ContainsAny(v, "\r\n\x00") {
				return fmt.Errorf("%w: invalid webdav_username", ErrInvalidSetting)
			}
		}
		if k == "webdav_path" {
			trimmed := strings.TrimSpace(v)
			if len(trimmed) > 256 || strings.ContainsAny(trimmed, "\r\n\x00\\") {
				return fmt.Errorf("%w: invalid webdav_path", ErrInvalidSetting)
			}
			for _, seg := range strings.Split(trimmed, "/") {
				if seg == ".." {
					return fmt.Errorf("%w: webdav_path 不能包含 ..", ErrInvalidSetting)
				}
			}
		}
		if k == "proxy_url" {
			if _, pErr := httputil.NormalizeProxyURL(v); pErr != nil {
				return fmt.Errorf("%w: invalid proxy_url: %v", ErrInvalidSetting, pErr)
			}
		}
		if k == "webdav_mode" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "profile" && trimmed != "full" && trimmed != "db" {
				return fmt.Errorf("%w: webdav_mode 须为 profile、full 或 db", ErrInvalidSetting)
			}
			if trimmed == "db" && !isAdmin {
				return fmt.Errorf("%w: 仅管理员可开启整库 SQLite 快照备份", ErrForbiddenSetting)
			}
		}
		if k == "webdav_asset_scope" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "protected" && trimmed != "none" && trimmed != "all" {
				return fmt.Errorf("%w: webdav_asset_scope 须为 protected、none 或 all", ErrInvalidSetting)
			}
		}
		if k == "webdav_keep_count" {
			cnt, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || cnt < 1 || cnt > 100 {
				return fmt.Errorf("%w: webdav_keep_count 须为 1~100 之间的整数", ErrInvalidSetting)
			}
		}
		if k == "view_feed_overrides" {
			var obj map[string]json.RawMessage
			if err := json.Unmarshal([]byte(v), &obj); err != nil || obj == nil {
				return fmt.Errorf("%w: invalid view_feed_overrides JSON", ErrInvalidSetting)
			}
		}
		if k == "view_feed_overrides_patch" {
			if len(v) > 65536 {
				return fmt.Errorf("%w: view_feed_overrides_patch too large", ErrInvalidSetting)
			}
			var obj map[string]json.RawMessage
			if err := json.Unmarshal([]byte(v), &obj); err != nil || obj == nil {
				return fmt.Errorf("%w: invalid view_feed_overrides_patch JSON", ErrInvalidSetting)
			}
		}
		if k == "renderer_url" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				if strings.ContainsAny(trimmed, "\r\n\x00") {
					return fmt.Errorf("%w: invalid renderer_url", ErrInvalidSetting)
				}
				u, uErr := url.Parse(trimmed)
				scheme := ""
				if u != nil {
					scheme = strings.ToLower(u.Scheme)
				}
				if uErr != nil || (scheme != "http" && scheme != "https") || u.Host == "" {
					return fmt.Errorf("%w: renderer_url 须为合法的 http:// 或 https:// 地址", ErrInvalidSetting)
				}
			}
		}
		if k == "renderer_token" {
			if len(v) > 512 || strings.ContainsAny(v, "\r\n\x00") {
				return fmt.Errorf("%w: invalid renderer_token", ErrInvalidSetting)
			}
		}
		if k == "embedding_base_url" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				if len(trimmed) > 512 || strings.ContainsAny(trimmed, "\r\n\x00") {
					return fmt.Errorf("%w: invalid embedding_base_url", ErrInvalidSetting)
				}
				u, uErr := url.Parse(trimmed)
				scheme := ""
				if u != nil {
					scheme = strings.ToLower(u.Scheme)
				}
				if uErr != nil || (scheme != "http" && scheme != "https") || u.Host == "" {
					return fmt.Errorf("%w: embedding_base_url 须为合法的 http:// 或 https:// 地址", ErrInvalidSetting)
				}
			}
		}
		if k == "embedding_model" {
			trimmed := strings.TrimSpace(v)
			if len(trimmed) > 128 || strings.ContainsAny(trimmed, "\r\n\x00") {
				return fmt.Errorf("%w: invalid embedding_model", ErrInvalidSetting)
			}
		}
		if k == "embedding_api_key" {
			if len(v) > 512 || strings.ContainsAny(v, "\r\n\x00") {
				return fmt.Errorf("%w: invalid embedding_api_key", ErrInvalidSetting)
			}
		}
		if k == "embedding_dimensions" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				d, dErr := strconv.Atoi(trimmed)
				if dErr != nil || d < 0 || d > 4096 {
					return fmt.Errorf("%w: embedding_dimensions 须为 0~4096 之间的整数", ErrInvalidSetting)
				}
			}
		}
		if k == "initial_fetch_max_entries" {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 || n > 1000 {
				return fmt.Errorf("%w: initial_fetch_max_entries 须为 0~1000 之间的整数", ErrInvalidSetting)
			}
		}
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	userStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO user_settings(user_id, key, value, updated_at) VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return err
	}
	defer userStmt.Close()

	globalStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO settings(key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return err
	}
	defer globalStmt.Close()

	effectiveUpdates := make(map[string]string, len(updates)+2)
	for k, v := range updates {
		switch k {
		case "view_feed_overrides_patch":
			continue
		case "proxy_url":
			normProxy, _ := httputil.NormalizeProxyURL(v)
			effectiveUpdates[k] = normProxy
		case "user_retention_days", "user_unread_retention_days", "retention_days", "unread_retention_days", "max_user_retention_days", "backup_hour", "backup_keep_count", "webdav_keep_count", "webdav_url", "webdav_path", "webdav_mode", "webdav_asset_scope", "content_width", "annotations_panel_width", "initial_fetch_max_entries":
			effectiveUpdates[k] = strings.TrimSpace(v)
		default:
			effectiveUpdates[k] = v
		}
	}
	if patchRaw, hasPatch := updates["view_feed_overrides_patch"]; hasPatch {
		var patchObj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(patchRaw), &patchObj); err == nil {
			baseRaw := effectiveUpdates["view_feed_overrides"]
			if _, hasDirect := effectiveUpdates["view_feed_overrides"]; !hasDirect {
				if qErr := tx.QueryRowContext(ctx, `SELECT value FROM user_settings WHERE user_id = ? AND key = 'view_feed_overrides'`, userID).Scan(&baseRaw); qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
					return qErr
				}
			}
			merged := make(map[string]json.RawMessage)
			if strings.TrimSpace(baseRaw) != "" {
				_ = json.Unmarshal([]byte(baseRaw), &merged)
			}
			for key, rawVal := range patchObj {
				trimmedVal := strings.TrimSpace(string(rawVal))
				if trimmedVal == "" || trimmedVal == "null" {
					delete(merged, key)
				} else {
					merged[key] = rawVal
				}
			}
			mergedBytes, err := json.Marshal(merged)
			if err != nil {
				return err
			}
			effectiveUpdates["view_feed_overrides"] = string(mergedBytes)
		}
	}
	if legacyTheme, hasLegacy := updates["theme"]; hasLegacy {
		if _, hasMode := updates["theme_mode"]; !hasMode {
			switch legacyTheme {
			case "dark":
				effectiveUpdates["theme_mode"] = "dark"
			case "light":
				effectiveUpdates["theme_mode"] = "light"
			case "sepia":
				effectiveUpdates["theme_mode"] = "light"
				if _, hasLightTheme := updates["light_theme"]; !hasLightTheme {
					effectiveUpdates["light_theme"] = "warm-sand"
				}
			case "auto":
				effectiveUpdates["theme_mode"] = "auto"
			}
		}
	} else if mode, hasMode := updates["theme_mode"]; hasMode {
		switch mode {
		case "dark":
			effectiveUpdates["theme"] = "dark"
		case "auto":
			effectiveUpdates["theme"] = "auto"
		case "light":
			lightTheme, ok := updates["light_theme"]
			if !ok {
				_ = tx.QueryRowContext(ctx, `SELECT value FROM user_settings WHERE user_id = ? AND key = 'light_theme'`, userID).Scan(&lightTheme)
			}
			if lightTheme == "warm-sand" {
				effectiveUpdates["theme"] = "sepia"
			} else {
				effectiveUpdates["theme"] = "light"
			}
		}
	}
	// Keep annotation_display_mode and legacy annotation_margin_notes mirrored across clients (Web/Desktop/HarmonyOS).
	if displayMode, hasDisplayMode := updates["annotation_display_mode"]; hasDisplayMode {
		if _, hasMargin := updates["annotation_margin_notes"]; !hasMargin {
			if displayMode == "sidebar" {
				effectiveUpdates["annotation_margin_notes"] = "true"
			} else {
				effectiveUpdates["annotation_margin_notes"] = "false"
			}
		}
	} else if marginNotes, hasMargin := updates["annotation_margin_notes"]; hasMargin {
		if marginNotes == "true" {
			effectiveUpdates["annotation_display_mode"] = "sidebar"
		} else {
			effectiveUpdates["annotation_display_mode"] = "popup"
		}
	}

	updatedUserSetting := false
	for k, v := range effectiveUpdates {
		if IsUserSettingKey(k) {
			if _, err := userStmt.ExecContext(ctx, userID, k, v); err != nil {
				return err
			}
			updatedUserSetting = true
		} else if IsGlobalSettingKey(k) && isAdmin {
			if _, err := globalStmt.ExecContext(ctx, k, v); err != nil {
				return err
			}
		}
	}
	if updatedUserSetting && userID > 0 {
		seq, err := NextSyncSeqTx(ctx, tx, 1)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_secrets(user_id, key, value, updated_at)
			VALUES (?, ?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(user_id, key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
		`, userID, SecretSettingsSyncSeq, strconv.FormatInt(seq, 10)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SyncEntryFTSTx updates the FTS5 index row for an entry inside an existing transaction.
func SyncEntryFTSTx(ctx context.Context, tx *sql.Tx, entryID int64, title, summary, contentText, fulltextText string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM entries_fts WHERE rowid = ?`, entryID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO entries_fts(rowid, title, summary, content_text, fulltext_text) VALUES (?, ?, ?, ?, ?)`,
		entryID, title, summary, contentText, fulltextText,
	)
	return err
}

// SyncEntryFTS updates the FTS5 index row for an entry atomically.
func (s *Store) SyncEntryFTS(ctx context.Context, entryID int64, title, summary, contentText, fulltextText string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := SyncEntryFTSTx(ctx, tx, entryID, title, summary, contentText, fulltextText); err != nil {
		return err
	}
	return tx.Commit()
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
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM sync_meta WHERE key = 'last_seq'), 0)`).Scan(&seq)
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

// Tag represents a user-defined article label.
type Tag struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Name      string    `json:"name"`
	Color     string    `json:"color"`
	Count     int       `json:"count"`
	CreatedAt time.Time `json:"created_at"`
}

// Entry represents a feed article.
type Entry struct {
	ID              int64     `json:"id"`
	PublicID        string    `json:"public_id,omitempty"`
	UserID          int64     `json:"user_id"`
	FeedID          int64     `json:"feed_id"`
	FeedTitle       string    `json:"feed_title"`
	FeedIconURL     string    `json:"feed_icon_url"`
	FeedSiteURL     string    `json:"feed_site_url"`
	GUID            string    `json:"guid"`
	Title           string    `json:"title"`
	URL             string    `json:"url"`
	Author          string    `json:"author"`
	Summary         string    `json:"summary"`
	ContentHTML     string    `json:"content_html"`
	FulltextHTML    string    `json:"fulltext_html"`
	HasFulltext     bool      `json:"has_fulltext"`
	ThumbnailURL    string    `json:"thumbnail_url"`
	EnclosureURL    string    `json:"enclosure_url"`
	EnclosureType   string    `json:"enclosure_type"`
	EnclosureLength int64     `json:"enclosure_length"`
	PublishedAt     time.Time `json:"published_at"`
	IsRead          bool      `json:"is_read"`
	IsReadLater     bool      `json:"is_read_later"`
	IsMediaArchived bool       `json:"is_media_archived"`
	IsMediaPinned   bool       `json:"is_media_pinned"`
	IsArchived      bool       `json:"is_archived,omitempty"`
	ArchivedAt      *time.Time `json:"archived_at,omitempty"`
	SyncSeq         int64      `json:"sync_seq"`
	UpdatedAt       time.Time `json:"updated_at"`
	CreatedAt       time.Time `json:"created_at"`
	Tags            []Tag     `json:"tags"`
	MatchSnippet    string    `json:"match_snippet,omitempty"`
}

// EntryFilter specifies query filters for listing entries.
type EntryFilter struct {
	UserID          int64
	Scope           string // "all", "today", "history", "pinned", "archived", "read_later", "tag", "folder", "feed"
	TargetID        int64
	OnlyUnread      bool
	IncludeArchived bool
	ArchivedOnly    bool
	SortAsc         bool
	OmitContent     bool
	Since           *time.Time
	Query           string
	Limit           int
	Offset          int
}

// ListEntries returns entries matching the filter along with total count.
func (s *Store) ListEntries(ctx context.Context, f EntryFilter) ([]Entry, int, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	if f.UserID <= 0 {
		return nil, 0, fmt.Errorf("user_id is required")
	}

	where := []string{"e.user_id = ?"}
	args := []any{f.UserID}

	switch f.Scope {
	case "all", "":
		// Exclude archived feeds and per-entry archived items from the main stream unless callers explicitly opt in.
		if !f.IncludeArchived {
			where = append(where, "(f.id IS NULL OR f.archived_at IS NULL) AND e.archived_at IS NULL")
		}
	case "today":
		where = append(where, "(f.id IS NULL OR f.archived_at IS NULL) AND e.archived_at IS NULL")
		cutoff := time.Now().UTC().Add(-24 * time.Hour)
		if f.Since != nil {
			cutoff = f.Since.UTC()
		}
		where = append(where, "replace(substr(e.published_at, 1, 19), 'T', ' ') >= ?")
		args = append(args, cutoff.Format("2006-01-02 15:04:05"))
	case "history":
		where = append(where, "COALESCE(e.last_opened_at, e.opened_at) IS NOT NULL")
	case "pinned":
		where = append(where, "f.is_pinned = 1 AND f.unsubscribed_at IS NULL AND f.archived_at IS NULL AND e.archived_at IS NULL")
	case "archived":
		where = append(where, "f.archived_at IS NOT NULL AND f.unsubscribed_at IS NULL")
		if !f.IncludeArchived {
			where = append(where, "e.archived_at IS NULL")
		}
	case "read_later":
		where = append(where, "e.is_read_later = 1")
	case "tag":
		where = append(where, "EXISTS (SELECT 1 FROM entry_tags et JOIN tags tg ON tg.id = et.tag_id WHERE et.entry_id = e.id AND et.tag_id = ? AND tg.user_id = e.user_id)")
		args = append(args, f.TargetID)
	case "folder":
		where = append(where, "f.folder_id = ? AND f.unsubscribed_at IS NULL AND f.archived_at IS NULL AND e.archived_at IS NULL")
		args = append(args, f.TargetID)
	case "feed":
		where = append(where, "e.feed_id = ?")
		args = append(args, f.TargetID)
		if f.ArchivedOnly {
			where = append(where, "e.archived_at IS NOT NULL")
		} else if !f.IncludeArchived {
			where = append(where, "e.archived_at IS NULL")
		}
	}

	if f.OnlyUnread {
		where = append(where, "e.is_read = 0")
	}

	q := strings.TrimSpace(f.Query)
	if q != "" {
		if searchClause, searchArgs := BuildEntrySearchWhereClause(q); searchClause != "" {
			where = append(where, searchClause)
			args = append(args, searchArgs...)
		}
	}

	whereClause := ""
	if len(where) > 0 {
		whereClause = "WHERE " + strings.Join(where, " AND ")
	}

	var total int
	countSQL := fmt.Sprintf(`SELECT COUNT(*) FROM entries e LEFT JOIN feeds f ON f.id = e.feed_id %s`, whereClause)
	if err := s.DB.QueryRowContext(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	orderDir := "DESC"
	if f.SortAsc {
		orderDir = "ASC"
	}
	cols := entrySelectColumns
	if f.OmitContent {
		cols = entrySelectColumnsNoContent
	}
	orderExpr := fmt.Sprintf("e.published_at %s, e.id %s", orderDir, orderDir)
	if f.Scope == "history" {
		orderExpr = fmt.Sprintf("COALESCE(e.last_opened_at, e.opened_at) %s, e.id %s", orderDir, orderDir)
	}
	listSQL := fmt.Sprintf(`
		SELECT %s
		FROM entries e
		LEFT JOIN feeds f ON f.id = e.feed_id
		%s
		ORDER BY %s
		LIMIT ? OFFSET ?
	`, cols, whereClause, orderExpr)

	listArgs := append(append([]any{}, args...), f.Limit, f.Offset)
	rows, err := s.DB.QueryContext(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var entries []Entry
	var entryIDs []int64
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, 0, err
		}
		entries = append(entries, e)
		entryIDs = append(entryIDs, e.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	for i := range entries {
		entries[i].PublicID = s.EncodeEntryPublicID(ctx, entries[i].UserID, entries[i].ID)
	}

	if len(entryIDs) > 0 {
		tagMap, err := s.loadTagsForEntries(ctx, entryIDs)
		if err != nil {
			return nil, 0, err
		}
		for i := range entries {
			if tags, ok := tagMap[entries[i].ID]; ok {
				entries[i].Tags = tags
			}
		}
		if q != "" {
			s.populateMatchSnippets(ctx, f.UserID, q, entries, f.OmitContent)
		}
	}
	return entries, total, nil
}

func (s *Store) populateMatchSnippets(ctx context.Context, userID int64, query string, entries []Entry, omitContent bool) {
	tokens := extractSearchQueryTokens(query)
	if len(tokens) == 0 || len(entries) == 0 {
		return
	}
	// Only inspect body HTML for entries whose summary does not already contain a matched token.
	needIDs := make([]int64, 0, len(entries))
	idxByID := make(map[int64]int, len(entries))
	for i := range entries {
		if containsAnyTokenFold(entries[i].Summary, tokens) {
			continue
		}
		if !omitContent {
			entries[i].MatchSnippet = buildBodyMatchSnippet(tokens, entries[i].FulltextHTML, entries[i].ContentHTML)
			continue
		}
		needIDs = append(needIDs, entries[i].ID)
		idxByID[entries[i].ID] = i
	}
	if len(needIDs) == 0 {
		return
	}
	placeholders := make([]string, len(needIDs))
	qArgs := make([]any, 0, len(needIDs)+1)
	qArgs = append(qArgs, userID)
	for i, id := range needIDs {
		placeholders[i] = "?"
		qArgs = append(qArgs, id)
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, content_html, fulltext_html
		FROM entries
		WHERE user_id = ? AND id IN (`+strings.Join(placeholders, ",")+`)
	`, qArgs...)
	if err != nil {
		applog.L("db").Warn("populate match snippets query failed", "user_id", userID, "error", applog.RedactError(err))
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var contentHTML, fulltextHTML string
		if scanErr := rows.Scan(&id, &contentHTML, &fulltextHTML); scanErr != nil {
			continue
		}
		if idx, ok := idxByID[id]; ok {
			entries[idx].MatchSnippet = buildBodyMatchSnippet(tokens, fulltextHTML, contentHTML)
		}
	}
}

func extractSearchQueryTokens(raw string) []string {
	return extractSearchQueryTokensLimit(raw, 5)
}

func extractSearchQueryTokensLimit(raw string, maxTokens int) []string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(fields))
	tokens := make([]string, 0, len(fields))
	for _, f := range fields {
		low := strings.ToLower(strings.Trim(f, `"`))
		if low == "" {
			continue
		}
		if _, dup := seen[low]; dup {
			continue
		}
		seen[low] = struct{}{}
		tokens = append(tokens, low)
		if maxTokens > 0 && len(tokens) >= maxTokens {
			break
		}
	}
	return tokens
}

func containsAnyTokenFold(text string, lowerTokens []string) bool {
	if text == "" || len(lowerTokens) == 0 {
		return false
	}
	low := strings.ToLower(text)
	for _, tok := range lowerTokens {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

func buildBodyMatchSnippet(lowerTokens []string, fulltextHTML, contentHTML string) string {
	for _, rawHTML := range []string{fulltextHTML, contentHTML} {
		if strings.TrimSpace(rawHTML) == "" {
			continue
		}
		plain := strings.Join(strings.Fields(readability.ExtractPlainText(rawHTML)), " ")
		if plain == "" {
			continue
		}
		if snip := sliceSnippetAroundMatch(plain, lowerTokens); snip != "" {
			return snip
		}
	}
	return ""
}

func sliceSnippetAroundMatch(plain string, lowerTokens []string) string {
	origRunes := []rune(plain)
	lowerRunes := []rune(strings.ToLower(plain))
	if len(origRunes) == 0 || len(origRunes) != len(lowerRunes) {
		// Fall back to byte-level match when Unicode case-folding changes rune count.
		lowPlain := strings.ToLower(plain)
		for _, tok := range lowerTokens {
			if idx := strings.Index(lowPlain, tok); idx >= 0 {
				prefixRunes := len([]rune(lowPlain[:idx]))
				tokRunes := len([]rune(tok))
				start := prefixRunes - 36
				if start < 0 {
					start = 0
				}
				end := prefixRunes + tokRunes + 84
				if end > len(origRunes) {
					end = len(origRunes)
				}
				if start >= end {
					return ""
				}
				out := string(origRunes[start:end])
				if start > 0 {
					out = "…" + out
				}
				if end < len(origRunes) {
					out += "…"
				}
				return out
			}
		}
		return ""
	}
	bestPos := -1
	bestLen := 0
	for _, tok := range lowerTokens {
		tokRunes := []rune(tok)
		if len(tokRunes) == 0 || len(tokRunes) > len(lowerRunes) {
			continue
		}
		for i := 0; i <= len(lowerRunes)-len(tokRunes); i++ {
			if bestPos >= 0 && i >= bestPos {
				break
			}
			matched := true
			for j := range tokRunes {
				if lowerRunes[i+j] != tokRunes[j] {
					matched = false
					break
				}
			}
			if matched {
				bestPos = i
				bestLen = len(tokRunes)
				break
			}
		}
	}
	if bestPos < 0 {
		return ""
	}
	start := bestPos - 36
	if start < 0 {
		start = 0
	}
	end := bestPos + bestLen + 84
	if end > len(origRunes) {
		end = len(origRunes)
	}
	out := string(origRunes[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(origRunes) {
		out += "…"
	}
	return out
}

// ListAllEntriesForUser returns all entries (with tags) belonging to userID, ordered newest first.
func (s *Store) ListAllEntriesForUser(ctx context.Context, userID int64) ([]Entry, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("user_id is required")
	}
	query := fmt.Sprintf(`
		SELECT %s
		FROM entries e
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE e.user_id = ?
		ORDER BY e.published_at DESC, e.id DESC
	`, entrySelectColumns)
	rows, err := s.DB.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []Entry
	var entryIDs []int64
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
		entryIDs = append(entryIDs, e.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range entries {
		entries[i].PublicID = s.EncodeEntryPublicID(ctx, entries[i].UserID, entries[i].ID)
	}
	if len(entryIDs) > 0 {
		tagMap, err := s.loadTagsForEntries(ctx, entryIDs)
		if err != nil {
			return nil, err
		}
		for i := range entries {
			if tags, ok := tagMap[entries[i].ID]; ok {
				entries[i].Tags = tags
			}
		}
	}
	if entries == nil {
		entries = []Entry{}
	}
	return entries, nil
}

// ListEntryIDsForUser returns entry IDs belonging to userID, ordered newest first.
func (s *Store) ListEntryIDsForUser(ctx context.Context, userID int64) ([]int64, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("user_id is required")
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id
		FROM entries
		WHERE user_id = ?
		ORDER BY published_at DESC, id DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// GetEntriesByIDsForUser loads full entry rows (with tags) for a bounded slice of entry IDs, preserving input order.
func (s *Store) GetEntriesByIDsForUser(ctx context.Context, userID int64, ids []int64) ([]Entry, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("user_id is required")
	}
	if len(ids) == 0 {
		return []Entry{}, nil
	}

	const chunkSize = 500
	byID := make(map[int64]Entry, len(ids))
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]

		placeholders := make([]string, 0, len(chunk))
		args := make([]any, 0, len(chunk)+1)
		args = append(args, userID)
		for _, id := range chunk {
			placeholders = append(placeholders, "?")
			args = append(args, id)
		}

		query := fmt.Sprintf(`
			SELECT %s
			FROM entries e
			LEFT JOIN feeds f ON f.id = e.feed_id
			WHERE e.user_id = ? AND e.id IN (%s)
		`, entrySelectColumns, strings.Join(placeholders, ","))
		rows, err := s.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}

		var foundIDs []int64
		for rows.Next() {
			e, err := scanEntry(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			byID[e.ID] = e
			foundIDs = append(foundIDs, e.ID)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		// Close rows before querying tags because modernc SQLite uses MaxOpenConns(1).
		_ = rows.Close()

		if len(foundIDs) > 0 {
			tagMap, err := s.loadTagsForEntries(ctx, foundIDs)
			if err != nil {
				return nil, err
			}
			for _, id := range foundIDs {
				e := byID[id]
				e.PublicID = s.EncodeEntryPublicID(ctx, e.UserID, e.ID)
				if tags, ok := tagMap[id]; ok {
					e.Tags = tags
				}
				byID[id] = e
			}
		}
	}

	out := make([]Entry, 0, len(byID))
	seen := make(map[int64]struct{}, len(byID))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		if e, ok := byID[id]; ok {
			seen[id] = struct{}{}
			out = append(out, e)
		}
	}
	return out, nil
}

// GetEntry returns a single entry by ID (for internal background workers).
func (s *Store) GetEntry(ctx context.Context, id int64) (*Entry, error) {
	return s.getEntry(ctx, 0, id)
}

// GetEntryForUser returns a single entry owned by userID.
func (s *Store) GetEntryForUser(ctx context.Context, userID, id int64) (*Entry, error) {
	return s.getEntry(ctx, userID, id)
}

const entrySelectColumns = `e.id, e.user_id, COALESCE(e.feed_id, 0),
       COALESCE(f.title, NULLIF(e.feed_title_snapshot, ''), '已归档订阅源'),
       COALESCE(f.icon_url, ''), COALESCE(f.site_url, ''),
       e.guid, e.title, e.url,
       e.author, e.summary, e.content_html, e.fulltext_html, e.has_fulltext,
       e.thumbnail_url, e.enclosure_url, e.enclosure_type, e.enclosure_length,
       e.published_at, e.is_read, e.is_read_later, e.is_media_archived, e.is_media_pinned, e.archived_at, e.sync_seq, e.updated_at, e.created_at`

const entrySelectColumnsNoContent = `e.id, e.user_id, COALESCE(e.feed_id, 0),
       COALESCE(f.title, NULLIF(e.feed_title_snapshot, ''), '已归档订阅源'),
       COALESCE(f.icon_url, ''), COALESCE(f.site_url, ''),
       e.guid, e.title, e.url,
       e.author, e.summary, '', '', e.has_fulltext,
       e.thumbnail_url, e.enclosure_url, e.enclosure_type, e.enclosure_length,
       e.published_at, e.is_read, e.is_read_later, e.is_media_archived, e.is_media_pinned, e.archived_at, e.sync_seq, e.updated_at, e.created_at`

func scanEntry(scanner interface{ Scan(dest ...any) error }) (Entry, error) {
	var e Entry
	var hasFT, isRead, isRL, isArch, isPinned int
	var archivedAt, updatedAt sql.NullTime
	if err := scanner.Scan(
		&e.ID, &e.UserID, &e.FeedID, &e.FeedTitle, &e.FeedIconURL, &e.FeedSiteURL,
		&e.GUID, &e.Title, &e.URL, &e.Author, &e.Summary,
		&e.ContentHTML, &e.FulltextHTML, &hasFT,
		&e.ThumbnailURL, &e.EnclosureURL, &e.EnclosureType, &e.EnclosureLength,
		&e.PublishedAt, &isRead, &isRL, &isArch, &isPinned, &archivedAt, &e.SyncSeq, &updatedAt, &e.CreatedAt,
	); err != nil {
		return Entry{}, err
	}
	e.HasFulltext = hasFT != 0
	e.IsRead = isRead != 0
	e.IsReadLater = isRL != 0
	e.IsMediaArchived = isArch != 0
	e.IsMediaPinned = isPinned != 0
	if archivedAt.Valid {
		t := archivedAt.Time
		e.ArchivedAt = &t
		e.IsArchived = true
	}
	if updatedAt.Valid {
		e.UpdatedAt = updatedAt.Time
	} else {
		e.UpdatedAt = e.CreatedAt
	}
	e.Tags = []Tag{}
	return e, nil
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

	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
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

func (s *Store) getEntry(ctx context.Context, userID, id int64) (*Entry, error) {
	query := fmt.Sprintf(`
		SELECT %s
		FROM entries e
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE e.id = ?`, entrySelectColumns)
	args := []any{id}
	if userID > 0 {
		query += ` AND e.user_id = ?`
		args = append(args, userID)
	}
	e, err := scanEntry(s.DB.QueryRowContext(ctx, query, args...))
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	e.PublicID = s.EncodeEntryPublicID(ctx, e.UserID, e.ID)
	tagMap, err := s.loadTagsForEntries(ctx, []int64{e.ID})
	if err != nil {
		return nil, err
	}
	if tags, ok := tagMap[e.ID]; ok {
		e.Tags = tags
	}
	return &e, nil
}

type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) loadTagsForEntries(ctx context.Context, entryIDs []int64) (map[int64][]Tag, error) {
	return loadTagsForEntriesQuery(ctx, s.DB, entryIDs)
}

func loadTagsForEntriesQuery(ctx context.Context, q rowQuerier, entryIDs []int64) (map[int64][]Tag, error) {
	placeholders := make([]string, len(entryIDs))
	args := make([]any, len(entryIDs))
	for i, id := range entryIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(`
		SELECT et.entry_id, t.id, t.user_id, t.name, t.color, t.created_at
		FROM entry_tags et
		JOIN tags t ON t.id = et.tag_id
		WHERE et.entry_id IN (%s)
		ORDER BY t.name ASC
	`, strings.Join(placeholders, ","))
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[int64][]Tag)
	for rows.Next() {
		var entryID int64
		var t Tag
		if err := rows.Scan(&entryID, &t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
			return nil, err
		}
		result[entryID] = append(result[entryID], t)
	}
	return result, rows.Err()
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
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

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			return true
		}
	}
	return false
}

// BuildEntrySearchWhereClause builds an AND-combined SQL WHERE predicate (aliasing entries as e)
// that supports multi-keyword CJK substring matching while using FTS5 for non-CJK tokens to avoid
// matching raw HTML tags/attributes in content_html and fulltext_html.
func BuildEntrySearchWhereClause(rawQuery string) (string, []any) {
	// Allow up to 16 tokens in SQL filtering while snippet highlighting keeps its 5-token cap.
	tokens := extractSearchQueryTokensLimit(rawQuery, 16)
	if len(tokens) == 0 {
		return "", nil
	}
	clauses := make([]string, 0, len(tokens))
	args := make([]any, 0, len(tokens)*4)
	for _, tok := range tokens {
		like := "%" + escapeLike(tok) + "%"
		if containsCJK(tok) {
			clauses = append(clauses, `(e.title LIKE ? ESCAPE '\' OR e.summary LIKE ? ESCAPE '\' OR e.content_html LIKE ? ESCAPE '\' OR e.fulltext_html LIKE ? ESCAPE '\')`)
			args = append(args, like, like, like, like)
			continue
		}
		if ftsExpr := buildFTSQuery(tok); ftsExpr != "" {
			clauses = append(clauses, `(e.id IN (SELECT rowid FROM entries_fts WHERE entries_fts MATCH ?) OR e.title LIKE ? ESCAPE '\' OR e.summary LIKE ? ESCAPE '\')`)
			args = append(args, ftsExpr, like, like)
		} else {
			clauses = append(clauses, `(e.title LIKE ? ESCAPE '\' OR e.summary LIKE ? ESCAPE '\')`)
			args = append(args, like, like)
		}
	}
	return "(" + strings.Join(clauses, " AND ") + ")", args
}

func buildFTSQuery(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	var quoted []string
	for _, f := range fields {
		clean := strings.ReplaceAll(f, `"`, "")
		if clean != "" {
			quoted = append(quoted, `"`+clean+`"`)
		}
	}
	return strings.Join(quoted, " ")
}
