package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func seedTestUser(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.DB.Exec(`INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'hash', 'admin')`); err != nil {
		t.Fatalf("seed user: %v", err)
	}
}

func TestSearchEntriesBilingual(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)

	res, err := s.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url) VALUES ('TestFeed', 'https://example.com/rss')`)
	if err != nil {
		t.Fatalf("insert feed: %v", err)
	}
	feedID, _ := res.LastInsertId()

	res1, err := s.DB.ExecContext(ctx, `
		INSERT INTO entries(feed_id, guid, title, summary, content_html, published_at)
		VALUES (?, 'g1', '家用NAS自托管指南', '使用讯堰保存RSS文章', '<p>信息流本地存储方案</p>', ?)
	`, feedID, time.Now().UTC())
	if err != nil {
		t.Fatalf("insert entry 1: %v", err)
	}
	id1, _ := res1.LastInsertId()
	if err := s.SyncEntryFTS(ctx, id1, "家用NAS自托管指南", "使用讯堰保存RSS文章", "信息流本地存储方案", ""); err != nil {
		t.Fatalf("sync fts 1: %v", err)
	}

	res2, err := s.DB.ExecContext(ctx, `
		INSERT INTO entries(feed_id, guid, title, summary, content_html, published_at)
		VALUES (?, 'g2', 'Building Resilient FeedWeir Engine', 'SQLite WAL backup guide', '<p>Go backend architecture</p>', ?)
	`, feedID, time.Now().UTC())
	if err != nil {
		t.Fatalf("insert entry 2: %v", err)
	}
	id2, _ := res2.LastInsertId()
	if err := s.SyncEntryFTS(ctx, id2, "Building Resilient FeedWeir Engine", "SQLite WAL backup guide", "Go backend architecture", ""); err != nil {
		t.Fatalf("sync fts 2: %v", err)
	}

	// Chinese substring search must match
	zhEntries, zhTotal, err := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all", Query: "讯堰"})
	if err != nil || zhTotal != 1 || len(zhEntries) != 1 || zhEntries[0].ID != id1 {
		t.Fatalf("expected Chinese query '讯堰' to match id=%d, got total=%d len=%d err=%v", id1, zhTotal, len(zhEntries), err)
	}

	// English FTS search must match
	enEntries, enTotal, err := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all", Query: "Resilient"})
	if err != nil || enTotal != 1 || len(enEntries) != 1 || enEntries[0].ID != id2 {
		t.Fatalf("expected English query 'Resilient' to match id=%d, got total=%d len=%d err=%v", id2, enTotal, len(enEntries), err)
	}
}

func TestPruneOldEntriesPreservesProtected(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)

	res, err := s.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url) VALUES ('F', 'https://example.com/feed.xml')`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := res.LastInsertId()
	oldTime := time.Now().UTC().AddDate(0, 0, -60)

	// 1. Old normal read -> should be pruned
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(feed_id, guid, title, published_at, is_read) VALUES (?, 'old-normal', 'Old Normal', ?, 1)`, feedID, oldTime)
	// 2. Old read_later -> MUST stay
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(feed_id, guid, title, published_at, is_read, is_read_later) VALUES (?, 'old-rl', 'Old RL', ?, 1, 1)`, feedID, oldTime)
	// 3. Old has_fulltext & auto-localized media (not pinned) -> MUST be pruned under explicit-only protection!
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(feed_id, guid, title, published_at, is_read, has_fulltext, is_media_archived, is_media_pinned) VALUES (?, 'old-ft', 'Old FT', ?, 1, 1, 1, 0)`, feedID, oldTime)
	// 4. Old is_media_pinned=1 -> MUST stay
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(feed_id, guid, title, published_at, is_read, is_media_archived, is_media_pinned) VALUES (?, 'old-pinned', 'Old Pinned', ?, 1, 1, 1)`, feedID, oldTime)
	// 5. Old unread -> pruned when unreadRetentionDays > 0
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(feed_id, guid, title, published_at, is_read) VALUES (?, 'old-unread', 'Old Unread', ?, 0)`, feedID, oldTime)
	// 6. Old tagged -> MUST stay
	resTagged, _ := s.DB.ExecContext(ctx, `INSERT INTO entries(feed_id, guid, title, published_at, is_read) VALUES (?, 'old-tagged', 'Old Tagged', ?, 1)`, feedID, oldTime)
	taggedID, _ := resTagged.LastInsertId()
	resTag, _ := s.DB.ExecContext(ctx, `INSERT INTO tags(name) VALUES ('keep')`)
	tagID, _ := resTag.LastInsertId()
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, taggedID, tagID)

	// retention_days=0 must delete nothing
	n0, _, err := s.PruneOldEntries(ctx, 0, 0)
	if err != nil || n0 != 0 {
		t.Fatalf("expected 0 pruned when retention=0, got %d err=%v", n0, err)
	}

	// read=30, unread=30 must delete old-normal, old-ft, and old-unread (3 entries), keeping old-rl, old-pinned, old-tagged (3 entries)
	n30, _, err := s.PruneOldEntries(ctx, 30, 30)
	if err != nil || n30 != 3 {
		t.Fatalf("expected 3 pruned (normal read, unpinned fulltext, old unread), got %d err=%v", n30, err)
	}

	var remaining int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries`).Scan(&remaining)
	if remaining != 3 {
		t.Fatalf("expected 3 explicitly protected entries remaining, got %d", remaining)
	}
}

func TestHotBackupAndRotationAndPathGuard(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)

	_, _ = s.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url) VALUES ('BackupFeed', 'https://example.com/b.xml')`)

	var lastRec *BackupRecord
	for i := 0; i < 4; i++ {
		rec, err := s.CreateBackup(ctx, "manual", 2)
		if err != nil {
			t.Fatalf("create backup %d: %v", i, err)
		}
		lastRec = rec
	}

	list, err := s.ListBackups(ctx)
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 backups after rotation, got %d", len(list))
	}

	// Verify backup file can be opened independently as valid SQLite DB with intact data
	backupPath, err := s.GetBackupPath(lastRec.Filename)
	if err != nil {
		t.Fatalf("get backup path: %v", err)
	}
	bakDB, err := sql.Open("sqlite", backupPath)
	if err != nil {
		t.Fatalf("open backup sqlite: %v", err)
	}
	defer bakDB.Close()
	var feedTitle string
	if err := bakDB.QueryRowContext(ctx, `SELECT title FROM feeds LIMIT 1`).Scan(&feedTitle); err != nil || feedTitle != "BackupFeed" {
		t.Fatalf("expected BackupFeed in backup db, got %q err=%v", feedTitle, err)
	}

	// Path traversal must fail
	for _, bad := range []string{"../feedweir.db", "../../etc/passwd", "feedweir-1.db/../../x", "bad.txt"} {
		if _, err := s.GetBackupPath(bad); err == nil || !strings.Contains(err.Error(), "invalid") {
			t.Fatalf("expected traversal rejection for %q, got err=%v", bad, err)
		}
	}
}

func TestFTSUpdateAndDeleteFeedPreservesProtected(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)

	res, err := s.DB.ExecContext(ctx, `INSERT INTO feeds(title, feed_url) VALUES ('TechBlog', 'https://example.com/tb.xml')`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := res.LastInsertId()

	// Entry 1: protected by read_later
	r1, _ := s.DB.ExecContext(ctx, `INSERT INTO entries(feed_id, guid, title, is_read_later, published_at) VALUES (?, 'g1', '旧标题关键词', 1, ?)`, feedID, time.Now().UTC())
	id1, _ := r1.LastInsertId()
	if err := s.SyncEntryFTS(ctx, id1, "OldUniqueToken", "", "", ""); err != nil {
		t.Fatalf("sync fts initial: %v", err)
	}
	// Update FTS index -> old token must no longer match
	if err := s.SyncEntryFTS(ctx, id1, "NewUniqueToken", "", "", "FulltextBodyWord"); err != nil {
		t.Fatalf("sync fts update: %v", err)
	}

	_, oldTotal, _ := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all", Query: "OldUniqueToken"})
	if oldTotal != 0 {
		t.Fatalf("expected OldUniqueToken purged from FTS5, got total=%d", oldTotal)
	}
	_, newTotal, _ := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all", Query: "FulltextBodyWord"})
	if newTotal != 1 {
		t.Fatalf("expected FulltextBodyWord matched in FTS5, got total=%d", newTotal)
	}

	// Entry 2: unprotected normal entry
	r2, _ := s.DB.ExecContext(ctx, `INSERT INTO entries(feed_id, guid, title, published_at) VALUES (?, 'g2', 'EphemeralPost', ?)`, feedID, time.Now().UTC())
	id2, _ := r2.LastInsertId()
	_ = s.SyncEntryFTS(ctx, id2, "EphemeralPost", "", "", "")

	// Delete feed -> entry 1 preserved with feed_title_snapshot, entry 2 & its FTS row deleted
	if err := s.DeleteFeedPreservingProtected(ctx, 1, feedID); err != nil {
		t.Fatalf("delete feed preserving protected: %v", err)
	}

	saved, err := s.GetEntryForUser(ctx, 1, id1)
	if err != nil || saved == nil || saved.FeedTitle != "TechBlog" || !saved.IsReadLater {
		t.Fatalf("expected protected entry preserved with snapshot title TechBlog, got %+v err=%v", saved, err)
	}
	_, ephTotal, _ := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all", Query: "EphemeralPost"})
	if ephTotal != 0 {
		t.Fatalf("expected unprotected entry & FTS cleaned up, got total=%d", ephTotal)
	}
}

func TestMigrateV1ToV2PreservesData(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	dbPath := filepath.Join(dir, "feedweir.db")

	// Build an authentic v1 single-user database before multi-user migration
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	v1Schema := `
		PRAGMA foreign_keys = ON;
		CREATE TABLE users (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE sessions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE,
			expires_at DATETIME NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE folders (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE,
			sort_order INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE feeds (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			folder_id INTEGER REFERENCES folders(id) ON DELETE SET NULL,
			title TEXT NOT NULL,
			feed_url TEXT NOT NULL UNIQUE,
			site_url TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			icon_url TEXT NOT NULL DEFAULT '',
			etag TEXT NOT NULL DEFAULT '',
			last_modified TEXT NOT NULL DEFAULT '',
			auto_fulltext INTEGER NOT NULL DEFAULT 0,
			use_proxy INTEGER NOT NULL DEFAULT 0,
			refresh_interval_min INTEGER NOT NULL DEFAULT 30,
			last_fetched_at DATETIME,
			last_error TEXT NOT NULL DEFAULT '',
			error_count INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE entries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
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
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(feed_id, guid)
		);
		CREATE TABLE tags (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE,
			color TEXT NOT NULL DEFAULT '#3b82f6',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE entry_tags (
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (entry_id, tag_id)
		);
		CREATE TABLE settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE backups (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			filename TEXT NOT NULL UNIQUE,
			size_bytes INTEGER NOT NULL,
			trigger_type TEXT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE VIRTUAL TABLE entries_fts USING fts5(title, summary, content_text, fulltext_text);
	`
	if _, err := rawDB.Exec(v1Schema); err != nil {
		t.Fatalf("create v1 schema: %v", err)
	}
	_, _ = rawDB.Exec(`INSERT INTO users(id, username, password_hash) VALUES (1, 'admin', '$2a$10$hash')`)
	_, _ = rawDB.Exec(`INSERT INTO folders(id, name) VALUES (1, '技术')`)
	_, _ = rawDB.Exec(`INSERT INTO feeds(id, folder_id, title, feed_url) VALUES (1, 1, 'Blog', 'https://example.com/rss')`)
	_, _ = rawDB.Exec(`INSERT INTO entries(id, feed_id, guid, title, is_read_later) VALUES (1, 1, 'g1', 'V1 Saved Article', 1)`)
	_, _ = rawDB.Exec(`INSERT INTO tags(id, name) VALUES (1, '收藏')`)
	_, _ = rawDB.Exec(`INSERT INTO entry_tags(entry_id, tag_id) VALUES (1, 1)`)
	_, _ = rawDB.Exec(`INSERT INTO settings(key, value) VALUES ('theme', 'dark')`)
	_ = rawDB.Close()

	// Re-open with v2 Store -> triggers migrateV1ToV2 automatically
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("open v1 db with v2 store: %v", err)
	}
	defer store.Close()

	var ver int
	_ = store.DB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&ver)
	if ver != 2 {
		t.Fatalf("expected user_version=2 after migration, got %d", ver)
	}

	var role string
	if err := store.DB.QueryRowContext(ctx, `SELECT role FROM users WHERE id = 1`).Scan(&role); err != nil || role != "admin" {
		t.Fatalf("expected user 1 migrated as admin, got role=%q err=%v", role, err)
	}

	userSettings, err := store.GetUserSettings(ctx, 1)
	if err != nil || userSettings["theme"] != "dark" {
		t.Fatalf("expected theme=dark migrated to user_settings, got %+v err=%v", userSettings, err)
	}

	entries, total, err := store.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all"})
	if err != nil || total != 1 || entries[0].Title != "V1 Saved Article" || len(entries[0].Tags) != 1 {
		t.Fatalf("expected v1 entry and tag preserved for user 1, got total=%d entries=%+v err=%v", total, entries, err)
	}

	// Verify user 2 can be created and subscribe to the SAME feed_url & folder name
	resU2, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'hash2', 'user')`)
	if err != nil {
		t.Fatalf("insert user 2 failed: %v", err)
	}
	u2ID, _ := resU2.LastInsertId()
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO folders(user_id, name) VALUES (?, '技术')`, u2ID); err != nil {
		t.Fatalf("user 2 same folder name failed: %v", err)
	}
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'Blog', 'https://example.com/rss')`, u2ID); err != nil {
		t.Fatalf("user 2 same feed_url failed: %v", err)
	}
	// Verify migrated v1 feeds table immediately has unsubscribed_at column & Phase D tables/columns exist
	if stats, err := store.GetUserStorageStats(ctx, 1); err != nil || stats.FeedCount != 1 {
		t.Fatalf("expected unsubscribed_at available immediately after v1->v2 upgrade, stats=%+v err=%v", stats, err)
	}
	if _, err := store.CreateEntryAnnotation(ctx, 1, 1, EntryAnnotation{ViewMode: "feed", QuoteText: "V1 quote"}); err != nil {
		t.Fatalf("expected entry_annotations available after v1->v2 upgrade: %v", err)
	}
	if err := store.SetUserSecret(ctx, 1, SecretWebDAVPassword, "v1-pass"); err != nil {
		t.Fatalf("expected user_secrets available after v1->v2 upgrade: %v", err)
	}
	if _, err := store.CleanupOldProcessedMutations(ctx, 24*time.Hour); err != nil {
		t.Fatalf("expected processed_mutations available after v1->v2 upgrade: %v", err)
	}
	if _, err := store.DB.ExecContext(ctx, `UPDATE entries SET read_updated_at = CURRENT_TIMESTAMP, read_later_updated_at = CURRENT_TIMESTAMP WHERE id = 1`); err != nil {
		t.Fatalf("expected read_updated_at & read_later_updated_at columns available after v1->v2 upgrade: %v", err)
	}
}

func TestPruneOldEntriesKeepsFTSWhenProtectedAndDeleteBackup(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)
	fRes, _ := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'Blog', 'https://example.com/rss')`)
	feedID, _ := fRes.LastInsertId()

	oldTime := time.Now().UTC().AddDate(0, 0, -60)
	r1, _ := s.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, is_read, is_read_later, published_at)
		VALUES (1, ?, 'g-prot', 'ProtectedFTSArticle', 1, 1, ?)
	`, feedID, oldTime)
	id1, _ := r1.LastInsertId()
	if err := s.SyncEntryFTS(ctx, id1, "ProtectedFTSArticle", "KeepToken", "", ""); err != nil {
		t.Fatalf("sync fts: %v", err)
	}

	deleted, _, err := s.PruneOldEntries(ctx, 30, 30)
	if err != nil {
		t.Fatalf("prune error: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("expected 0 deleted, got %d", deleted)
	}
	_, total, err := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all", Query: "KeepToken"})
	if err != nil || total != 1 {
		t.Fatalf("expected protected FTS row retained, got total=%d err=%v", total, err)
	}

	// Backup delete: missing returns ErrNoRows; existing removes both file and row
	if err := s.DeleteBackup(ctx, "feedweir-20260101-000000.db"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for missing backup, got %v", err)
	}
	rec, err := s.CreateBackup(ctx, "manual", 5)
	if err != nil {
		t.Fatalf("create backup failed: %v", err)
	}
	if err := s.DeleteBackup(ctx, rec.Filename); err != nil {
		t.Fatalf("delete backup failed: %v", err)
	}
	if list, err := s.ListBackups(ctx); err != nil || len(list) != 0 {
		t.Fatalf("expected 0 backups after delete, got %d err=%v", len(list), err)
	}
}

