package db

import (
	"context"
	"testing"
	"time"
)

func TestSiYuanConfigAndProtectedQueueIsolation(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'h', 'admin'), ('bob', 'h', 'user')`); err != nil {
		t.Fatal(err)
	}
	var aliceID, bobID int64
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'alice'`).Scan(&aliceID)
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'bob'`).Scan(&bobID)

	// Default config when not saved yet.
	defCfg, err := store.GetSiYuanConfig(ctx, aliceID)
	if err != nil {
		t.Fatal(err)
	}
	if defCfg.Enabled || defCfg.PathPrefix != "/FeedWeir" || !defCfg.AutoOnReadLater {
		t.Fatalf("unexpected default siyuan config: %+v", defCfg)
	}

	if _, err := store.SaveSiYuanConfig(ctx, aliceID, SiYuanConfig{
		Enabled:            true,
		BaseURL:            "http://192.168.1.2:6806/",
		NotebookID:         "nb-alice",
		PathPrefix:         "/Notes/RSS",
		AutoOnReadLater:    true,
		AutoOnArchiveMedia: true,
		AutoOnAnnotation:   true,
		UploadAssets:       true,
	}); err != nil {
		t.Fatal(err)
	}
	saved, err := store.GetSiYuanConfig(ctx, aliceID)
	if err != nil || saved.BaseURL != "http://192.168.1.2:6806" || saved.NotebookID != "nb-alice" {
		t.Fatalf("unexpected saved siyuan config: %+v err=%v", saved, err)
	}
	bobCfg, _ := store.GetSiYuanConfig(ctx, bobID)
	if bobCfg.Enabled || bobCfg.BaseURL != "" {
		t.Fatalf("expected bob siyuan config isolated, got %+v", bobCfg)
	}

	// Seed protected & unprotected entries for Alice and Bob.
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'F', 'https://f.example.com/rss')`, aliceID)
	feedID, _ := fRes.LastInsertId()
	eProtRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, published_at, is_read_later) VALUES (?, ?, 'p1', 'Protected', ?, 1)`, aliceID, feedID, time.Now().UTC())
	protID, _ := eProtRes.LastInsertId()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, published_at, is_read_later) VALUES (?, ?, 'u1', 'Normal', ?, 0)`, aliceID, feedID, time.Now().UTC())
	eFailRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, published_at, is_media_pinned) VALUES (?, ?, 'f1', 'Failed', ?, 1)`, aliceID, feedID, time.Now().UTC())
	failID, _ := eFailRes.LastInsertId()
	_ = store.UpsertSiYuanSyncEntry(ctx, SiYuanSyncEntry{
		UserID:    aliceID,
		EntryID:   failID,
		LastError: "network timeout",
	})

	pending, err := store.ListUnsyncedProtectedEntryIDs(ctx, aliceID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 {
		t.Fatalf("expected 2 unsynced/failed protected entries, got %v", pending)
	}

	// Mark protID synced; verify stats and queue update.
	now := time.Now().UTC()
	_ = store.UpsertSiYuanSyncEntry(ctx, SiYuanSyncEntry{
		UserID:      aliceID,
		EntryID:     protID,
		SiYuanDocID: "doc-123",
		SiYuanPath:  "/Notes/RSS/2026-12/Protected",
		ContentHash: "abc",
		SyncedAt:    &now,
	})
	synced, failed, err := store.GetSiYuanStats(ctx, aliceID)
	if err != nil || synced != 1 || failed != 1 {
		t.Fatalf("expected synced=1 failed=1, got %d %d err=%v", synced, failed, err)
	}
	pendingBob, _ := store.ListUnsyncedProtectedEntryIDs(ctx, bobID, 10)
	if len(pendingBob) != 0 {
		t.Fatalf("expected 0 pending for bob, got %v", pendingBob)
	}

	// Adding an annotation newer than synced_at must re-queue protID for batch sync.
	later := now.Add(2 * time.Minute).Format("2006-01-02 15:04:05")
	if _, err := store.DB.ExecContext(ctx, `
		INSERT INTO entry_annotations(user_id, entry_id, view_mode, quote_text, note, created_at, updated_at)
		VALUES (?, ?, 'feed', 'quote', 'new note', ?, ?)
	`, aliceID, protID, later, later); err != nil {
		t.Fatal(err)
	}
	requeued, err := store.ListUnsyncedProtectedEntryIDs(ctx, aliceID, 10)
	if err != nil {
		t.Fatal(err)
	}
	foundProt := false
	for _, id := range requeued {
		if id == protID {
			foundProt = true
		}
	}
	if !foundProt {
		t.Fatalf("expected entry %d re-queued after newer annotation, got %v", protID, requeued)
	}
}
