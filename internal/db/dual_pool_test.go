package db

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

func TestDualPoolReadOnlyEnforcement(t *testing.T) {
	ctx := context.Background()

	store, err := OpenWithOptions(Options{
		DataDir:          t.TempDir(),
		ReadMaxOpenConns: 4,
	})
	if err != nil {
		t.Fatalf("OpenWithOptions dual pool failed: %v", err)
	}
	if store.WriteDB == nil || store.ReadDB == nil || store.WriteDB == store.ReadDB {
		_ = store.Close()
		t.Fatalf("expected distinct WriteDB and ReadDB pools")
	}
	if err := store.PingContext(ctx); err != nil {
		_ = store.Close()
		t.Fatalf("PingContext failed: %v", err)
	}
	if _, err := store.ReadDB.ExecContext(ctx, `CREATE TABLE should_fail (id INTEGER PRIMARY KEY)`); err == nil {
		_ = store.Close()
		t.Fatalf("expected ReadDB write attempt to fail under query_only/mode=ro")
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close dual pool failed: %v", err)
	}

	// Rollback toggle: DisableReadPool falls back cleanly to single connection.
	single, err := OpenWithOptions(Options{
		DataDir:         t.TempDir(),
		DisableReadPool: true,
	})
	if err != nil {
		t.Fatalf("OpenWithOptions single pool failed: %v", err)
	}
	defer single.Close()
	if single.ReadDB != nil {
		t.Fatalf("expected ReadDB == nil when DisableReadPool is true")
	}
	if single.readDB() != single.WriteDB {
		t.Fatalf("expected readDB() to fall back to WriteDB")
	}
	if _, err := single.GetStorageStats(ctx); err != nil {
		t.Fatalf("read failed on single-conn fallback: %v", err)
	}
}

func TestDualPoolConcurrentReadWriteAndBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := OpenWithOptions(Options{
		DataDir:          dir,
		CacheSizeMB:      8,
		ReadMaxOpenConns: 4,
	})
	if err != nil {
		t.Fatalf("OpenWithOptions failed: %v", err)
	}

	resUser, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'hash', 'admin')`)
	if err != nil {
		_ = store.Close()
		t.Fatalf("seed user: %v", err)
	}
	userID, _ := resUser.LastInsertId()
	resFeed, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'DualPoolFeed', 'https://dual.example/rss.xml')`, userID)
	if err != nil {
		_ = store.Close()
		t.Fatalf("seed feed: %v", err)
	}
	feedID, _ := resFeed.LastInsertId()

	const writeOps = 40
	var wg sync.WaitGroup
	errCh := make(chan error, 64)

	// Writer goroutine inserts entries, updates state, and marks read.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < writeOps; i++ {
			title := fmt.Sprintf("并发读写文章 SQLite WAL #%d", i)
			r, iErr := store.DB.ExecContext(ctx, `
				INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, summary, published_at, sync_seq)
				VALUES (?, ?, 'DualPoolFeed', ?, ?, '并发测试摘要', ?, ?)
			`, userID, feedID, fmt.Sprintf("dp-%d", i), title, time.Now().UTC(), int64(i+1))
			if iErr != nil {
				errCh <- fmt.Errorf("insert %d: %w", i, iErr)
				return
			}
			eid, _ := r.LastInsertId()
			isRead := i%2 == 0
			if uErr := store.UpdateEntryState(ctx, userID, eid, EntryStateUpdate{IsRead: &isRead}); uErr != nil {
				errCh <- fmt.Errorf("update %d: %w", i, uErr)
				return
			}
			if _, sErr := store.DB.ExecContext(ctx, `INSERT INTO entries_fts(rowid, title, summary, content_text, fulltext_text) VALUES (?, ?, '并发测试摘要', '并发测试摘要', '')`, eid, title); sErr != nil {
				errCh <- fmt.Errorf("fts %d: %w", i, sErr)
				return
			}
		}
	}()

	// Multiple concurrent readers exercising ListEntries, CJK FTS search, sync changes, counts, and stats.
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < writeOps; i++ {
				if _, _, lErr := store.ListEntries(ctx, EntryFilter{UserID: userID, Scope: "all", Limit: 20}); lErr != nil {
					errCh <- fmt.Errorf("reader %d list: %w", worker, lErr)
					return
				}
				if _, _, sErr := store.ListEntries(ctx, EntryFilter{UserID: userID, Scope: "all", Query: "并发", Limit: 10}); sErr != nil {
					errCh <- fmt.Errorf("reader %d search: %w", worker, sErr)
					return
				}
				if _, cErr := store.ListEntriesSince(ctx, userID, 0, 50, false); cErr != nil {
					errCh <- fmt.Errorf("reader %d sync: %w", worker, cErr)
					return
				}
				if _, _, fErr := store.ListFeedsWithCountsForUser(ctx, userID); fErr != nil {
					errCh <- fmt.Errorf("reader %d feeds: %w", worker, fErr)
					return
				}
				if _, stErr := store.GetStorageStats(ctx); stErr != nil {
					errCh <- fmt.Errorf("reader %d stats: %w", worker, stErr)
					return
				}
			}
		}(r)
	}

	// Concurrent hot backup on WriteDB.
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(15 * time.Millisecond)
		if _, bErr := store.CreateBackup(ctx, "test", 2); bErr != nil {
			errCh <- fmt.Errorf("backup: %w", bErr)
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		_ = store.Close()
		t.Fatalf("concurrent dual-pool error: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if info, err := os.Stat(store.DBPath + "-wal"); err == nil && info.Size() != 0 {
		t.Fatalf("expected WAL truncated to 0 bytes after Close(), got %d bytes", info.Size())
	}
}