func TestMigrateV1ToV2EdgeCases(t *testing.T) {
	ctx := context.Background()

	// Case A: early v1 DB without feed_title_snapshot column & zero users
	dirA := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dirA, sub), 0o755)
	}
	rawA, err := sql.Open("sqlite", filepath.Join(dirA, "feedweir.db"))
	if err != nil {
		t.Fatal(err)
	}
	earlyV1 := `
		CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE sessions (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, token_hash TEXT NOT NULL UNIQUE, expires_at DATETIME NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE folders (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, sort_order INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE feeds (id INTEGER PRIMARY KEY AUTOINCREMENT, folder_id INTEGER REFERENCES folders(id) ON DELETE SET NULL, title TEXT NOT NULL, feed_url TEXT NOT NULL UNIQUE, site_url TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', icon_url TEXT NOT NULL DEFAULT '', etag TEXT NOT NULL DEFAULT '', last_modified TEXT NOT NULL DEFAULT '', auto_fulltext INTEGER NOT NULL DEFAULT 0, use_proxy INTEGER NOT NULL DEFAULT 0, refresh_interval_min INTEGER NOT NULL DEFAULT 30, last_fetched_at DATETIME, last_error TEXT NOT NULL DEFAULT '', error_count INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE entries (id INTEGER PRIMARY KEY AUTOINCREMENT, feed_id INTEGER REFERENCES feeds(id) ON DELETE CASCADE, guid TEXT NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '', summary TEXT NOT NULL DEFAULT '', content_html TEXT NOT NULL DEFAULT '', fulltext_html TEXT NOT NULL DEFAULT '', has_fulltext INTEGER NOT NULL DEFAULT 0, thumbnail_url TEXT NOT NULL DEFAULT '', enclosure_url TEXT NOT NULL DEFAULT '', enclosure_type TEXT NOT NULL DEFAULT '', enclosure_length INTEGER NOT NULL DEFAULT 0, published_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, is_read INTEGER NOT NULL DEFAULT 0, is_read_later INTEGER NOT NULL DEFAULT 0, is_media_archived INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(feed_id, guid));
		CREATE TABLE tags (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, color TEXT NOT NULL DEFAULT '#3b82f6', created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE entry_tags (entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE, tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (entry_id, tag_id));
		CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE backups (id INTEGER PRIMARY KEY AUTOINCREMENT, filename TEXT NOT NULL UNIQUE, size_bytes INTEGER NOT NULL, trigger_type TEXT NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE VIRTUAL TABLE entries_fts USING fts5(title, summary, content_text, fulltext_text);
	`
	if _, err := rawA.Exec(earlyV1); err != nil {
		t.Fatalf("create early v1: %v", err)
	}
	_ = rawA.Close()

	sA, err := Open(dirA)
	if err != nil {
		t.Fatalf("open early zero-user v1 db: %v", err)
	}
	var ver int
	_ = sA.DB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&ver)
	if ver != 2 {
		t.Fatalf("expected user_version=2, got %d", ver)
	}

	// Add two users after migration, close, and re-open to verify idempotency
	_, _ = sA.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('admin', 'h1', 'admin'), ('alice', 'h2', 'user')`)
	_ = sA.Close()

	sA2, err := Open(dirA)
	if err != nil {
		t.Fatalf("re-open migrated db: %v", err)
	}
	defer sA2.Close()
	var cnt int
	_ = sA2.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&cnt)
	if cnt != 2 {
		t.Fatalf("expected 2 users preserved on re-open, got %d", cnt)
	}
}

func TestEnsureFeedColumnsAndDefaultReadModeSetting(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	rawDB, err := sql.Open("sqlite", filepath.Join(dir, "feedweir.db"))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an existing v2 DB before default_view was added
	preDefaultViewV2 := `
		PRAGMA user_version = 2;
		CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, role TEXT NOT NULL DEFAULT 'user', disabled INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE sessions (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, token_hash TEXT NOT NULL UNIQUE, expires_at DATETIME NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE folders (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL DEFAULT 1 REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL, sort_order INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(user_id, name));
		CREATE TABLE feeds (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL DEFAULT 1 REFERENCES users(id) ON DELETE CASCADE, folder_id INTEGER REFERENCES folders(id) ON DELETE SET NULL, title TEXT NOT NULL, feed_url TEXT NOT NULL, site_url TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', icon_url TEXT NOT NULL DEFAULT '', etag TEXT NOT NULL DEFAULT '', last_modified TEXT NOT NULL DEFAULT '', auto_fulltext INTEGER NOT NULL DEFAULT 0, use_proxy INTEGER NOT NULL DEFAULT 0, refresh_interval_min INTEGER NOT NULL DEFAULT 30, last_fetched_at DATETIME, last_error TEXT NOT NULL DEFAULT '', error_count INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(user_id, feed_url));
		CREATE TABLE entries (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL DEFAULT 1 REFERENCES users(id) ON DELETE CASCADE, feed_id INTEGER REFERENCES feeds(id) ON DELETE SET NULL, feed_title_snapshot TEXT NOT NULL DEFAULT '', guid TEXT NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '', summary TEXT NOT NULL DEFAULT '', content_html TEXT NOT NULL DEFAULT '', fulltext_html TEXT NOT NULL DEFAULT '', has_fulltext INTEGER NOT NULL DEFAULT 0, thumbnail_url TEXT NOT NULL DEFAULT '', enclosure_url TEXT NOT NULL DEFAULT '', enclosure_type TEXT NOT NULL DEFAULT '', enclosure_length INTEGER NOT NULL DEFAULT 0, published_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, is_read INTEGER NOT NULL DEFAULT 0, is_read_later INTEGER NOT NULL DEFAULT 0, is_media_archived INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(feed_id, guid));
		CREATE TABLE tags (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL DEFAULT 1 REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL, color TEXT NOT NULL DEFAULT '#3b82f6', created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(user_id, name));
		CREATE TABLE entry_tags (entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE, tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (entry_id, tag_id));
		CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE user_settings (user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, key TEXT NOT NULL, value TEXT NOT NULL, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (user_id, key));
		CREATE TABLE backups (id INTEGER PRIMARY KEY AUTOINCREMENT, filename TEXT NOT NULL UNIQUE, size_bytes INTEGER NOT NULL, trigger_type TEXT NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE VIRTUAL TABLE entries_fts USING fts5(title, summary, content_text, fulltext_text);
	`
	if _, err := rawDB.Exec(preDefaultViewV2); err != nil {
		t.Fatalf("seed pre-default_view v2 db: %v", err)
	}
	_, _ = rawDB.Exec(`INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h1', 'admin'), (2, 'alice', 'h2', 'user')`)
	_, _ = rawDB.Exec(`INSERT INTO feeds(id, user_id, title, feed_url) VALUES (1, 1, 'ExistingFeed', 'https://example.com/rss')`)
	_, _ = rawDB.Exec(`INSERT INTO entries(id, user_id, feed_id, guid, title, is_media_archived) VALUES (1, 1, 1, 'arch-1', 'ArchivedV2Entry', 1)`)
	_, _ = rawDB.Exec(`INSERT INTO settings(key, value) VALUES ('retention_days', '0')`)
	_ = rawDB.Close()

	store, err := Open(dir)
	if err != nil {
		t.Fatalf("open v2 db without default_view: %v", err)
	}
	defer store.Close()

	var dv string
	if err := store.DB.QueryRowContext(ctx, `SELECT default_view FROM feeds WHERE id = 1`).Scan(&dv); err != nil || dv != "global" {
		t.Fatalf("expected existing feed upgraded with default_view='global', got %q err=%v", dv, err)
	}
	listed, totalListed, err := store.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all"})
	if err != nil || totalListed != 1 || !listed[0].IsMediaPinned {
		t.Fatalf("expected existing v2 is_media_archived=1 upgraded to is_media_pinned=true and ListEntries works, got total=%d listed=%+v err=%v", totalListed, listed, err)
	}
	if gotRet := store.GetSetting(ctx, "retention_days"); gotRet != "180" {
		t.Fatalf("expected legacy retention_days=0 upgraded once to 180, got %q", gotRet)
	}
	var avMode int
	if err := store.DB.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&avMode); err != nil || avMode != 2 {
		t.Fatalf("expected PRAGMA auto_vacuum=2 (INCREMENTAL), got %d err=%v", avMode, err)
	}

	if err := store.UpdateSettingsForUser(ctx, 1, true, map[string]string{"default_read_mode": "invalid"}); !errors.Is(err, ErrInvalidSetting) {
		t.Fatalf("expected ErrInvalidSetting on invalid default_read_mode, got %v", err)
	}
	if err := store.UpdateSettingsForUser(ctx, 1, true, map[string]string{"default_read_mode": "fulltext"}); err != nil {
		t.Fatalf("update admin default_read_mode: %v", err)
	}
	s1, _ := store.GetUserSettings(ctx, 1)
	s2, _ := store.GetUserSettings(ctx, 2)
	if s1["default_read_mode"] != "fulltext" || s2["default_read_mode"] != "feed" {
		t.Fatalf("expected per-user default_read_mode isolation, got s1=%q s2=%q", s1["default_read_mode"], s2["default_read_mode"])
	}

	var hasPinned int
	rows, _ := store.DB.QueryContext(ctx, `PRAGMA table_info(feeds)`)
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		_ = rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk)
		if name == "is_pinned" {
			hasPinned = 1
		}
	}
	rows.Close()
	if hasPinned != 1 {
		t.Fatalf("expected feeds.is_pinned added by ensureFeedColumns")
	}

	for _, bad := range []map[string]string{
		{"theme": "neon"},
		{"font_family": "comic"},
		{"line_height": "9.9"},
		{"line_height": "NaN"},
		{"line_height": "Inf"},
		{"content_width": "200"},
		{"start_page": "feed:0"},
	} {
		if err := store.UpdateSettingsForUser(ctx, 1, true, bad); !errors.Is(err, ErrInvalidSetting) {
			t.Fatalf("expected ErrInvalidSetting for %+v, got %v", bad, err)
		}
	}
	if err := store.UpdateSettingsForUser(ctx, 1, true, map[string]string{
		"theme":                 "sepia",
		"font_family":           "serif",
		"line_height":           "2.0",
		"content_width":         "880",
		"start_page":            "feed:1",
		"retention_days":        "3",
		"unread_retention_days": "180",
		"archive_all_media":     "true",
		"show_reading_progress": "true",
	}); err != nil {
		t.Fatalf("expected valid typography/start_page/retention settings accepted, got %v", err)
	}
	for _, badRet := range []map[string]string{
		{"retention_days": "2"},
		{"retention_days": "1"},
		{"unread_retention_days": "2"},
		{"retention_days": "-1"},
		{"archive_all_media": "maybe"},
		{"show_reading_progress": "yes"},
		{"reader_paper_theme": "neon-invalid"},
		{"reader_toolbar_pins": "not-json"},
		{"reader_toolbar_pins": "null"},
		{"reader_toolbar_pins": `["archive_media","siyuan","share","tts"]`},
		{"reader_toolbar_pins": `["archive_media","archive_media"]`},
		{"reader_toolbar_pins": `["unknown_pin"]`},
		{"onboarding_dismissed": "maybe"},
	} {
		if err := store.UpdateSettingsForUser(ctx, 1, true, badRet); !errors.Is(err, ErrInvalidSetting) {
			t.Fatalf("expected ErrInvalidSetting for %+v, got %v", badRet, err)
		}
	}
	defaultsMap, err := store.GetEffectiveSettings(ctx, 1, true)
	if err != nil {
		t.Fatalf("GetEffectiveSettings failed: %v", err)
	}
	if defaultsMap["onboarding_dismissed"] != "false" {
		t.Fatalf("expected default onboarding_dismissed=false, got %q", defaultsMap["onboarding_dismissed"])
	}
	for _, goodPaperPins := range []map[string]string{
		{"reader_paper_theme": ""},
		{"reader_paper_theme": "warm-sand"},
		{"reader_paper_theme": "zinc-dark"},
		{"reader_toolbar_pins": ""},
		{"reader_toolbar_pins": "[]"},
		{"reader_toolbar_pins": `["archive_media","tts","fullscreen"]`},
		{"onboarding_dismissed": "true"},
		{"onboarding_dismissed": "false"},
	} {
		if err := store.UpdateSettingsForUser(ctx, 1, true, goodPaperPins); err != nil {
			t.Fatalf("expected valid paper/toolbar setting %+v accepted, got %v", goodPaperPins, err)
		}
	}
}

