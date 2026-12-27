package db

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openRawSQLiteForMigrationTest(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(dbPath),
		RawQuery: "_pragma=busy_timeout(5000)",
	}
	raw, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	return raw
}

func TestVersionedMigrationMatrix(t *testing.T) {
	ctx := context.Background()

	t.Run("fresh database records v0001_baseline and idempotent reopen", func(t *testing.T) {
		dir := t.TempDir()
		store, err := Open(dir)
		if err != nil {
			t.Fatalf("first Open failed: %v", err)
		}
		migs, err := store.AppliedMigrations(ctx)
		if err != nil {
			_ = store.Close()
			t.Fatalf("AppliedMigrations failed: %v", err)
		}
		if len(migs) != 1 || migs[0].Version != 1 || migs[0].Name != "v0001_baseline" {
			_ = store.Close()
			t.Fatalf("unexpected migrations: %+v", migs)
		}
		firstApplied := migs[0].AppliedAt
		var userVer int
		if err := store.DB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&userVer); err != nil {
			_ = store.Close()
			t.Fatalf("read user_version: %v", err)
		}
		if userVer != 2 {
			_ = store.Close()
			t.Fatalf("user_version = %d, want 2", userVer)
		}
		if err := store.Close(); err != nil {
			t.Fatalf("close failed: %v", err)
		}

		// Reopen must be idempotent and keep the original applied_at row.
		store2, err := Open(dir)
		if err != nil {
			t.Fatalf("second Open failed: %v", err)
		}
		defer store2.Close()
		migs2, err := store2.AppliedMigrations(ctx)
		if err != nil {
			t.Fatalf("second AppliedMigrations failed: %v", err)
		}
		if len(migs2) != 1 || !migs2[0].AppliedAt.Equal(firstApplied) {
			t.Fatalf("expected single unchanged migration row, got %+v (first=%v)", migs2, firstApplied)
		}
	})

	t.Run("legacy v1 database upgrades with all current tables", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, "feedweir.db")
		raw := openRawSQLiteForMigrationTest(t, dbPath)
		stmts := []string{
			`CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`,
			`CREATE TABLE sessions (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, token_hash TEXT NOT NULL UNIQUE, expires_at DATETIME NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`,
			`CREATE TABLE folders (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, sort_order INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`,
			`CREATE TABLE feeds (id INTEGER PRIMARY KEY AUTOINCREMENT, folder_id INTEGER, title TEXT NOT NULL, feed_url TEXT NOT NULL UNIQUE, site_url TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', icon_url TEXT NOT NULL DEFAULT '', etag TEXT NOT NULL DEFAULT '', last_modified TEXT NOT NULL DEFAULT '', auto_fulltext INTEGER NOT NULL DEFAULT 0, use_proxy INTEGER NOT NULL DEFAULT 0, refresh_interval_min INTEGER NOT NULL DEFAULT 30, last_fetched_at DATETIME, last_error TEXT NOT NULL DEFAULT '', error_count INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`,
			`CREATE TABLE entries (id INTEGER PRIMARY KEY AUTOINCREMENT, feed_id INTEGER, guid TEXT NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '', summary TEXT NOT NULL DEFAULT '', content_html TEXT NOT NULL DEFAULT '', fulltext_html TEXT NOT NULL DEFAULT '', has_fulltext INTEGER NOT NULL DEFAULT 0, thumbnail_url TEXT NOT NULL DEFAULT '', enclosure_url TEXT NOT NULL DEFAULT '', enclosure_type TEXT NOT NULL DEFAULT '', enclosure_length INTEGER NOT NULL DEFAULT 0, published_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, is_read INTEGER NOT NULL DEFAULT 0, is_read_later INTEGER NOT NULL DEFAULT 0, is_media_archived INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(feed_id, guid));`,
			`CREATE TABLE tags (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, color TEXT NOT NULL DEFAULT '#3b82f6', created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`,
			`CREATE TABLE entry_tags (entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE, tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (entry_id, tag_id));`,
			`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`,
			`INSERT INTO users(id, username, password_hash) VALUES (1, 'legacy_admin', 'hash');`,
			`INSERT INTO folders(id, name) VALUES (1, 'Tech');`,
			`INSERT INTO feeds(id, folder_id, title, feed_url) VALUES (1, 1, 'Blog', 'https://legacy.example/rss.xml');`,
			`INSERT INTO entries(id, feed_id, guid, title, is_read_later) VALUES (1, 1, 'g1', 'Saved Post', 1);`,
			`INSERT INTO tags(id, name) VALUES (1, 'Go');`,
			`PRAGMA user_version = 1;`,
		}
		for _, stmt := range stmts {
			if _, err := raw.ExecContext(ctx, stmt); err != nil {
				t.Fatalf("seed v1 stmt failed: %v", err)
			}
		}
		_ = raw.Close()

		store, err := Open(dir)
		if err != nil {
			t.Fatalf("Open v1 db failed: %v", err)
		}
		defer store.Close()

		migs, err := store.AppliedMigrations(ctx)
		if err != nil || len(migs) != 1 || migs[0].Version != 1 {
			t.Fatalf("expected v0001_baseline recorded, got %+v err=%v", migs, err)
		}
		entry, err := store.GetEntryForUser(ctx, 1, 1)
		if err != nil || entry == nil || entry.Title != "Saved Post" || !entry.IsReadLater {
			t.Fatalf("legacy entry lost after upgrade: entry=%+v err=%v", entry, err)
		}
		for _, tbl := range []string{"ingest_rules", "siyuan_sync_entries", "pruned_entry_guids", "entry_annotations", "entry_links"} {
			var cnt int
			if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, tbl).Scan(&cnt); err != nil || cnt != 1 {
				t.Fatalf("expected table %s after v1 upgrade, cnt=%d err=%v", tbl, cnt, err)
			}
		}
	})

	t.Run("incremental v0002 backup and failure rollback", func(t *testing.T) {
		dir := t.TempDir()
		store, err := Open(dir)
		if err != nil {
			t.Fatalf("Open failed: %v", err)
		}
		defer store.Close()

		failing := []schemaMigration{
			registeredMigrations[0],
			{
				Version: 2,
				Name:    "v0002_fail",
				Up: func(_ context.Context, _ *Store) error {
					return errors.New("boom")
				},
			},
		}
		if err := store.runMigrations(ctx, failing); err == nil {
			t.Fatalf("expected failing migration to return error")
		}
		migs, err := store.AppliedMigrations(ctx)
		if err != nil || len(migs) != 1 || migs[0].Version != 1 {
			t.Fatalf("failing v0002 must not be recorded in schema_migrations, got %+v err=%v", migs, err)
		}

		// Verify a pre-migration snapshot was written in BackupsDir.
		entries, err := os.ReadDir(store.BackupsDir)
		if err != nil {
			t.Fatalf("read backups dir: %v", err)
		}
		foundBackup := false
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), "pre-migrate-v0002-") && strings.HasSuffix(ent.Name(), ".db") {
				foundBackup = true
				break
			}
		}
		if !foundBackup {
			t.Fatalf("expected pre-migrate-v0002-*.db snapshot in %s, got %+v", store.BackupsDir, entries)
		}

		runs := 0
		succeeding := []schemaMigration{
			registeredMigrations[0],
			{
				Version: 2,
				Name:    "v0002_add_marker",
				Up: func(ctx context.Context, s *Store) error {
					runs++
					_, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS mig_v2_marker (id INTEGER PRIMARY KEY)`)
					return err
				},
			},
		}
		if err := store.runMigrations(ctx, succeeding); err != nil {
			t.Fatalf("succeeding v0002 failed: %v", err)
		}
		if err := store.runMigrations(ctx, succeeding); err != nil {
			t.Fatalf("idempotent re-run of v0002 failed: %v", err)
		}
		if runs != 1 {
			t.Fatalf("expected v0002 to run exactly once, ran %d times", runs)
		}
		migs, err = store.AppliedMigrations(ctx)
		if err != nil || len(migs) != 2 || migs[1].Version != 2 || migs[1].Name != "v0002_add_marker" {
			t.Fatalf("expected versions [1, 2], got %+v err=%v", migs, err)
		}
	})

	t.Run("early v2 database without newer columns upgrades cleanly", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, "feedweir.db")
		raw := openRawSQLiteForMigrationTest(t, dbPath)
		stmts := []string{
			`CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, role TEXT NOT NULL DEFAULT 'user', disabled INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`,
			`CREATE TABLE sessions (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, token_hash TEXT NOT NULL UNIQUE, expires_at DATETIME NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`,
			`CREATE TABLE folders (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL DEFAULT 1, name TEXT NOT NULL, sort_order INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(user_id, name));`,
			`CREATE TABLE feeds (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL DEFAULT 1, folder_id INTEGER, title TEXT NOT NULL, feed_url TEXT NOT NULL, site_url TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', icon_url TEXT NOT NULL DEFAULT '', etag TEXT NOT NULL DEFAULT '', last_modified TEXT NOT NULL DEFAULT '', auto_fulltext INTEGER NOT NULL DEFAULT 0, use_proxy INTEGER NOT NULL DEFAULT 0, refresh_interval_min INTEGER NOT NULL DEFAULT 30, last_fetched_at DATETIME, last_error TEXT NOT NULL DEFAULT '', error_count INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(user_id, feed_url));`,
			`CREATE TABLE entries (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL DEFAULT 1, feed_id INTEGER, guid TEXT NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '', summary TEXT NOT NULL DEFAULT '', content_html TEXT NOT NULL DEFAULT '', fulltext_html TEXT NOT NULL DEFAULT '', has_fulltext INTEGER NOT NULL DEFAULT 0, thumbnail_url TEXT NOT NULL DEFAULT '', enclosure_url TEXT NOT NULL DEFAULT '', enclosure_type TEXT NOT NULL DEFAULT '', enclosure_length INTEGER NOT NULL DEFAULT 0, published_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, is_read INTEGER NOT NULL DEFAULT 0, is_read_later INTEGER NOT NULL DEFAULT 0, is_media_archived INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(feed_id, guid));`,
			`CREATE TABLE entry_annotations (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, entry_id INTEGER NOT NULL, view_mode TEXT NOT NULL DEFAULT 'feed', quote_text TEXT NOT NULL, prefix_context TEXT NOT NULL DEFAULT '', suffix_context TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT 'yellow', note TEXT NOT NULL DEFAULT '', created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`,
			`INSERT INTO users(id, username, password_hash, role) VALUES (1, 'early_v2', 'hash', 'admin');`,
			`INSERT INTO feeds(id, user_id, title, feed_url) VALUES (1, 1, 'Feed', 'https://earlyv2.example/rss');`,
			`INSERT INTO entries(id, user_id, feed_id, guid, title) VALUES (1, 1, 1, 'e1', 'Early V2 Post');`,
			`PRAGMA user_version = 2;`,
		}
		for _, stmt := range stmts {
			if _, err := raw.ExecContext(ctx, stmt); err != nil {
				t.Fatalf("seed early v2 stmt failed: %v", err)
			}
		}
		_ = raw.Close()

		store, err := Open(dir)
		if err != nil {
			t.Fatalf("Open early v2 db failed: %v", err)
		}
		defer store.Close()

		migs, err := store.AppliedMigrations(ctx)
		if err != nil || len(migs) != 1 || migs[0].Version != 1 {
			t.Fatalf("expected v0001_baseline recorded, got %+v err=%v", migs, err)
		}
		entries, total, err := store.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all", Limit: 10})
		if err != nil || total != 1 || len(entries) != 1 || entries[0].Title != "Early V2 Post" {
			t.Fatalf("expected upgraded entry readable via ReadDB, total=%d len=%d err=%v", total, len(entries), err)
		}
	})
}
