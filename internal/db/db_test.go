package db

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	}); err != nil {
		t.Fatalf("expected valid typography/start_page/retention settings accepted, got %v", err)
	}
	for _, badRet := range []map[string]string{
		{"retention_days": "2"},
		{"retention_days": "1"},
		{"unread_retention_days": "2"},
		{"retention_days": "-1"},
		{"archive_all_media": "maybe"},
	} {
		if err := store.UpdateSettingsForUser(ctx, 1, true, badRet); !errors.Is(err, ErrInvalidSetting) {
			t.Fatalf("expected ErrInvalidSetting for %+v, got %v", badRet, err)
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

	var cacheSize int
	_ = store.DB.QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&cacheSize)
	if cacheSize != -32*1024 {
		t.Fatalf("expected cache_size=-32768, got %d", cacheSize)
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