func TestSplitPathsPruneOrphanAssetsAndSweep(t *testing.T) {
	ctx := context.Background()
	dbDir := filepath.Join(t.TempDir(), "ssd-db")
	assetsDir := filepath.Join(t.TempDir(), "hdd-assets")
	backupsDir := filepath.Join(t.TempDir(), "hdd-backups")
	exportsDir := filepath.Join(t.TempDir(), "hdd-exports")

	store, err := OpenWithOptions(Options{
		DataDir:     dbDir,
		AssetsDir:   assetsDir,
		BackupsDir:  backupsDir,
		ExportsDir:  exportsDir,
		CacheSizeMB: 32,
	})
	if err != nil {
		t.Fatalf("open split store: %v", err)
	}
	defer store.Close()

	var writeCacheSize, readCacheSize int
	_ = store.WriteDB.QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&writeCacheSize)
	_ = store.ReadDB.QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&readCacheSize)
	// Dual pool splits 32 MB budget: 16 MB write + 4 * 4 MB read.
	if writeCacheSize != -16*1024 || readCacheSize != -4*1024 {
		t.Fatalf("expected split cache_size (write=-16384, read=-4096), got (write=%d, read=%d)", writeCacheSize, readCacheSize)
	}

	seedTestUser(t, store)
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'SplitFeed', 'https://example.com/feed.xml')`)
	feedID, _ := fRes.LastInsertId()

	exclusiveRel := "aa/" + strings.Repeat("a", 64) + ".png"
	sharedRel := "bb/" + strings.Repeat("b", 64) + ".jpg"
	orphanRel := "cc/" + strings.Repeat("c", 64) + ".webp"
	for _, rel := range []string{exclusiveRel, sharedRel, orphanRel} {
		full := filepath.Join(assetsDir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		_ = os.WriteFile(full, []byte("img-"+rel), 0o644)
	}
	// Backdate orphan file mtime to ensure minAge passes
	oldFileTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(filepath.Join(assetsDir, filepath.FromSlash(orphanRel)), oldFileTime, oldFileTime)

	expiredAt := time.Now().UTC().AddDate(0, 0, -200)
	// Expired unread entry referencing exclusive + shared assets
	_, _ = store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read, is_media_archived, published_at)
		VALUES (1, ?, 'exp1', 'Expired', ?, 0, 1, ?)
	`, feedID, `<img src="/api/media/asset/`+exclusiveRel+`"><img src="/api/media/asset/`+sharedRel+`">`, expiredAt)
	// Protected read_later entry also referencing shared asset
	_, _ = store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, thumbnail_url, is_read, is_read_later, is_media_archived, published_at)
		VALUES (1, ?, 'keep1', 'Keep', ?, 1, 1, 1, ?)
	`, feedID, "/api/media/asset/"+sharedRel, expiredAt)

	deleted, removedAssets, err := store.PruneOldEntries(ctx, 180, 180)
	if err != nil || deleted != 1 || removedAssets != 1 {
		t.Fatalf("expected 1 pruned entry and 1 exclusive asset removed, got deleted=%d assets=%d err=%v", deleted, removedAssets, err)
	}
	if _, err := os.Stat(filepath.Join(assetsDir, filepath.FromSlash(exclusiveRel))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected exclusive asset deleted, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(assetsDir, filepath.FromSlash(sharedRel))); err != nil {
		t.Fatalf("expected shared asset kept because protected entry references it: %v", err)
	}

	swept, reclaimedBytes, err := store.SweepOrphanAssets(ctx, 15*time.Minute)
	if err != nil || swept != 1 || reclaimedBytes == 0 {
		t.Fatalf("expected 1 swept orphan asset, got swept=%d bytes=%d err=%v", swept, reclaimedBytes, err)
	}
	if _, err := os.Stat(filepath.Join(assetsDir, filepath.FromSlash(orphanRel))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected orphan asset removed by sweep")
	}

	stats, err := store.GetStorageStats(ctx)
	if err != nil || stats.AssetsDir != assetsDir || stats.BackupsDir != backupsDir || stats.DataDir != dbDir {
		t.Fatalf("expected split dir stats reported, got %+v err=%v", stats, err)
	}
}

func TestEnsureFeedFetchRuleColumnsAndRendererSettingValidation(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)

	// Verify newly added fetch/backoff columns exist on feeds
	cols := map[string]bool{}
	rows, err := s.DB.QueryContext(ctx, `PRAGMA table_info(feeds)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		_ = rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk)
		cols[name] = true
	}
	rows.Close()
	for _, want := range []string{"next_fetch_at", "scraper_selector", "user_agent", "request_cookie"} {
		if !cols[want] {
			t.Fatalf("expected column feeds.%s to exist", want)
		}
	}

	for _, bad := range []map[string]string{
		{"renderer_url": "ftp://renderer.local/scrape"},
		{"renderer_url": "not-a-url"},
		{"renderer_token": "tok\r\nen"},
	} {
		if err := s.UpdateSettingsForUser(ctx, 1, true, bad); !errors.Is(err, ErrInvalidSetting) {
			t.Fatalf("expected ErrInvalidSetting for %+v, got %v", bad, err)
		}
	}
	if err := s.UpdateSettingsForUser(ctx, 1, true, map[string]string{
		"renderer_url":   "http://127.0.0.1:3002/v1/scrape",
		"renderer_token": "secret-token-123",
	}); err != nil {
		t.Fatalf("expected valid renderer settings accepted, got %v", err)
	}
}

func TestAssetPathCollectorAndDeleteCleanupAssets(t *testing.T) {
	ctx := context.Background()

	// 1. AssetPathCollector: empty input, multi-call dedup, order preservation, and independent string backing
	var empty AssetPathCollector
	empty.Add("", "no asset refs here")
	if len(empty.Paths()) != 0 {
		t.Fatalf("expected empty paths, got %v", empty.Paths())
	}

	relA := "aa/" + strings.Repeat("a", 64) + ".png"
	relB := "bb/" + strings.Repeat("b", 64) + ".jpg"
	bigHTML1 := strings.Repeat("x", 1024) + `<img src="/api/media/asset/` + relA + `">` + `<img src="/api/media/asset/` + relB + `">`
	bigHTML2 := `<img src="/api/media/asset/` + relB + `"><img src="/api/media/asset/` + relA + `">`

	var collector AssetPathCollector
	collector.Add(bigHTML1)
	collector.Add(bigHTML2)
	want := []string{relA, relB}
	if !reflect.DeepEqual(collector.Paths(), want) {
		t.Fatalf("expected paths %v, got %v", want, collector.Paths())
	}
	// Verify returned string does not alias bigHTML1 backing bytes
	baseStart := uintptr(unsafe.Pointer(unsafe.StringData(bigHTML1)))
	baseEnd := baseStart + uintptr(len(bigHTML1))
	gotStart := uintptr(unsafe.Pointer(unsafe.StringData(collector.Paths()[0])))
	if gotStart >= baseStart && gotStart < baseEnd {
		t.Fatalf("expected cloned asset path detached from source HTML backing array")
	}

	// 2. DeleteFeedPreservingProtected & DeleteUserAndCleanupFTS asset cleanup
	s := openTestStore(t)
	seedTestUser(t, s)
	u2Res, err := s.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('bob', 'h2', 'user')`)
	if err != nil {
		t.Fatal(err)
	}
	bobID, _ := u2Res.LastInsertId()

	f1Res, _ := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'AdminFeed', 'https://example.com/a.xml')`)
	adminFeedID, _ := f1Res.LastInsertId()
	f2Res, _ := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'BobFeed', 'https://example.com/b.xml')`, bobID)
	bobFeedID, _ := f2Res.LastInsertId()

	exclFeedRel := "11/" + strings.Repeat("1", 64) + ".png"
	sharedFeedRel := "22/" + strings.Repeat("2", 64) + ".jpg"
	bobExclRel := "33/" + strings.Repeat("3", 64) + ".webp"
	for _, rel := range []string{exclFeedRel, sharedFeedRel, bobExclRel} {
		full := filepath.Join(s.AssetsDir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		_ = os.WriteFile(full, []byte("img-"+rel), 0o644)
	}

	// Admin feed: unprotected entry references exclFeedRel + sharedFeedRel; protected read_later entry references sharedFeedRel
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'g1', 'Unprotected', ?)`,
		adminFeedID, `<img src="/api/media/asset/`+exclFeedRel+`"><img src="/api/media/asset/`+sharedFeedRel+`">`)
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, fulltext_html, is_read_later) VALUES (1, ?, 'g2', 'Saved', ?, 1)`,
		adminFeedID, `<img src="/api/media/asset/`+sharedFeedRel+`">`)

	// Bob feed: references bobExclRel and sharedFeedRel
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (?, ?, 'bg1', 'BobPost', ?)`,
		bobID, bobFeedID, `<img src="/api/media/asset/`+bobExclRel+`"><img src="/api/media/asset/`+sharedFeedRel+`">`)

	if err := s.DeleteFeedPreservingProtected(ctx, 1, adminFeedID); err != nil {
		t.Fatalf("DeleteFeedPreservingProtected: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, filepath.FromSlash(exclFeedRel))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected exclusive feed asset deleted, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, filepath.FromSlash(sharedFeedRel))); err != nil {
		t.Fatalf("expected shared asset preserved after DeleteFeedPreservingProtected: %v", err)
	}

	if err := s.DeleteUserAndCleanupFTS(ctx, bobID); err != nil {
		t.Fatalf("DeleteUserAndCleanupFTS: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, filepath.FromSlash(bobExclRel))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected exclusive user asset deleted, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, filepath.FromSlash(sharedFeedRel))); err != nil {
		t.Fatalf("expected shared asset preserved after DeleteUserAndCleanupFTS: %v", err)
	}
}

func TestThemeAndEinkSettings(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)

	// 1. Defaults contain theme_mode, light_theme, dark_theme, eink_mode alongside legacy theme
	got, err := s.GetUserSettings(ctx, 1)
	if err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}
	if got["theme"] != "auto" || got["theme_mode"] != "auto" || got["light_theme"] != "pure-white" || got["dark_theme"] != "zinc-dark" || got["eink_mode"] != "false" {
		t.Fatalf("unexpected theme defaults: %+v", got)
	}

	// 2. Reject invalid values
	for _, bad := range []map[string]string{
		{"theme_mode": "sepia"},
		{"light_theme": "unknown-light"},
		{"dark_theme": "unknown-dark"},
		{"eink_mode": "yes"},
	} {
		if err := s.UpdateSettingsForUser(ctx, 1, true, bad); !errors.Is(err, ErrInvalidSetting) {
			t.Fatalf("expected ErrInvalidSetting for %+v, got %v", bad, err)
		}
	}

	// 3. Legacy sepia-only write directly into DB without theme_mode derives light + warm-sand
	if _, err := s.DB.ExecContext(ctx, `INSERT OR REPLACE INTO user_settings(user_id, key, value) VALUES (1, 'theme', 'sepia')`); err != nil {
		t.Fatalf("seed legacy theme: %v", err)
	}
	legacyGot, err := s.GetUserSettings(ctx, 1)
	if err != nil {
		t.Fatalf("GetUserSettings legacy: %v", err)
	}
	if legacyGot["theme"] != "sepia" || legacyGot["theme_mode"] != "light" || legacyGot["light_theme"] != "warm-sand" {
		t.Fatalf("expected derived light+warm-sand for legacy sepia, got %+v", legacyGot)
	}

	// 4. Legacy UpdateSettingsForUser syncs theme_mode/light_theme, and new keys persist + sync theme
	if err := s.UpdateSettingsForUser(ctx, 1, false, map[string]string{"theme": "dark"}); err != nil {
		t.Fatalf("legacy theme=dark update failed: %v", err)
	}
	afterLegacyDark, err := s.GetUserSettings(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if afterLegacyDark["theme_mode"] != "dark" || afterLegacyDark["theme"] != "dark" {
		t.Fatalf("expected theme_mode=dark synced from legacy theme, got %+v", afterLegacyDark)
	}

	if err := s.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"theme_mode":  "light",
		"light_theme": "warm-sand",
		"dark_theme":  "oled-black",
		"eink_mode":   "true",
	}); err != nil {
		t.Fatalf("new theme settings update failed: %v", err)
	}
	finalGot, err := s.GetUserSettings(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if finalGot["theme_mode"] != "light" || finalGot["light_theme"] != "warm-sand" || finalGot["dark_theme"] != "oled-black" || finalGot["eink_mode"] != "true" || finalGot["theme"] != "sepia" {
		t.Fatalf("unexpected final theme settings: %+v", finalGot)
	}

	// 5. Updating only theme_mode=auto then switching back to theme_mode=light without light_theme preserves legacy theme=sepia when light_theme is still warm-sand
	if err := s.UpdateSettingsForUser(ctx, 1, false, map[string]string{"theme_mode": "auto"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSettingsForUser(ctx, 1, false, map[string]string{"theme_mode": "light"}); err != nil {
		t.Fatal(err)
	}
	revertedLight, err := s.GetUserSettings(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if revertedLight["theme"] != "sepia" || revertedLight["light_theme"] != "warm-sand" {
		t.Fatalf("expected legacy theme=sepia preserved from stored warm-sand, got %+v", revertedLight)
	}
}

func TestFeedSoftUnsubscribeRestoreAndCleanupModes(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)

	fldRes, _ := s.DB.ExecContext(ctx, `INSERT INTO folders(user_id, name) VALUES (1, 'Tech')`)
	folderID, _ := fldRes.LastInsertId()

	fRes1, _ := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, folder_id, title, feed_url, is_pinned) VALUES (1, ?, 'FeedOne', 'https://example.com/one.xml', 1)`, folderID)
	feed1ID, _ := fRes1.LastInsertId()
	fRes2, _ := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, folder_id, title, feed_url) VALUES (1, ?, 'FeedTwo', 'https://example.com/two.xml')`, folderID)
	feed2ID, _ := fRes2.LastInsertId()

	assetExcl := "aa/" + strings.Repeat("a", 64) + ".png"
	assetShared := "bb/" + strings.Repeat("b", 64) + ".png"
	for _, rel := range []string{assetExcl, assetShared} {
		full := filepath.Join(s.AssetsDir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		_ = os.WriteFile(full, []byte("data-"+rel), 0o644)
	}

	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'f1-1', 'KeepAllEntry', ?)`,
		feed1ID, `<img src="/api/media/asset/`+assetShared+`">`)
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read_later, content_html) VALUES (1, ?, 'f2-prot', 'ProtInTwo', 1, ?)`,
		feed2ID, `<img src="/api/media/asset/`+assetShared+`">`)
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'f2-del', 'NormalInTwo', ?)`,
		feed2ID, `<img src="/api/media/asset/`+assetExcl+`">`)

	// 1. Soft unsubscribe FeedOne (cleanup=none): hides from folder view, keeps entries in All, clears pin
	if err := s.UnsubscribeFeedKeepData(ctx, 1, feed1ID); err != nil {
		t.Fatalf("UnsubscribeFeedKeepData: %v", err)
	}
	var isPinned int
	var unsubAt sql.NullTime
	if err := s.DB.QueryRowContext(ctx, `SELECT is_pinned, unsubscribed_at FROM feeds WHERE id = ?`, feed1ID).Scan(&isPinned, &unsubAt); err != nil || isPinned != 0 || !unsubAt.Valid {
		t.Fatalf("expected pinned cleared & unsubscribed_at set, got pinned=%d valid=%v err=%v", isPinned, unsubAt.Valid, err)
	}
	folderEntries, folderTotal, err := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "folder", TargetID: folderID})
	if err != nil || folderTotal != 2 {
		t.Fatalf("expected FeedOne hidden from folder scope (2 entries from FeedTwo), got total=%d entries=%+v err=%v", folderTotal, folderEntries, err)
	}
	_, allTotal, err := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all"})
	if err != nil || allTotal != 3 {
		t.Fatalf("expected all scope to still see all 3 entries, got total=%d err=%v", allTotal, err)
	}

	// 2. Restore FeedOne in place
	if err := s.RestoreUnsubscribedFeed(ctx, 1, feed1ID); err != nil {
		t.Fatalf("RestoreUnsubscribedFeed: %v", err)
	}
	_, folderAfterRestore, err := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "folder", TargetID: folderID})
	if err != nil || folderAfterRestore != 3 {
		t.Fatalf("expected 3 folder entries after restore, got %d err=%v", folderAfterRestore, err)
	}
	if err := s.RestoreUnsubscribedFeed(ctx, 1, feed1ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows restoring already-active feed, got %v", err)
	}

	// 3. DeleteFeedAndAllEntries removes ALL entries (even protected read_later) & exclusive assets, keeping shared asset referenced by FeedOne
	if err := s.DeleteFeedAndAllEntries(ctx, 1, feed2ID); err != nil {
		t.Fatalf("DeleteFeedAndAllEntries: %v", err)
	}
	_, afterDelAll, err := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all"})
	if err != nil || afterDelAll != 1 {
		t.Fatalf("expected only FeedOne's 1 entry left after cleanup=all on FeedTwo, got total=%d err=%v", afterDelAll, err)
	}
	if _, statErr := os.Stat(filepath.Join(s.AssetsDir, filepath.FromSlash(assetExcl))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected exclusive asset removed, statErr=%v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(s.AssetsDir, filepath.FromSlash(assetShared))); statErr != nil {
		t.Fatalf("expected shared asset kept because FeedOne still references it, statErr=%v", statErr)
	}
}

func TestPerUserRetentionAndAdminCap(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)
	u2Res, _ := s.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'h2', 'user')`)
	aliceID, _ := u2Res.LastInsertId()

	f1Res, _ := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'AFeed', 'https://example.com/a.xml')`)
	f1ID, _ := f1Res.LastInsertId()
	f2Res, _ := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'BFeed', 'https://example.com/b.xml')`, aliceID)
	f2ID, _ := f2Res.LastInsertId()

	// Admin sets global=30 and user cap=15
	if err := s.UpdateSettingsForUser(ctx, 1, true, map[string]string{
		"retention_days":          "30",
		"unread_retention_days":   "30",
		"max_user_retention_days": "15",
	}); err != nil {
		t.Fatalf("set admin retention & cap: %v", err)
	}

	// Alice cannot set 0 or >15 days when cap=15
	for _, bad := range []map[string]string{
		{"user_retention_days": "0"},
		{"user_unread_retention_days": "20"},
		{"user_retention_days": "2"},
	} {
		if err := s.UpdateSettingsForUser(ctx, aliceID, false, bad); !errors.Is(err, ErrInvalidSetting) {
			t.Fatalf("expected ErrInvalidSetting for %+v under cap=15, got %v", bad, err)
		}
	}

	// Alice sets custom 5 days read, leaves unread blank (inherits global 30 -> clamped to cap 15)
	if err := s.UpdateSettingsForUser(ctx, aliceID, false, map[string]string{
		"user_retention_days":        " 5 ",
		"user_unread_retention_days": "",
	}); err != nil {
		t.Fatalf("alice valid retention update: %v", err)
	}
	policy, err := s.ResolveUserRetentionPolicy(ctx, aliceID)
	if err != nil {
		t.Fatal(err)
	}
	if policy.EffectiveReadDays != 5 || policy.EffectiveUnreadDays != 15 || policy.MaxDays != 15 {
		t.Fatalf("unexpected resolved policy for alice: %+v", policy)
	}

	// Seed 10-day-old read entry for both users: should be pruned ONLY for alice (5d), NOT for admin (clamped 15d)
	tenDaysAgo := time.Now().UTC().AddDate(0, 0, -10)
	twentyDaysAgo := time.Now().UTC().AddDate(0, 0, -20)
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read, published_at) VALUES (1, ?, 'adm-10', 'Adm10', 1, ?)`, f1ID, tenDaysAgo)
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read, published_at) VALUES (?, ?, 'ali-10', 'Ali10', 1, ?)`, aliceID, f2ID, tenDaysAgo)
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read, published_at) VALUES (?, ?, 'ali-20', 'Ali20', 0, ?)`, aliceID, f2ID, twentyDaysAgo)

	// User-scoped prune only deletes Alice's expired entries (both ali-10 read>5d and ali-20 unread>15d)
	prunedAlice, _, err := s.PruneOldEntriesForUser(ctx, aliceID, policy.EffectiveReadDays, policy.EffectiveUnreadDays)
	if err != nil || prunedAlice != 2 {
		t.Fatalf("expected 2 entries pruned for alice, got %d err=%v", prunedAlice, err)
	}
	_, admTotal, _ := s.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all"})
	_, aliTotal, _ := s.ListEntries(ctx, EntryFilter{UserID: aliceID, Scope: "all"})
	if admTotal != 1 || aliTotal != 0 {
		t.Fatalf("expected isolation admTotal=1 aliTotal=0, got %d / %d", admTotal, aliTotal)
	}

	// PruneOldEntriesForAllUsers handles remaining old items cleanly
	twentyFiveDaysAgo := time.Now().UTC().AddDate(0, 0, -25)
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read, published_at) VALUES (1, ?, 'adm-25', 'Adm25', 1, ?)`, f1ID, twentyFiveDaysAgo)
	delAll, _, err := s.PruneOldEntriesForAllUsers(ctx)
	if err != nil || delAll != 1 {
		t.Fatalf("expected 1 admin entry pruned by PruneOldEntriesForAllUsers under cap 15d, got %d err=%v", delAll, err)
	}
}

