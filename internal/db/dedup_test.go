package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestCanonicalEntryDedupHash(t *testing.T) {
	// Equivalent URLs across scheme, default ports, trailing slash, fragment, tracking params, and param order.
	h1 := CanonicalEntryDedupHash("http://Example.COM:80/post/?b=2&a=1&utm_source=hn#top")
	h2 := CanonicalEntryDedupHash("https://example.com:443/post?a=1&fbclid=xyz&b=2#sec2")
	if h1 == "" || h1 != h2 {
		t.Fatalf("expected identical non-empty hash, got h1=%q h2=%q", h1, h2)
	}
	if len(h1) != 64 {
		t.Fatalf("expected 64-char sha256 hex digest, got %d (%q)", len(h1), h1)
	}

	// Single-param percent encoding (%20 vs +) must normalize identically.
	q1 := CanonicalEntryDedupHash("https://example.com/search?q=a%20b")
	q2 := CanonicalEntryDedupHash("https://example.com/search?q=a+b&utm_medium=rss")
	if q1 == "" || q1 != q2 {
		t.Fatalf("expected single-param query encoding equivalence, got %q vs %q", q1, q2)
	}

	// Bare homepages, SPA hash-only routes, invalid URLs, and oversized URLs (>8192 bytes) must return "".
	for _, raw := range []string{
		"",
		"   ",
		"https://example.com/",
		"https://example.com?utm_source=hn",
		"https://example.com/#/post-1",
		"https://example.com/#/post-2",
		"javascript:alert(1)",
		"https://user:pass@example.com/post",
		"https://example.com/" + strings.Repeat("a", maxDedupURLBytes+1),
	} {
		if got := CanonicalEntryDedupHash(raw); got != "" {
			t.Fatalf("expected empty hash for %q (len=%d), got %q", raw[:min(len(raw), 60)], len(raw), got)
		}
	}

	// D1=A: preserve leading www. distinction.
	hApex := CanonicalEntryDedupHash("https://example.com/article")
	hWWW := CanonicalEntryDedupHash("https://www.example.com/article")
	if hApex == hWWW {
		t.Fatalf("expected www. and apex URLs to remain distinct under D1=A")
	}

	// Case-sensitive path and semantic query parameters must remain distinct.
	hUpper := CanonicalEntryDedupHash("https://github.com/org/repo/blob/Main/README.md")
	hLower := CanonicalEntryDedupHash("https://github.com/org/repo/blob/main/README.md")
	if hUpper == hLower {
		t.Fatalf("expected case-sensitive paths to produce distinct hashes")
	}
	for _, pair := range [][2]string{
		{"https://news.ycombinator.com/item?id=1", "https://news.ycombinator.com/item?id=2"},
		{"https://example.com/archive?from=2026-01-01", "https://example.com/archive?from=2026-01-02"},
		{"https://example.com/list?page=1", "https://example.com/list?page=2"},
	} {
		if CanonicalEntryDedupHash(pair[0]) == CanonicalEntryDedupHash(pair[1]) {
			t.Fatalf("expected semantic query params to remain distinct: %v", pair)
		}
	}
}