func TestEntryAnnotationsAndPruneProtection(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)
	u2Res, _ := s.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('bob', 'h2', 'user')`)
	bobID, _ := u2Res.LastInsertId()

	f1Res, _ := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'Feed1', 'https://example.com/1.xml')`)
	f1ID, _ := f1Res.LastInsertId()
	oldTime := time.Now().UTC().AddDate(0, 0, -200)
	e1Res, _ := s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read, published_at) VALUES (1, ?, 'g1', 'OldAnnotated', 1, ?)`, f1ID, oldTime)
	e1ID, _ := e1Res.LastInsertId()
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read, published_at) VALUES (1, ?, 'g2', 'OldPlain', 1, ?)`, f1ID, oldTime)

	// Validation checks
	if _, err := s.CreateEntryAnnotation(ctx, 1, e1ID, EntryAnnotation{QuoteText: "   "}); !errors.Is(err, ErrInvalidAnnotation) {
		t.Fatalf("expected ErrInvalidAnnotation on empty quote, got %v", err)
	}
	if _, err := s.CreateEntryAnnotation(ctx, 1, e1ID, EntryAnnotation{QuoteText: "ok", Color: "red"}); !errors.Is(err, ErrInvalidAnnotation) {
		t.Fatalf("expected ErrInvalidAnnotation on bad color, got %v", err)
	}

	// Create annotation
	created, err := s.CreateEntryAnnotation(ctx, 1, e1ID, EntryAnnotation{
		ViewMode:      "feed",
		QuoteText:     "highlighted phrase",
		PrefixContext: "before ",
		SuffixContext: " after",
		Color:         "blue",
		Note:          "my note",
	})
	if err != nil || created.ID <= 0 || created.Color != "blue" || created.Note != "my note" {
		t.Fatalf("CreateEntryAnnotation failed: %+v err=%v", created, err)
	}

	// Cross-user isolation
	if _, err := s.ListEntryAnnotations(ctx, bobID, e1ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows listing another user's entry annotations, got %v", err)
	}
	if _, err := s.UpdateEntryAnnotation(ctx, bobID, created.ID, nil, strPtr("hack")); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows updating another user's annotation, got %v", err)
	}

	// Update annotation
	newColor := "green"
	newNote := "updated note"
	updated, err := s.UpdateEntryAnnotation(ctx, 1, created.ID, &newColor, &newNote)
	if err != nil || updated.Color != "green" || updated.Note != "updated note" {
		t.Fatalf("UpdateEntryAnnotation failed: %+v err=%v", updated, err)
	}

	// Storage stats protected count & prune protection
	stats, err := s.GetUserStorageStats(ctx, 1)
	if err != nil || stats.ProtectedCount != 1 {
		t.Fatalf("expected ProtectedCount=1 for annotated entry, got %+v err=%v", stats, err)
	}
	pruned, _, err := s.PruneOldEntriesForUser(ctx, 1, 30, 30)
	if err != nil || pruned != 1 {
		t.Fatalf("expected only OldPlain (1) pruned while OldAnnotated is protected, got pruned=%d err=%v", pruned, err)
	}
	// DeleteFeedPreservingProtected preserves OldAnnotated
	if err := s.DeleteFeedPreservingProtected(ctx, 1, f1ID); err != nil {
		t.Fatalf("DeleteFeedPreservingProtected: %v", err)
	}
	keptEntry, err := s.GetEntryForUser(ctx, 1, e1ID)
	if err != nil || keptEntry == nil {
		t.Fatalf("expected annotated entry preserved after DeleteFeedPreservingProtected, got %+v err=%v", keptEntry, err)
	}

	// Delete annotation cleanly
	if err := s.DeleteEntryAnnotation(ctx, 1, created.ID); err != nil {
		t.Fatalf("DeleteEntryAnnotation: %v", err)
	}
	listAfter, err := s.ListEntryAnnotations(ctx, 1, e1ID)
	if err != nil || len(listAfter) != 0 {
		t.Fatalf("expected empty annotations after delete, got %+v err=%v", listAfter, err)
	}
}

func TestUserSecretsAndViewFeedOverridesPatch(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)

	// 1. Secrets never leak into GetUserSettings or GetEffectiveSettings
	if err := s.SetUserSecret(ctx, 1, SecretWebDAVPassword, "super-secret-dav-pwd"); err != nil {
		t.Fatalf("SetUserSecret: %v", err)
	}
	has, err := s.HasUserSecret(ctx, 1, SecretWebDAVPassword)
	if err != nil || !has {
		t.Fatalf("expected HasUserSecret=true, got %v err=%v", has, err)
	}
	gotSecret, err := s.GetUserSecret(ctx, 1, SecretWebDAVPassword)
	if err != nil || gotSecret != "super-secret-dav-pwd" {
		t.Fatalf("GetUserSecret mismatch: %q err=%v", gotSecret, err)
	}
	userSettings, err := s.GetUserSettings(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := userSettings[SecretWebDAVPassword]; exists {
		t.Fatalf("secret leaked into GetUserSettings")
	}
	if err := s.DeleteUserSecret(ctx, 1, SecretWebDAVPassword); err != nil {
		t.Fatal(err)
	}
	if hasAfter, _ := s.HasUserSecret(ctx, 1, SecretWebDAVPassword); hasAfter {
		t.Fatalf("expected secret deleted")
	}

	// 2. Concurrent/sequential device patches to view_feed_overrides_patch preserve sibling keys
	if err := s.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"view_feed_overrides_patch": `{"desktop:10":{"layout":"grid","only_unread":true}}`,
	}); err != nil {
		t.Fatalf("patch desktop:10: %v", err)
	}
	if err := s.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"view_feed_overrides_patch": `{"mobile:20":{"layout":"magazine"}}`,
	}); err != nil {
		t.Fatalf("patch mobile:20: %v", err)
	}
	afterPatch, _ := s.GetUserSettings(ctx, 1)
	var obj map[string]map[string]any
	if err := json.Unmarshal([]byte(afterPatch["view_feed_overrides"]), &obj); err != nil {
		t.Fatalf("unmarshal view_feed_overrides: %v (%s)", err, afterPatch["view_feed_overrides"])
	}
	if obj["desktop:10"]["layout"] != "grid" || obj["mobile:20"]["layout"] != "magazine" {
		t.Fatalf("expected both device overrides preserved after patch merge, got %+v", obj)
	}

	// Delete single key via null value
	if err := s.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"view_feed_overrides_patch": `{"desktop:10":null}`,
	}); err != nil {
		t.Fatalf("delete key via null patch: %v", err)
	}
	afterDel, _ := s.GetUserSettings(ctx, 1)
	obj = nil
	_ = json.Unmarshal([]byte(afterDel["view_feed_overrides"]), &obj)
	if _, exists := obj["desktop:10"]; exists || obj["mobile:20"]["layout"] != "magazine" {
		t.Fatalf("expected desktop:10 removed and mobile:20 preserved, got %+v", obj)
	}
}

func TestReadableFeedAssetDirMigrationAndAnnotationsList(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (2, 'bob', 'hash', 'user')`)
	if err != nil {
		t.Fatalf("seed bob: %v", err)
	}

	// 1. BuildFeedAssetDir sanitization and ResolveFeedAssetDir stability across feed renames
	dir1 := BuildFeedAssetDir(42, "中文 / 订阅:Feed*")
	if strings.ContainsAny(dir1, "/\\:*?\"<>|") || !strings.HasPrefix(dir1, "feed-42_") {
		t.Fatalf("unexpected BuildFeedAssetDir: %q", dir1)
	}
	oldDir := "feed-42_旧名字"
	if err := os.MkdirAll(filepath.Join(s.AssetsDir, oldDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if resolved := ResolveFeedAssetDir(s.AssetsDir, 42, "新名字"); resolved != oldDir {
		t.Fatalf("expected ResolveFeedAssetDir to reuse %q across renames, got %q", oldDir, resolved)
	}

	// 2. Legacy 2-hex bucket migration including shared image across two feeds
	f1Res, err := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, '极客公园', 'https://a.example/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	f1ID, _ := f1Res.LastInsertId()
	f2Res, err := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'BlogFinder', 'https://b.example/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	f2ID, _ := f2Res.LastInsertId()

	hashA := strings.Repeat("a", 64) + ".png"
	hashB := strings.Repeat("b", 64) + ".png"
	hashOrphan := strings.Repeat("c", 64) + ".png"
	legacyARel := "aa/" + hashA
	legacyBRel := "bb/" + hashB
	legacyOrphanRel := "cc/" + hashOrphan
	for _, rel := range []string{legacyARel, legacyBRel, legacyOrphanRel} {
		full := filepath.Join(s.AssetsDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("PNGDATA-"+rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	e1Res, err := s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html, fulltext_html, thumbnail_url) VALUES (1, ?, 'g1', '第一篇高亮文章', ?, ?, ?)`,
		f1ID, `<p>hello</p><img src="/api/media/asset/`+legacyARel+`">`, `<p>fulltext</p><img src="/api/media/asset/`+legacyBRel+`">`, "/api/media/asset/"+legacyARel)
	if err != nil {
		t.Fatal(err)
	}
	e1ID, _ := e1Res.LastInsertId()
	e2Res, err := s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'g2', '第二篇共享图', ?)`,
		f2ID, `<img src="/api/media/asset/`+legacyARel+`">`)
	if err != nil {
		t.Fatal(err)
	}
	e2ID, _ := e2Res.LastInsertId()
	eBobRes, err := s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (2, ?, 'gb', 'Bob文章', '<p>bob</p>')`, f1ID)
	if err != nil {
		t.Fatal(err)
	}
	eBobID, _ := eBobRes.LastInsertId()

	if err := s.UpsertAssetURLCache(ctx, AssetURLCacheEntry{
		SourceURL: "https://img.example/shared.png",
		AssetPath: "/api/media/asset/" + legacyARel,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM settings WHERE key = 'assets_layout_version'`); err != nil {
		t.Fatal(err)
	}

	moved, err := s.MigrateLegacyAssetsToFeedDirs(ctx)
	if err != nil {
		t.Fatalf("MigrateLegacyAssetsToFeedDirs: %v", err)
	}
	if moved < 2 {
		t.Fatalf("expected >= 2 migrated assets, got %d", moved)
	}

	f1Dir := BuildFeedAssetDir(f1ID, "极客公园")
	f2Dir := BuildFeedAssetDir(f2ID, "BlogFinder")
	if _, err := os.Stat(filepath.Join(s.AssetsDir, f1Dir, hashA)); err != nil {
		t.Fatalf("expected shared asset copied/linked into feed 1 dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, f2Dir, hashA)); err != nil {
		t.Fatalf("expected shared asset copied/linked into feed 2 dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, f1Dir, hashB)); err != nil {
		t.Fatalf("expected fulltext asset migrated into feed 1 dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, "aa")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy aa/ bucket removed after migration, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, "bb")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy bb/ bucket removed after migration, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, "cc")); !os.IsNotExist(err) {
		t.Fatalf("expected orphan legacy cc/ bucket removed after migration, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, f1Dir, hashOrphan)); !os.IsNotExist(err) {
		t.Fatalf("expected orphan asset not copied into feed 1 dir, err=%v", err)
	}
	if cached, _ := s.GetAssetURLCache(ctx, "https://img.example/shared.png"); cached != nil {
		t.Fatalf("expected stale asset_url_cache row cleaned after migration, got %+v", cached)
	}
	if ver := s.GetSetting(ctx, "assets_layout_version"); ver != "feed_v1" {
		t.Fatalf("expected assets_layout_version=feed_v1, got %q", ver)
	}

	var e1HTML, e1Fulltext, e1Thumb, e2HTML string
	if err := s.DB.QueryRowContext(ctx, `SELECT content_html, fulltext_html, thumbnail_url FROM entries WHERE id = ?`, e1ID).Scan(&e1HTML, &e1Fulltext, &e1Thumb); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT content_html FROM entries WHERE id = ?`, e2ID).Scan(&e2HTML); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e1HTML, "/api/media/asset/"+f1Dir+"/"+hashA) || e1Thumb != "/api/media/asset/"+f1Dir+"/"+hashA {
		t.Fatalf("unexpected feed 1 entry rewritten paths: html=%q thumb=%q", e1HTML, e1Thumb)
	}
	if !strings.Contains(e1Fulltext, "/api/media/asset/"+f1Dir+"/"+hashB) {
		t.Fatalf("unexpected feed 1 entry rewritten fulltext path: %q", e1Fulltext)
	}
	if !strings.Contains(e2HTML, "/api/media/asset/"+f2Dir+"/"+hashA) {
		t.Fatalf("unexpected feed 2 entry rewritten path: %q", e2HTML)
	}
	if again, err := s.MigrateLegacyAssetsToFeedDirs(ctx); err != nil || again != 0 {
		t.Fatalf("expected idempotent 0 on second migration run, got (%d, %v)", again, err)
	}

	// 3. CountUserAnnotations & ListUserAnnotations pagination, search & user isolation
	if _, err := s.CreateEntryAnnotation(ctx, 1, e1ID, EntryAnnotation{
		ViewMode: "feed", Color: "yellow", QuoteText: "第一条重点摘录", Note: "架构笔记", PrefixContext: "a", SuffixContext: "b",
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if _, err := s.CreateEntryAnnotation(ctx, 1, e2ID, EntryAnnotation{
		ViewMode: "fulltext", Color: "blue", QuoteText: "Rust 所有权规则 100%_val", Note: "稍后复习", PrefixContext: "c", SuffixContext: "d",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateEntryAnnotation(ctx, 2, eBobID, EntryAnnotation{
		ViewMode: "feed", Color: "green", QuoteText: "Bob Secret", Note: "Rust private",
	}); err != nil {
		t.Fatal(err)
	}

	if cnt, err := s.CountUserAnnotations(ctx, 1); err != nil || cnt != 2 {
		t.Fatalf("expected CountUserAnnotations(1)=2, got %d err=%v", cnt, err)
	}
	if cntBob, err := s.CountUserAnnotations(ctx, 2); err != nil || cntBob != 1 {
		t.Fatalf("expected CountUserAnnotations(2)=1, got %d err=%v", cntBob, err)
	}

	page1, total, err := s.ListUserAnnotations(ctx, 1, "", 1, 0)
	if err != nil || total != 2 || len(page1) != 1 || page1[0].EntryID != e2ID || page1[0].FeedTitle != "BlogFinder" {
		t.Fatalf("unexpected ListUserAnnotations page 1: items=%+v total=%d err=%v", page1, total, err)
	}
	filtered, fTotal, err := s.ListUserAnnotations(ctx, 1, "100%_", 10, 0)
	if err != nil || fTotal != 1 || len(filtered) != 1 || filtered[0].QuoteText != "Rust 所有权规则 100%_val" {
		t.Fatalf("expected LIKE wildcard-escaped search for '100%%_', got items=%+v total=%d err=%v", filtered, fTotal, err)
	}
}

func TestBatchCleanupUnreferencedAssets(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedTestUser(t, s)

	fRes, err := s.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'BatchFeed', 'https://batch.example/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()
	feedDir := BuildFeedAssetDir(feedID, "BatchFeed")

	keptContentName := strings.Repeat("1", 64) + ".png"
	keptContentRel := feedDir + "/" + keptContentName
	keptFulltextName := strings.Repeat("d", 64) + ".png"
	keptFulltextRel := feedDir + "/" + keptFulltextName
	keptThumbName := strings.Repeat("e", 64) + ".png"
	keptThumbRel := feedDir + "/" + keptThumbName
	for _, rel := range []string{keptContentRel, keptFulltextRel, keptThumbRel} {
		full := filepath.Join(s.AssetsDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html, fulltext_html, thumbnail_url) VALUES (1, ?, 'b1', 'Keep', ?, ?, ?)`,
		feedID,
		`<img src="/api/media/asset/`+keptContentRel+`">`,
		`<img src="/api/media/asset/`+keptFulltextRel+`">`,
		"/api/media/asset/"+keptThumbRel,
	); err != nil {
		t.Fatal(err)
	}

	candidates := []string{keptContentRel, keptContentRel, keptFulltextRel, keptThumbRel, "../escape.png"}
	orphanDir := BuildFeedAssetDir(999, "OrphanFeed")
	var orphanRels []string
	for i := 0; i < 10; i++ {
		hexChar := fmt.Sprintf("%x", i+2)
		name := strings.Repeat(hexChar, 64) + ".png"
		rel := orphanDir + "/" + name
		full := filepath.Join(s.AssetsDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("orphan"), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = s.UpsertAssetURLCache(ctx, AssetURLCacheEntry{
			SourceURL: fmt.Sprintf("https://batch.example/o%d.png", i),
			AssetPath: "/api/media/asset/" + rel,
		})
		candidates = append(candidates, rel)
		orphanRels = append(orphanRels, rel)
	}

	// Cancelled context must safely abort batch scan without deleting anything
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if removedCancelled := s.CleanupUnreferencedAssets(cancelledCtx, candidates); removedCancelled != 0 {
		t.Fatalf("expected 0 deletions on cancelled batch cleanup, got %d", removedCancelled)
	}
	for _, rel := range orphanRels {
		if _, err := os.Stat(filepath.Join(s.AssetsDir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("expected orphan %q preserved when batch scan aborted: %v", rel, err)
		}
	}

	// Valid batch cleanup removes all 10 orphans while preserving content/fulltext/thumbnail references
	removed := s.CleanupUnreferencedAssets(ctx, candidates)
	if removed != 10 {
		t.Fatalf("expected 10 unreferenced assets removed in batch path, got %d", removed)
	}
	for _, rel := range []string{keptContentRel, keptFulltextRel, keptThumbRel} {
		if _, err := os.Stat(filepath.Join(s.AssetsDir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("expected referenced asset %q preserved: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(s.AssetsDir, orphanDir)); !os.IsNotExist(err) {
		t.Fatalf("expected empty orphan feed dir removed, err=%v", err)
	}
	if cached, _ := s.GetAssetURLCache(ctx, "https://batch.example/o0.png"); cached != nil {
		t.Fatalf("expected asset_url_cache row cleaned for deleted orphan asset, got %+v", cached)
	}

	// Also test small (< 8) fast path leaves referenced files intact
	if smallRemoved := s.CleanupUnreferencedAssets(ctx, []string{keptContentRel, keptFulltextRel, keptThumbRel}); smallRemoved != 0 {
		t.Fatalf("expected 0 removed in small-batch check, got %d", smallRemoved)
	}

	// Verify MigrateLegacyAssetsToFeedDirs aborts cleanly without writing feed_v1 on cancelled context
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM settings WHERE key = 'assets_layout_version'`)
	legacyFailRel := "dd/" + strings.Repeat("f", 64) + ".png"
	legacyFailFull := filepath.Join(s.AssetsDir, filepath.FromSlash(legacyFailRel))
	_ = os.MkdirAll(filepath.Dir(legacyFailFull), 0o755)
	_ = os.WriteFile(legacyFailFull, []byte("orphan-dd"), 0o644)
	if _, err := s.MigrateLegacyAssetsToFeedDirs(cancelledCtx); err == nil {
		t.Fatalf("expected cancelled context error from MigrateLegacyAssetsToFeedDirs")
	}
	if ver := s.GetSetting(ctx, "assets_layout_version"); ver != "" {
		t.Fatalf("expected assets_layout_version unset on migration error, got %q", ver)
	}
	if _, err := os.Stat(legacyFailFull); err != nil {
		t.Fatalf("expected legacy asset %q preserved when migration aborted: %v", legacyFailRel, err)
	}
}

func TestPinAssetInFlightPreventsGCAndSweep(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer s.Close()

	pinnedRel := "feed-9_inflight/" + strings.Repeat("e", 64) + ".png"
	pinnedFull := filepath.Join(s.AssetsDir, filepath.FromSlash(pinnedRel))
	if err := os.MkdirAll(filepath.Dir(pinnedFull), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pinnedFull, []byte("inflight-png"), 0o644); err != nil {
		t.Fatal(err)
	}

	unpin1 := s.PinAssetInFlight("/api/media/asset/" + pinnedRel)
	unpin2 := s.PinAssetInFlight(pinnedRel)

	if removed := s.CleanupUnreferencedAssets(ctx, []string{pinnedRel}); removed != 0 {
		t.Fatalf("expected pinned asset skipped by CleanupUnreferencedAssets, removed=%d", removed)
	}
	if swept, _, err := s.SweepOrphanAssets(ctx, 0); err != nil || swept != 0 {
		t.Fatalf("expected pinned asset skipped by SweepOrphanAssets, swept=%d err=%v", swept, err)
	}

	// Idempotent double unpin must keep refcount accurate while second pin is still held
	unpin1()
	unpin1()
	if removed := s.CleanupUnreferencedAssets(ctx, []string{pinnedRel}); removed != 0 {
		t.Fatalf("expected asset still pinned while second pin active, removed=%d", removed)
	}

	unpin2()
	if removed := s.CleanupUnreferencedAssets(ctx, []string{pinnedRel}); removed != 1 {
		t.Fatalf("expected asset deleted after all pins released, removed=%d", removed)
	}
}

func TestDefaultCacheWatermarkAndShrinkMemory(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open default store: %v", err)
	}
	defer store.Close()

	var writeCacheSize, readCacheSize int
	if err := store.WriteDB.QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&writeCacheSize); err != nil {
		t.Fatalf("query write PRAGMA cache_size: %v", err)
	}
	if err := store.ReadDB.QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&readCacheSize); err != nil {
		t.Fatalf("query read PRAGMA cache_size: %v", err)
	}
	// Dual pool splits 8 MB default budget: 4 MB write + 4 * 1 MB read.
	if writeCacheSize != -4*1024 || readCacheSize != -1*1024 {
		t.Fatalf("expected split default cache_size (write=-4096, read=-1024), got (write=%d, read=%d)", writeCacheSize, readCacheSize)
	}
	if err := store.ShrinkMemory(ctx); err != nil {
		t.Fatalf("ShrinkMemory failed: %v", err)
	}
	if err := store.IncrementalVacuum(ctx, 200); err != nil {
		t.Fatalf("IncrementalVacuum failed: %v", err)
	}

	// Verify GetEntriesByIDsForUser across >500 SQL chunk boundary preserves order, ignores missing IDs, and deduplicates.
	seedTestUser(t, store)
	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'ChunkFeed', 'https://example.com/chunk.xml')`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()
	const total = 525
	baseTime := time.Now().UTC().Add(-time.Hour)
	for i := 0; i < total; i++ {
		if _, err := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, published_at)
			VALUES (1, ?, ?, ?, ?)
		`, feedID, fmt.Sprintf("chunk-guid-%d", i), fmt.Sprintf("Chunk Entry %d", i), baseTime.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := store.ListEntryIDsForUser(ctx, 1)
	if err != nil || len(ids) != total {
		t.Fatalf("ListEntryIDsForUser: len=%d err=%v", len(ids), err)
	}
	withDupAndMissing := append(append([]int64{999999}, ids...), ids[0], 888888)
	gotEntries, err := store.GetEntriesByIDsForUser(ctx, 1, withDupAndMissing)
	if err != nil {
		t.Fatalf("GetEntriesByIDsForUser: %v", err)
	}
	if len(gotEntries) != total || gotEntries[0].ID != ids[0] || gotEntries[total-1].ID != ids[total-1] {
		t.Fatalf("unexpected chunked fetch result len=%d first=%d last=%d", len(gotEntries), gotEntries[0].ID, gotEntries[len(gotEntries)-1].ID)
	}
}