func TestCrossFeedDedupSettingAndSchema(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'alice', 'h', 'admin'), (2, 'bob', 'h', 'user')`); err != nil {
		t.Fatal(err)
	}

	// Default value is "false", strictly scoped per user.
	if got := store.GetUserSetting(ctx, 1, "cross_feed_dedup_enabled"); got != "false" {
		t.Fatalf("expected default false, got %q", got)
	}
	if err := store.UpdateSettingsForUser(ctx, 1, false, map[string]string{"cross_feed_dedup_enabled": "true"}); err != nil {
		t.Fatalf("expected valid true accepted: %v", err)
	}
	if got := store.GetUserSetting(ctx, 1, "cross_feed_dedup_enabled"); got != "true" {
		t.Fatalf("expected alice true, got %q", got)
	}
	if got := store.GetUserSetting(ctx, 2, "cross_feed_dedup_enabled"); got != "false" {
		t.Fatalf("expected bob isolated at false, got %q", got)
	}
	if err := store.UpdateSettingsForUser(ctx, 1, false, map[string]string{"cross_feed_dedup_enabled": "yes"}); !errors.Is(err, ErrInvalidSetting) {
		t.Fatalf("expected ErrInvalidSetting for 'yes', got %v", err)
	}

	// Fresh DB must have canonical_url_hash column and partial index.
	assertDedupSchema := func(s *Store) {
		t.Helper()
		var idxCount int
		if err := s.DB.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM sqlite_master
			WHERE type = 'index' AND name = 'idx_entries_user_canon_url_hash'
		`).Scan(&idxCount); err != nil || idxCount != 1 {
			t.Fatalf("expected idx_entries_user_canon_url_hash present, count=%d err=%v", idxCount, err)
		}
		var colName string
		if err := s.DB.QueryRowContext(ctx, `
			SELECT name FROM pragma_table_info('entries') WHERE name = 'canonical_url_hash'
		`).Scan(&colName); err != nil || colName != "canonical_url_hash" {
			t.Fatalf("expected canonical_url_hash column present, got %q err=%v", colName, err)
		}
	}
	assertDedupSchema(store)

	// Entry JSON must not expose canonical_url_hash.
	raw, err := json.Marshal(Entry{ID: 1, Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "canonical_url_hash") {
		t.Fatalf("db.Entry JSON must not expose canonical_url_hash: %s", string(raw))
	}

	// Legacy v1 DB upgraded via Open must also obtain canonical_url_hash & partial index without failing on missing user_id.
	legacyDir := t.TempDir()
	legacyPath := filepath.Join(legacyDir, "feedweir.db")
	rawDB, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rawDB.Exec(`
		CREATE TABLE users (id INTEGER PRIMARY KEY CHECK (id = 1), username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE sessions (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, token_hash TEXT NOT NULL UNIQUE, expires_at DATETIME NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE folders (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, sort_order INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE feeds (id INTEGER PRIMARY KEY AUTOINCREMENT, folder_id INTEGER, title TEXT NOT NULL, feed_url TEXT NOT NULL UNIQUE, site_url TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', icon_url TEXT NOT NULL DEFAULT '', etag TEXT NOT NULL DEFAULT '', last_modified TEXT NOT NULL DEFAULT '', auto_fulltext INTEGER NOT NULL DEFAULT 0, use_proxy INTEGER NOT NULL DEFAULT 0, refresh_interval_min INTEGER NOT NULL DEFAULT 30, last_fetched_at DATETIME, last_error TEXT NOT NULL DEFAULT '', error_count INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE entries (id INTEGER PRIMARY KEY AUTOINCREMENT, feed_id INTEGER REFERENCES feeds(id) ON DELETE SET NULL, guid TEXT NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '', summary TEXT NOT NULL DEFAULT '', content_html TEXT NOT NULL DEFAULT '', fulltext_html TEXT NOT NULL DEFAULT '', has_fulltext INTEGER NOT NULL DEFAULT 0, thumbnail_url TEXT NOT NULL DEFAULT '', enclosure_url TEXT NOT NULL DEFAULT '', enclosure_type TEXT NOT NULL DEFAULT '', enclosure_length INTEGER NOT NULL DEFAULT 0, published_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, is_read INTEGER NOT NULL DEFAULT 0, is_read_later INTEGER NOT NULL DEFAULT 0, is_media_archived INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(feed_id, guid));
		CREATE TABLE tags (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, color TEXT NOT NULL DEFAULT '#3b82f6', created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE entry_tags (entry_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (entry_id, tag_id));
		CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE backups (id INTEGER PRIMARY KEY AUTOINCREMENT, filename TEXT NOT NULL UNIQUE, size_bytes INTEGER NOT NULL, trigger_type TEXT NOT NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		PRAGMA user_version = 1;
	`)
	rawDB.Close()
	if err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(legacyDir)
	if err != nil {
		t.Fatalf("v1->v2 upgrade failed: %v", err)
	}
	defer upgraded.Close()
	assertDedupSchema(upgraded)
}