func strPtr(s string) *string { return &s }

func TestExportSnapshotAndStagedBootRestore(t *testing.T) {
	ctx := context.Background()
	srcStore := openTestStore(t)
	seedTestUser(t, srcStore)
	fRes, err := srcStore.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'SnapFeed', 'https://example.com/snap.xml')`)
	if err != nil {
		t.Fatal(err)
	}
	fid, _ := fRes.LastInsertId()
	if _, err := srcStore.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read_later) VALUES (1, ?, 'snap-g1', 'Snapshot Article', 1)`, fid); err != nil {
		t.Fatal(err)
	}

	snapPath := filepath.Join(t.TempDir(), "snap.db")
	if err := srcStore.ExportSnapshotTo(ctx, snapPath); err != nil {
		t.Fatalf("ExportSnapshotTo: %v", err)
	}

	// Target instance in separate dirs (simulating split SSD DataDir + HDD BackupsDir)
	dstRoot := t.TempDir()
	dstData := filepath.Join(dstRoot, "data")
	dstAssets := filepath.Join(dstRoot, "assets")
	dstBackups := filepath.Join(dstRoot, "backups")
	dstExports := filepath.Join(dstRoot, "exports")
	dstStore, err := OpenWithOptions(Options{
		DataDir:    dstData,
		AssetsDir:  dstAssets,
		BackupsDir: dstBackups,
		ExportsDir: dstExports,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = dstStore.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'olduser', 'h', 'admin')`)

	// Reject bogus file before staging
	badFile := filepath.Join(t.TempDir(), "bad.db")
	_ = os.WriteFile(badFile, []byte("not a sqlite database at all"), 0o644)
	if _, err := dstStore.StagePendingDBRestore(ctx, badFile); err == nil {
		t.Fatalf("expected StagePendingDBRestore to reject corrupt file")
	}

	stagedName, err := dstStore.StagePendingDBRestore(ctx, snapPath)
	if err != nil {
		t.Fatalf("StagePendingDBRestore: %v", err)
	}
	if stagedName != PendingRestoreFilename {
		t.Fatalf("unexpected stagedName: %s", stagedName)
	}
	if _, err := os.Stat(filepath.Join(dstData, PendingRestoreFilename)); err != nil {
		t.Fatalf("expected pending restore file on disk: %v", err)
	}
	_ = dstStore.Close()

	// Re-open applies pending restore atomically and creates pre-restore backup
	reopened, err := OpenWithOptions(Options{
		DataDir:    dstData,
		AssetsDir:  dstAssets,
		BackupsDir: dstBackups,
		ExportsDir: dstExports,
	})
	if err != nil {
		t.Fatalf("reopen after staged restore: %v", err)
	}
	defer reopened.Close()

	if _, err := os.Stat(filepath.Join(dstData, PendingRestoreFilename)); !os.IsNotExist(err) {
		t.Fatalf("expected pending restore file consumed after reopen")
	}
	var gotTitle string
	if err := reopened.DB.QueryRowContext(ctx, `SELECT title FROM entries WHERE guid = 'snap-g1'`).Scan(&gotTitle); err != nil || gotTitle != "Snapshot Article" {
		t.Fatalf("expected restored entry from snapshot, got %q err=%v", gotTitle, err)
	}
	preFiles, _ := filepath.Glob(filepath.Join(dstBackups, "feedweir-pre-restore-*.db"))
	if len(preFiles) != 1 {
		t.Fatalf("expected 1 pre-restore backup in BackupsDir, got %d", len(preFiles))
	}

	// Verify DB proxy_url normalization and webdav_mode=db RBAC
	if err := reopened.UpdateSettingsForUser(ctx, 1, false, map[string]string{"webdav_mode": "db"}); !errors.Is(err, ErrForbiddenSetting) {
		t.Fatalf("expected non-admin webdav_mode=db rejected with ErrForbiddenSetting, got %v", err)
	}
	if err := reopened.UpdateSettingsForUser(ctx, 1, true, map[string]string{
		"proxy_url":          "192.168.1.9:7890",
		"webdav_mode":        "db",
		"webdav_asset_scope": "none",
	}); err != nil {
		t.Fatalf("admin UpdateSettingsForUser failed: %v", err)
	}
	eff, _ := reopened.GetEffectiveSettings(ctx, 1, true)
	if eff["proxy_url"] != "http://192.168.1.9:7890" || eff["webdav_mode"] != "db" || eff["webdav_asset_scope"] != "none" {
		t.Fatalf("unexpected effective settings: proxy=%q mode=%q scope=%q", eff["proxy_url"], eff["webdav_mode"], eff["webdav_asset_scope"])
	}
}

func TestPhase4DBIndexesTombstonesFTSRepairSessionsAndTempSweep(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	// Pre-seed stale staging file older than 1h and verify OpenWithOptions cleans it up
	staleStage := filepath.Join(dataDir, "feedweir.db.restore-staging-old")
	_ = os.WriteFile(staleStage, []byte("junk"), 0o644)
	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(staleStage, oldTime, oldTime)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := os.Stat(staleStage); !os.IsNotExist(err) {
		t.Fatalf("expected stale staging file cleaned on startup")
	}

	// 1. Performance indexes exist
	for _, idxName := range []string{
		"idx_feeds_user_unsub",
		"idx_entries_user_unread_feed",
		"idx_entry_tags_tag_entry",
		"idx_sessions_user_id",
		"idx_sessions_expires_at",
	} {
		var found int
		if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`, idxName).Scan(&found); err != nil || found != 1 {
			t.Fatalf("expected performance index %s to exist, got found=%d err=%v", idxName, found, err)
		}
	}

	seedTestUser(t, store)

	// 2. Expired vs active session cleanup
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO sessions(user_id, token_hash, expires_at) VALUES (1, 'exp1', datetime('now', '-1 hour'))`)
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO sessions(user_id, token_hash, expires_at) VALUES (1, 'act1', datetime('now', '+1 day'))`)
	cleanedSess, err := store.CleanupExpiredSessions(ctx)
	if err != nil || cleanedSess != 1 {
		t.Fatalf("expected 1 expired session removed, got %d err=%v", cleanedSess, err)
	}
	var activeSess int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE token_hash = 'act1'`).Scan(&activeSess)
	if activeSess != 1 {
		t.Fatalf("expected active session preserved")
	}

	// 3. Tombstone compaction advances min_valid_seq and triggers ResetRequired
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'F4', 'https://example.com/f4.xml')`)
	feedID, _ := fRes.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'g-p4', 'Phase4FTSEntry', '<p>UniqueFTSRepairToken</p>')`, feedID)
	entryID, _ := eRes.LastInsertId()

	oldStamp := time.Now().UTC().Add(-100 * 24 * time.Hour).Format("2006-01-02 15:04:05")
	freshStamp := time.Now().UTC().Add(-time.Hour).Format("2006-01-02 15:04:05")
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO deleted_entries(user_id, entry_id, sync_seq, deleted_at) VALUES (1, 1001, 5, ?)`, oldStamp)
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO deleted_entries(user_id, entry_id, sync_seq, deleted_at) VALUES (1, 1002, 12, ?)`, freshStamp)
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO deleted_annotations(user_id, annotation_id, sync_seq, deleted_at) VALUES (1, 2001, 8, ?)`, oldStamp)
	_, _ = store.DB.ExecContext(ctx, `UPDATE sync_meta SET value = 20 WHERE key = 'last_seq'`)
	delEnt, delAnn, minSeq, err := store.CompactSyncTombstones(ctx, 90*24*time.Hour)
	if err != nil || delEnt != 1 || delAnn != 1 || minSeq != 8 {
		t.Fatalf("unexpected CompactSyncTombstones result: delEnt=%d delAnn=%d minSeq=%d err=%v", delEnt, delAnn, minSeq, err)
	}
	// Calling CompactSyncTombstones with nothing left to purge preserves returned minSeq=8
	delEnt2, delAnn2, minSeq2, err := store.CompactSyncTombstones(ctx, 90*24*time.Hour)
	if err != nil || delEnt2 != 0 || delAnn2 != 0 || minSeq2 != 8 {
		t.Fatalf("expected second CompactSyncTombstones to preserve minSeq=8, got delEnt=%d delAnn=%d minSeq=%d err=%v", delEnt2, delAnn2, minSeq2, err)
	}
	changes, err := store.ListEntriesSince(ctx, 1, 7, 50, false)
	if err != nil || !changes.ResetRequired {
		t.Fatalf("expected ResetRequired=true when since_seq (7) < min_valid_seq (8), got %+v err=%v", changes, err)
	}

	// 4. FTS repair removes orphan rows and rebuilds missing rows (and fast-path returns 0,0)
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO entries_fts(rowid, title, summary, content_text, fulltext_text) VALUES (99999, 'Orphan', '', '', '')`)
	repaired, orphans, err := store.RepairFTSIndex(ctx, func(raw string) string {
		return strings.ReplaceAll(strings.ReplaceAll(raw, "<p>", ""), "</p>", "")
	})
	if err != nil || repaired != 1 || orphans != 1 {
		t.Fatalf("expected repaired=1 orphans=1, got repaired=%d orphans=%d err=%v", repaired, orphans, err)
	}
	repaired2, orphans2, err := store.RepairFTSIndex(ctx, nil)
	if err != nil || repaired2 != 0 || orphans2 != 0 {
		t.Fatalf("expected fast-path RepairFTSIndex=0,0, got repaired=%d orphans=%d err=%v", repaired2, orphans2, err)
	}
	var ftsHits int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'UniqueFTSRepairToken'`).Scan(&ftsHits)
	if ftsHits != 1 {
		t.Fatalf("expected FTS5 match after repair for entry %d", entryID)
	}

	// 5. SweepOrphanAssets removes old temp files while keeping fresh ones
	subDir := filepath.Join(store.AssetsDir, "feed-1_F4")
	_ = os.MkdirAll(subDir, 0o755)
	oldTmp := filepath.Join(subDir, ".tmp-stale")
	freshTmp := filepath.Join(subDir, ".tmp-fresh")
	_ = os.WriteFile(oldTmp, []byte("old"), 0o644)
	_ = os.WriteFile(freshTmp, []byte("fresh"), 0o644)
	_ = os.Chtimes(oldTmp, oldTime, oldTime)
	removed, _, sweepErr := store.SweepOrphanAssets(ctx, 15*time.Minute)
	if sweepErr != nil || removed != 1 {
		t.Fatalf("expected 1 stale temp asset swept, got %d err=%v", removed, sweepErr)
	}
	if _, err := os.Stat(oldTmp); !os.IsNotExist(err) {
		t.Fatalf("expected old tmp asset removed")
	}
	if _, err := os.Stat(freshTmp); err != nil {
		t.Fatalf("expected fresh tmp asset preserved: %v", err)
	}

	// 6. QuickCheck & concurrent Close
	qc, err := store.QuickCheck(ctx)
	if err != nil || qc != "ok" {
		t.Fatalf("QuickCheck failed: qc=%q err=%v", qc, err)
	}
	var closeWG sync.WaitGroup
	closeErrs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		closeWG.Add(1)
		go func() {
			defer closeWG.Done()
			closeErrs <- store.Close()
		}()
	}
	closeWG.Wait()
	close(closeErrs)
	for cErr := range closeErrs {
		if cErr != nil {
			t.Fatalf("concurrent Close failed: %v", cErr)
		}
	}
}

func TestMigrateLegacyV2EntryAnnotationsWithoutSyncSeq(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "feedweir.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	legacySQL := `
		PRAGMA user_version = 2;
		CREATE TABLE users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'user',
			disabled INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE entry_annotations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			entry_id INTEGER NOT NULL,
			view_mode TEXT NOT NULL DEFAULT 'feed',
			quote_text TEXT NOT NULL,
			prefix_context TEXT NOT NULL DEFAULT '',
			suffix_context TEXT NOT NULL DEFAULT '',
			color TEXT NOT NULL DEFAULT 'yellow',
			note TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
	`
	if _, err := rawDB.Exec(legacySQL); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy schema: %v", err)
	}
	_ = rawDB.Close()

	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open on legacy V2 db without entry_annotations.sync_seq failed: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	rows, err := store.DB.QueryContext(ctx, `PRAGMA table_info(entry_annotations)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info(entry_annotations): %v", err)
	}
	defer rows.Close()
	hasSyncSeq := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil && name == "sync_seq" {
			hasSyncSeq = true
		}
	}
	if !hasSyncSeq {
		t.Fatalf("expected entry_annotations.sync_seq column after migration")
	}

	var idxCount int
	if err := store.DB.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_entry_annotations_user_seq'`,
	).Scan(&idxCount); err != nil || idxCount != 1 {
		t.Fatalf("expected idx_entry_annotations_user_seq index to exist, got count=%d err=%v", idxCount, err)
	}
}

func TestContentlessFTSMigrationAndOperations(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "feedweir.db")

	// Bootstrap a real v2 database first, then replace entries_fts with a legacy content-bearing table.
	initStore, err := Open(dir)
	if err != nil {
		t.Fatalf("bootstrap store: %v", err)
	}
	seedTestUser(t, initStore)
	if _, err := initStore.DB.Exec(`INSERT INTO feeds(id, user_id, title, feed_url) VALUES (1, 1, 'Feed', 'https://example.com/rss')`); err != nil {
		_ = initStore.Close()
		t.Fatalf("seed feed: %v", err)
	}
	if _, err := initStore.DB.Exec(`INSERT INTO entries(id, user_id, feed_id, guid, title, summary, content_html) VALUES (1, 1, 1, 'g1', 'Legacy Entry', 'Legacy Summary', '<p>LegacyBodyToken</p>')`); err != nil {
		_ = initStore.Close()
		t.Fatalf("seed entry: %v", err)
	}
	if err := initStore.Close(); err != nil {
		t.Fatalf("close bootstrap store: %v", err)
	}

	rawDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=auto_vacuum(INCREMENTAL)")
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	legacySQL := `
		DELETE FROM schema_migrations WHERE version = 1;
		DROP TABLE entries_fts;
		CREATE VIRTUAL TABLE entries_fts USING fts5(title, summary, content_text, fulltext_text);
		INSERT INTO entries_fts(rowid, title, summary, content_text, fulltext_text) VALUES (1, 'Legacy Entry', 'Legacy Summary', 'LegacyBodyToken', 'LegacyFulltextToken');
		INSERT INTO entries_fts(rowid, title, summary, content_text, fulltext_text) VALUES (9999, 'Orphan Entry', 'Orphan Summary', 'OrphanOnlyToken', '');
	`
	if _, err := rawDB.Exec(legacySQL); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy fts db: %v", err)
	}
	// Seed substantial padding in legacy FTS rows to verify size reduction after migration.
	pad := strings.Repeat("ContentlessShrinkMetricWord ", 400)
	for i := 2; i <= 40; i++ {
		if _, err := rawDB.Exec(
			`INSERT INTO entries(id, user_id, feed_id, guid, title, summary, content_html) VALUES (?, 1, 1, ?, ?, ?, ?)`,
			i, fmt.Sprintf("g-%d", i), fmt.Sprintf("Entry %d", i), "sum", "<p>"+pad+"</p>",
		); err != nil {
			_ = rawDB.Close()
			t.Fatalf("insert pad entry %d: %v", i, err)
		}
		if _, err := rawDB.Exec(
			`INSERT INTO entries_fts(rowid, title, summary, content_text, fulltext_text) VALUES (?, ?, ?, ?, ?)`,
			i, fmt.Sprintf("Entry %d", i), "sum", pad, pad,
		); err != nil {
			_ = rawDB.Close()
			t.Fatalf("insert pad fts %d: %v", i, err)
		}
	}
	_, _ = rawDB.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	_ = rawDB.Close()

	beforeInfo, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("stat db before migration: %v", err)
	}

	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open migrating legacy FTS: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	var ftsDDL string
	if err := store.DB.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='entries_fts'`).Scan(&ftsDDL); err != nil {
		t.Fatalf("query entries_fts ddl: %v", err)
	}
	if !strings.Contains(strings.ToLower(ftsDDL), "contentless_delete=1") {
		t.Fatalf("expected contentless_delete=1 in entries_fts DDL, got: %s", ftsDDL)
	}
	var contentShadowCount int
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='entries_fts_content'`).Scan(&contentShadowCount); err != nil {
		t.Fatalf("check entries_fts_content shadow table: %v", err)
	}
	if contentShadowCount != 0 {
		t.Fatalf("expected entries_fts_content shadow table removed, got %d", contentShadowCount)
	}

	var hits int
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'LegacyFulltextToken'`).Scan(&hits); err != nil || hits != 1 {
		t.Fatalf("expected migrated entry searchable, got hits=%d err=%v", hits, err)
	}
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'OrphanOnlyToken'`).Scan(&hits); err != nil || hits != 0 {
		t.Fatalf("expected orphan dropped during migration, got hits=%d err=%v", hits, err)
	}

	// Update and delete work under contentless_delete=1.
	if err := store.SyncEntryFTS(ctx, 1, "Updated Entry", "Updated Summary", "UpdatedContentToken", "UpdatedFullToken"); err != nil {
		t.Fatalf("SyncEntryFTS update failed: %v", err)
	}
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'LegacyFulltextToken'`).Scan(&hits); err != nil || hits != 0 {
		t.Fatalf("expected old token gone after update, got hits=%d err=%v", hits, err)
	}
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'UpdatedFullToken'`).Scan(&hits); err != nil || hits != 1 {
		t.Fatalf("expected new token searchable after update, got hits=%d err=%v", hits, err)
	}

	// Delete entry 1 from FTS, inject an orphan row, and verify RepairFTSIndex handles both.
	if _, err := store.DB.ExecContext(ctx, `DELETE FROM entries_fts WHERE rowid = 1`); err != nil {
		t.Fatalf("delete fts rowid 1: %v", err)
	}
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO entries_fts(rowid, title, summary, content_text, fulltext_text) VALUES (88888, 'Orphan2', '', 'Orphan2Token', '')`); err != nil {
		t.Fatalf("insert orphan fts row: %v", err)
	}
	repaired, orphans, err := store.RepairFTSIndex(ctx, func(raw string) string {
		return strings.ReplaceAll(strings.ReplaceAll(raw, "<p>", ""), "</p>", "")
	})
	if err != nil || repaired != 1 || orphans != 1 {
		t.Fatalf("expected RepairFTSIndex repaired=1 orphans=1, got repaired=%d orphans=%d err=%v", repaired, orphans, err)
	}
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'LegacyBodyToken'`).Scan(&hits); err != nil || hits != 1 {
		t.Fatalf("expected repaired row searchable, got hits=%d err=%v", hits, err)
	}
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'Orphan2Token'`).Scan(&hits); err != nil || hits != 0 {
		t.Fatalf("expected repaired orphan removed, got hits=%d err=%v", hits, err)
	}

	if qc, err := store.QuickCheck(ctx); err != nil || !strings.EqualFold(strings.TrimSpace(qc), "ok") {
		t.Fatalf("expected quick_check ok, got qc=%q err=%v", qc, err)
	}
	if err := store.IncrementalVacuum(ctx, 200); err != nil {
		t.Fatalf("IncrementalVacuum failed: %v", err)
	}
	snapPath := filepath.Join(t.TempDir(), "snap.db")
	if err := store.ExportSnapshotTo(ctx, snapPath); err != nil {
		t.Fatalf("ExportSnapshotTo (VACUUM INTO) failed: %v", err)
	}

	afterInfo, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("stat db after migration: %v", err)
	}
	snapInfo, err := os.Stat(snapPath)
	if err != nil {
		t.Fatalf("stat snapshot: %v", err)
	}
	t.Logf("contentless FTS5 migration size: before=%d after=%d snap=%d", beforeInfo.Size(), afterInfo.Size(), snapInfo.Size())
	if afterInfo.Size() >= beforeInfo.Size() {
		t.Fatalf("expected db size to shrink after contentless FTS5 migration, before=%d after=%d", beforeInfo.Size(), afterInfo.Size())
	}
}

func TestShowFailedFeedBadgeSetting(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	res, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('badge_user', 'hash', 'user')`)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	userID, _ := res.LastInsertId()

	eff, err := store.GetEffectiveSettings(ctx, userID, false)
	if err != nil {
		t.Fatalf("GetEffectiveSettings default: %v", err)
	}
	if eff["show_failed_feed_badge"] != "true" {
		t.Fatalf("expected default show_failed_feed_badge=true, got %q", eff["show_failed_feed_badge"])
	}

	if err := store.UpdateSettingsForUser(ctx, userID, false, map[string]string{
		"show_failed_feed_badge": "false",
	}); err != nil {
		t.Fatalf("UpdateSettingsForUser false: %v", err)
	}
	eff, err = store.GetEffectiveSettings(ctx, userID, false)
	if err != nil {
		t.Fatalf("GetEffectiveSettings after update: %v", err)
	}
	if eff["show_failed_feed_badge"] != "false" {
		t.Fatalf("expected updated show_failed_feed_badge=false, got %q", eff["show_failed_feed_badge"])
	}

	err = store.UpdateSettingsForUser(ctx, userID, false, map[string]string{
		"show_failed_feed_badge": "maybe",
	})
	if err == nil {
		t.Fatalf("expected invalid boolean error for show_failed_feed_badge=maybe")
	}
}

func TestReaderTocAndAnnotationModeSettings(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	res, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('reader_mode_user', 'hash', 'user')`)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	userID, _ := res.LastInsertId()

	eff, err := store.GetEffectiveSettings(ctx, userID, false)
	if err != nil {
		t.Fatalf("GetEffectiveSettings default: %v", err)
	}
	if eff["annotation_mark_style"] != "underline" || eff["annotation_display_mode"] != "popup" || eff["annotation_margin_notes"] != "false" || eff["reader_toc_enabled"] != "true" || eff["hide_toolbar_on_scroll"] != "false" || eff["reader_side_panel_tab"] != "" {
		t.Fatalf("unexpected defaults: style=%q mode=%q margin=%q toc=%q hideToolbar=%q sideTab=%q", eff["annotation_mark_style"], eff["annotation_display_mode"], eff["annotation_margin_notes"], eff["reader_toc_enabled"], eff["hide_toolbar_on_scroll"], eff["reader_side_panel_tab"])
	}

	if err := store.UpdateSettingsForUser(ctx, userID, false, map[string]string{
		"annotation_mark_style":   "wavy",
		"annotation_display_mode": "sidebar",
		"reader_toc_enabled":      "false",
		"hide_toolbar_on_scroll":  "true",
		"reader_side_panel_tab":   "toc",
	}); err != nil {
		t.Fatalf("UpdateSettingsForUser valid: %v", err)
	}
	eff, err = store.GetEffectiveSettings(ctx, userID, false)
	if err != nil {
		t.Fatalf("GetEffectiveSettings updated: %v", err)
	}
	if eff["annotation_mark_style"] != "wavy" || eff["annotation_display_mode"] != "sidebar" || eff["annotation_margin_notes"] != "true" || eff["reader_toc_enabled"] != "false" || eff["hide_toolbar_on_scroll"] != "true" || eff["reader_side_panel_tab"] != "toc" {
		t.Fatalf("unexpected updated settings: style=%q mode=%q margin=%q toc=%q hideToolbar=%q sideTab=%q", eff["annotation_mark_style"], eff["annotation_display_mode"], eff["annotation_margin_notes"], eff["reader_toc_enabled"], eff["hide_toolbar_on_scroll"], eff["reader_side_panel_tab"])
	}

	// Legacy HarmonyOS client toggling annotation_margin_notes should mirror annotation_display_mode.
	if err := store.UpdateSettingsForUser(ctx, userID, false, map[string]string{
		"annotation_margin_notes": "false",
	}); err != nil {
		t.Fatalf("UpdateSettingsForUser legacy margin false: %v", err)
	}
	eff, err = store.GetEffectiveSettings(ctx, userID, false)
	if err != nil {
		t.Fatalf("GetEffectiveSettings after legacy margin false: %v", err)
	}
	if eff["annotation_display_mode"] != "popup" || eff["annotation_margin_notes"] != "false" {
		t.Fatalf("expected mirrored popup/false, got mode=%q margin=%q", eff["annotation_display_mode"], eff["annotation_margin_notes"])
	}

	if err := store.UpdateSettingsForUser(ctx, userID, false, map[string]string{
		"annotation_margin_notes": "true",
	}); err != nil {
		t.Fatalf("UpdateSettingsForUser legacy margin true: %v", err)
	}
	eff, err = store.GetEffectiveSettings(ctx, userID, false)
	if err != nil {
		t.Fatalf("GetEffectiveSettings after legacy margin true: %v", err)
	}
	if eff["annotation_display_mode"] != "sidebar" || eff["annotation_margin_notes"] != "true" {
		t.Fatalf("expected mirrored sidebar/true, got mode=%q margin=%q", eff["annotation_display_mode"], eff["annotation_margin_notes"])
	}

	// Web/Desktop updating only annotation_display_mode should mirror annotation_margin_notes.
	if err := store.UpdateSettingsForUser(ctx, userID, false, map[string]string{
		"annotation_display_mode": "popup",
	}); err != nil {
		t.Fatalf("UpdateSettingsForUser display mode popup: %v", err)
	}
	eff, err = store.GetEffectiveSettings(ctx, userID, false)
	if err != nil {
		t.Fatalf("GetEffectiveSettings after display mode popup: %v", err)
	}
	if eff["annotation_display_mode"] != "popup" || eff["annotation_margin_notes"] != "false" {
		t.Fatalf("expected mirrored popup/false from display mode, got mode=%q margin=%q", eff["annotation_display_mode"], eff["annotation_margin_notes"])
	}

	for _, invalid := range []map[string]string{
		{"annotation_mark_style": "dotted"},
		{"annotation_display_mode": "inline"},
		{"reader_toc_enabled": "yes"},
		{"hide_toolbar_on_scroll": "always"},
		{"reader_side_panel_tab": "notes"},
	} {
		if err := store.UpdateSettingsForUser(ctx, userID, false, invalid); err == nil {
			t.Fatalf("expected invalid setting error for %+v", invalid)
		}
	}
}

func TestLastWorkspaceStateScopesAndLegacyAnnotationNormalization(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	res, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('ws_user', 'hash', 'user')`)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	userID, _ := res.LastInsertId()

	// pinned & archived must be accepted in last_workspace_state.
	for _, scope := range []string{"pinned", "archived", "all", "read_later", "annotations"} {
		payload := fmt.Sprintf(`{"scope":%q,"target_id":0,"entry_id":12,"updated_at":1700000000000}`, scope)
		if err := store.UpdateSettingsForUser(ctx, userID, false, map[string]string{
			"last_workspace_state": payload,
		}); err != nil {
			t.Fatalf("expected scope %q accepted in last_workspace_state, got %v", scope, err)
		}
	}
	if err := store.UpdateSettingsForUser(ctx, userID, false, map[string]string{
		"last_workspace_state": `{"scope":"unknown_scope","target_id":0,"entry_id":0}`,
	}); !errors.Is(err, ErrInvalidSetting) {
		t.Fatalf("expected ErrInvalidSetting for unknown scope, got %v", err)
	}

	// Legacy single-key row: only annotation_margin_notes='true' in DB must normalize annotation_display_mode='sidebar'.
	if _, err := store.DB.ExecContext(ctx, `DELETE FROM user_settings WHERE user_id = ? AND key IN ('annotation_display_mode', 'annotation_margin_notes')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO user_settings(user_id, key, value) VALUES (?, 'annotation_margin_notes', 'true')`, userID); err != nil {
		t.Fatal(err)
	}
	sMap, err := store.GetUserSettings(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if sMap["annotation_display_mode"] != "sidebar" || sMap["annotation_margin_notes"] != "true" {
		t.Fatalf("expected legacy margin_notes=true to derive display_mode=sidebar, got mode=%q margin=%q", sMap["annotation_display_mode"], sMap["annotation_margin_notes"])
	}

	// Single-key row: only annotation_display_mode='sidebar' in DB must normalize annotation_margin_notes='true'.
	if _, err := store.DB.ExecContext(ctx, `DELETE FROM user_settings WHERE user_id = ? AND key IN ('annotation_display_mode', 'annotation_margin_notes')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO user_settings(user_id, key, value) VALUES (?, 'annotation_display_mode', 'sidebar')`, userID); err != nil {
		t.Fatal(err)
	}
	sMap, err = store.GetUserSettings(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if sMap["annotation_display_mode"] != "sidebar" || sMap["annotation_margin_notes"] != "true" {
		t.Fatalf("expected display_mode=sidebar to derive margin_notes=true, got mode=%q margin=%q", sMap["annotation_display_mode"], sMap["annotation_margin_notes"])
	}
}

func TestListEntriesMatchSnippetExtraction(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	res, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('snip_user', 'hash', 'user')`)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	userID, _ := res.LastInsertId()
	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'SnipFeed', 'https://snip.example.com/rss')`, userID)
	if err != nil {
		t.Fatalf("insert feed: %v", err)
	}
	feedID, _ := fRes.LastInsertId()

	longLead := strings.Repeat("这是一段用于占位的前导背景文字。", 6)
	bodyHTML := `<p>` + longLead + `这里藏着核心关键词量子纠错码的具体工程实践细节，随后还有更多分析内容。</p>`
	eRes, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, summary, content_html, published_at)
		VALUES (?, ?, 'snip-1', '工程架构周报', '本期概览涵盖系统演进与性能优化。', ?, CURRENT_TIMESTAMP)
	`, userID, feedID, bodyHTML)
	if err != nil {
		t.Fatalf("insert entry: %v", err)
	}
	eID, _ := eRes.LastInsertId()
	if err := store.SyncEntryFTS(ctx, eID, "工程架构周报", "本期概览涵盖系统演进与性能优化。", longLead+"这里藏着核心关键词量子纠错码的具体工程实践细节，随后还有更多分析内容。", ""); err != nil {
		t.Fatalf("sync fts: %v", err)
	}

	// Body-only match with omit_content=true must populate MatchSnippet with surrounding context.
	gotBody, total, err := store.ListEntries(ctx, EntryFilter{
		UserID:      userID,
		Scope:       "all",
		OmitContent: true,
		Query:       "量子纠错码",
		Limit:       20,
	})
	if err != nil || total != 1 || len(gotBody) != 1 {
		t.Fatalf("expected 1 body match, got total=%d len=%d err=%v", total, len(gotBody), err)
	}
	if !strings.Contains(gotBody[0].MatchSnippet, "量子纠错码") || !strings.HasPrefix(gotBody[0].MatchSnippet, "…") {
		t.Fatalf("expected ellipsis-trimmed match_snippet containing keyword, got %q", gotBody[0].MatchSnippet)
	}

	// Summary match must leave MatchSnippet empty so UI highlights summary directly without duplication.
	gotSummary, _, err := store.ListEntries(ctx, EntryFilter{
		UserID:      userID,
		Scope:       "all",
		OmitContent: true,
		Query:       "性能优化",
		Limit:       20,
	})
	if err != nil || len(gotSummary) != 1 {
		t.Fatalf("expected 1 summary match, got len=%d err=%v", len(gotSummary), err)
	}
	if gotSummary[0].MatchSnippet != "" {
		t.Fatalf("expected empty match_snippet when summary matches, got %q", gotSummary[0].MatchSnippet)
	}

	// Listing without query must not populate MatchSnippet.
	gotAll, _, err := store.ListEntries(ctx, EntryFilter{
		UserID:      userID,
		Scope:       "all",
		OmitContent: true,
		Limit:       20,
	})
	if err != nil || len(gotAll) != 1 || gotAll[0].MatchSnippet != "" {
		t.Fatalf("expected empty match_snippet without query, got %+v err=%v", gotAll, err)
	}
}

func TestCJKMultiKeywordSearchAndNoHTMLNoise(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	uRes, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('reader', 'h', 'admin')`)
	if err != nil {
		t.Fatal(err)
	}
	userID, _ := uRes.LastInsertId()
	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'TechFeed', 'https://tech.example.com/rss')`, userID)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	rawHTML := `<div class="hero-banner"><p>最新人工智能与芯片架构演进，聚焦 GPU 算力。</p><a href="https://example.com/api/v1">查看原文</a></div>`
	eRes, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, summary, content_html, published_at)
		VALUES (?, ?, 'cjk-1', '行业速递', '本周观察', ?, CURRENT_TIMESTAMP)
	`, userID, feedID, rawHTML)
	if err != nil {
		t.Fatal(err)
	}
	entryID, _ := eRes.LastInsertId()
	if err := store.SyncEntryFTS(ctx, entryID, "行业速递", "本周观察", "最新人工智能与芯片架构演进，聚焦 GPU 算力。查看原文", ""); err != nil {
		t.Fatal(err)
	}

	// Multi-keyword CJK without literal space between them must match.
	if _, total, err := store.ListEntries(ctx, EntryFilter{UserID: userID, Scope: "all", Query: "人工智能 芯片"}); err != nil || total != 1 {
		t.Fatalf("expected CJK multi-keyword match total=1, got total=%d err=%v", total, err)
	}
	// Mixed CJK + ASCII must match.
	if _, total, err := store.ListEntries(ctx, EntryFilter{UserID: userID, Scope: "all", Query: "人工智能 GPU"}); err != nil || total != 1 {
		t.Fatalf("expected mixed CJK+ASCII match total=1, got total=%d err=%v", total, err)
	}
	// HTML markup / attribute / URL tokens absent from visible text must NOT match.
	for _, noise := range []string{"div", "class", "href", "hero-banner", "api"} {
		if _, total, err := store.ListEntries(ctx, EntryFilter{UserID: userID, Scope: "all", Query: noise}); err != nil || total != 0 {
			t.Fatalf("expected HTML noise token %q to return 0 results, got total=%d err=%v", noise, total, err)
		}
	}
	// Queries with >5 tokens must enforce the 6th token instead of silently dropping it.
	if _, total, err := store.ListEntries(ctx, EntryFilter{UserID: userID, Scope: "all", Query: "最新 人工 智能 芯片 架构 算力"}); err != nil || total != 1 {
		t.Fatalf("expected 6-token matching query total=1, got total=%d err=%v", total, err)
	}
	if _, total, err := store.ListEntries(ctx, EntryFilter{UserID: userID, Scope: "all", Query: "最新 人工 智能 芯片 架构 不存在词"}); err != nil || total != 0 {
		t.Fatalf("expected 6-token query with mismatching 6th token total=0, got total=%d err=%v", total, err)
	}
}

func TestCheckpointExistingWALBusyAndClean(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "waltest.db")
	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(dbPath),
		RawQuery: "_pragma=journal_mode(WAL)&_pragma=busy_timeout(200)",
	}
	writerDB, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer writerDB.Close()
	if _, err := writerDB.ExecContext(ctx, `CREATE TABLE items(id INTEGER PRIMARY KEY, val TEXT); INSERT INTO items(val) VALUES ('a');`); err != nil {
		t.Fatal(err)
	}

	// An open read transaction holding a WAL snapshot blocks TRUNCATE checkpointing (busy == 1).
	readerDB, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer readerDB.Close()
	readTx, err := readerDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	var cnt int
	if err := readTx.QueryRowContext(ctx, `SELECT COUNT(*) FROM items`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if _, err := writerDB.ExecContext(ctx, `INSERT INTO items(val) VALUES ('b')`); err != nil {
		t.Fatal(err)
	}
	if checkpointExistingWAL(dbPath) {
		t.Fatalf("expected checkpointExistingWAL to return false when a reader holds a WAL snapshot")
	}

	_ = readTx.Rollback()
	if !checkpointExistingWAL(dbPath) {
		t.Fatalf("expected checkpointExistingWAL to return true once WAL readers are closed")
	}
}

func TestDeleteFeedPreservingProtectedBumpsAnnotationSyncSeq(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	seedTestUser(t, store)

	fRes, err := store.DB.ExecContext(ctx, `
		INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'Annotated Feed', 'https://example.com/rss')
	`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	eRes, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, summary, content_html, published_at)
		VALUES (1, ?, 'ann-entry-1', 'Keep Me', 'sum', '<p>hello world</p>', CURRENT_TIMESTAMP)
	`, feedID)
	if err != nil {
		t.Fatal(err)
	}
	entryID, _ := eRes.LastInsertId()

	aRes, err := store.DB.ExecContext(ctx, `
		INSERT INTO entry_annotations(user_id, entry_id, view_mode, quote_text, color, note, sync_seq)
		VALUES (1, ?, 'feed', 'hello world', 'yellow', 'important', 1)
	`, entryID)
	if err != nil {
		t.Fatal(err)
	}
	annID, _ := aRes.LastInsertId()

	if err := store.DeleteFeedPreservingProtected(ctx, 1, feedID); err != nil {
		t.Fatalf("DeleteFeedPreservingProtected failed: %v", err)
	}

	var gotFeedID sql.NullInt64
	var gotSnapshot string
	if err := store.DB.QueryRowContext(ctx, `SELECT feed_id, feed_title_snapshot FROM entries WHERE id = ?`, entryID).Scan(&gotFeedID, &gotSnapshot); err != nil {
		t.Fatalf("expected protected entry preserved: %v", err)
	}
	if gotFeedID.Valid || gotSnapshot != "Annotated Feed" {
		t.Fatalf("unexpected preserved entry state: feed_id=%v snapshot=%q", gotFeedID, gotSnapshot)
	}

	var gotAnnSeq int64
	if err := store.DB.QueryRowContext(ctx, `SELECT sync_seq FROM entry_annotations WHERE id = ?`, annID).Scan(&gotAnnSeq); err != nil {
		t.Fatal(err)
	}
	if gotAnnSeq <= 1 {
		t.Fatalf("expected annotation sync_seq bumped > 1, got %d", gotAnnSeq)
	}
}

func TestAssetGCUnpinEpochPreventsPostCommitDeletion(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	seedTestUser(t, store)

	fRes, err := store.DB.ExecContext(ctx, `
		INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'MediaFeed', 'https://example.com/media')
	`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	rel := BuildFeedAssetDir(feedID, "MediaFeed") + "/" + strings.Repeat("b", 64) + ".png"
	fullPath := filepath.Join(store.AssetsDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte("PNG"), 0o644); err != nil {
		t.Fatal(err)
	}

	epochBefore := store.inFlightUnpinEpoch.Load()
	unpin := store.PinAssetInFlight(rel)
	// Commit a DB reference while pinned, then release the pin so epoch advances.
	if _, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_media_archived)
		VALUES (1, ?, 'gc-epoch-1', 'Pinned', ?, 1)
	`, feedID, `<img src="/api/media/asset/`+rel+`">`); err != nil {
		t.Fatal(err)
	}
	unpin()

	if store.inFlightUnpinEpoch.Load() <= epochBefore {
		t.Fatalf("expected inFlightUnpinEpoch to advance after unpin")
	}
	if !store.isAssetReferencedDB(ctx, "/api/media/asset/"+rel) {
		t.Fatalf("expected asset detected as referenced in DB")
	}
	if removed, _, err := store.SweepOrphanAssets(ctx, 0); err != nil || removed != 0 {
		t.Fatalf("expected SweepOrphanAssets to keep committed asset, removed=%d err=%v", removed, err)
	}
	if removed := store.CleanupUnreferencedAssets(ctx, []string{rel}); removed != 0 {
		t.Fatalf("expected CleanupUnreferencedAssets to keep committed asset, removed=%d", removed)
	}
	if _, err := os.Stat(fullPath); err != nil {
		t.Fatalf("expected asset file to remain on disk: %v", err)
	}
}
