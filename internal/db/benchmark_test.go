package db

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"
)

func benchEntryCount() int {
	if raw := os.Getenv("FEEDWEIR_BENCH_ENTRIES"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return 10000
}

func seedBenchmarkDB(b *testing.B, entryCount int) (*Store, int64, int64) {
	b.Helper()
	ctx := context.Background()
	store, err := Open(b.TempDir())
	if err != nil {
		b.Fatalf("open db: %v", err)
	}
	b.Cleanup(func() { _ = store.Close() })

	resUser, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('bench', 'hash', 'admin')`)
	if err != nil {
		b.Fatalf("seed user: %v", err)
	}
	userID, _ := resUser.LastInsertId()

	const feedCount = 200
	feedIDs := make([]int64, feedCount)
	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		b.Fatalf("begin tx: %v", err)
	}
	stmtFeed, err := tx.PrepareContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, ?, ?)`)
	if err != nil {
		b.Fatalf("prepare feed: %v", err)
	}
	for i := 0; i < feedCount; i++ {
		r, err := stmtFeed.ExecContext(ctx, userID, fmt.Sprintf("订阅源-%03d", i), fmt.Sprintf("https://bench.example.com/rss/%d.xml", i))
		if err != nil {
			b.Fatalf("insert feed %d: %v", i, err)
		}
		id, _ := r.LastInsertId()
		feedIDs[i] = id
	}
	_ = stmtFeed.Close()

	stmtEntry, err := tx.PrepareContext(ctx, `
		INSERT INTO entries(
			user_id, feed_id, feed_title_snapshot, guid, title, url, author,
			summary, content_html, published_at, is_read, is_read_later, sync_seq
		) VALUES (?, ?, ?, ?, ?, ?, 'Author', ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		b.Fatalf("prepare entry: %v", err)
	}
	stmtFTS, err := tx.PrepareContext(ctx, `
		INSERT INTO entries_fts(rowid, title, summary, content_text, fulltext_text)
		VALUES (?, ?, ?, ?, '')
	`)
	if err != nil {
		b.Fatalf("prepare fts: %v", err)
	}

	now := time.Now().UTC()
	for i := 0; i < entryCount; i++ {
		fid := feedIDs[i%feedCount]
		title := fmt.Sprintf("深度解析 SQLite WAL 性能优化与自托管实践 #%d", i)
		if i%3 == 0 {
			title = fmt.Sprintf("FeedWeir 架构演进与 Go 并发模式 #%d", i)
		}
		summary := "探讨单容器自托管 RSS 阅读器的高吞吐分诊与低内存调优方案"
		content := "<p>" + summary + "，覆盖 WAL 模式、索引优化、FTS5 中文检索与增量同步游标。</p>"
		pub := now.Add(-time.Duration(i) * time.Minute).Format("2006-01-02 15:04:05")
		isRead := 0
		if i%2 == 0 {
			isRead = 1
		}
		isReadLater := 0
		if i%20 == 0 {
			isReadLater = 1
		}
		r, err := stmtEntry.ExecContext(
			ctx,
			userID,
			fid,
			fmt.Sprintf("订阅源-%03d", i%feedCount),
			fmt.Sprintf("bench-guid-%d", i),
			title,
			fmt.Sprintf("https://bench.example.com/posts/%d", i),
			summary,
			content,
			pub,
			isRead,
			isReadLater,
			int64(i+1),
		)
		if err != nil {
			b.Fatalf("insert entry %d: %v", i, err)
		}
		id, _ := r.LastInsertId()
		if _, err := stmtFTS.ExecContext(ctx, id, title, summary, summary+" WAL FTS5"); err != nil {
			b.Fatalf("insert fts %d: %v", i, err)
		}
	}
	_ = stmtEntry.Close()
	_ = stmtFTS.Close()
	if _, err := tx.ExecContext(ctx, `UPDATE sync_meta SET value = ? WHERE key = 'last_seq'`, entryCount); err != nil {
		b.Fatalf("update last_seq: %v", err)
	}
	if err := tx.Commit(); err != nil {
		b.Fatalf("commit seed: %v", err)
	}
	return store, userID, feedIDs[0]
}

func BenchmarkListEntriesAll(b *testing.B) {
	store, userID, _ := seedBenchmarkDB(b, benchEntryCount())
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := store.ListEntries(ctx, EntryFilter{
			UserID:      userID,
			Scope:       "all",
			OmitContent: true,
			Limit:       50,
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkListEntriesUnread(b *testing.B) {
	store, userID, _ := seedBenchmarkDB(b, benchEntryCount())
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := store.ListEntries(ctx, EntryFilter{
			UserID:      userID,
			Scope:       "all",
			OnlyUnread:  true,
			OmitContent: true,
			Limit:       50,
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkListEntriesSearchCJK(b *testing.B) {
	store, userID, _ := seedBenchmarkDB(b, benchEntryCount())
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := store.ListEntries(ctx, EntryFilter{
			UserID:      userID,
			Scope:       "all",
			Query:       "性能优化",
			OmitContent: true,
			Limit:       50,
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkListEntriesSince(b *testing.B) {
	total := benchEntryCount()
	store, userID, _ := seedBenchmarkDB(b, total)
	ctx := context.Background()
	sinceSeq := int64(total - 250)
	if sinceSeq < 0 {
		sinceSeq = 0
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.ListEntriesSince(ctx, userID, sinceSeq, 200, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPruneOldEntries(b *testing.B) {
	store, userID, feedID := seedBenchmarkDB(b, 2000)
	ctx := context.Background()
	oldTime := time.Now().UTC().AddDate(-2, 0, 0).Format("2006-01-02 15:04:05")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		tx, err := store.DB.BeginTx(ctx, nil)
		if err != nil {
			b.Fatal(err)
		}
		for j := 0; j < 200; j++ {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, published_at, is_read, is_read_later)
				VALUES (?, ?, 'Feed', ?, 'Expired', ?, 1, 0)
			`, userID, feedID, fmt.Sprintf("exp-%d-%d", i, j), oldTime); err != nil {
				_ = tx.Rollback()
				b.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if _, _, err := store.PruneOldEntriesForUser(ctx, userID, 30, 30); err != nil {
			b.Fatal(err)
		}
	}
}

func seedBenchmarkDBWithOptions(b *testing.B, opts Options, entryCount int) (*Store, int64, int64) {
	b.Helper()
	ctx := context.Background()
	store, err := OpenWithOptions(opts)
	if err != nil {
		b.Fatalf("open db: %v", err)
	}
	b.Cleanup(func() { _ = store.Close() })

	resUser, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('bench', 'hash', 'admin')`)
	if err != nil {
		b.Fatalf("seed user: %v", err)
	}
	userID, _ := resUser.LastInsertId()

	const feedCount = 100
	feedIDs := make([]int64, feedCount)
	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		b.Fatalf("begin tx: %v", err)
	}
	stmtFeed, err := tx.PrepareContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, ?, ?)`)
	if err != nil {
		b.Fatalf("prepare feed: %v", err)
	}
	for i := 0; i < feedCount; i++ {
		r, err := stmtFeed.ExecContext(ctx, userID, fmt.Sprintf("订阅源-%03d", i), fmt.Sprintf("https://bench.example.com/rss/%d.xml", i))
		if err != nil {
			b.Fatalf("insert feed %d: %v", i, err)
		}
		id, _ := r.LastInsertId()
		feedIDs[i] = id
	}
	_ = stmtFeed.Close()

	stmtEntry, err := tx.PrepareContext(ctx, `
		INSERT INTO entries(
			user_id, feed_id, feed_title_snapshot, guid, title, url, author,
			summary, content_html, published_at, is_read, is_read_later, sync_seq
		) VALUES (?, ?, ?, ?, ?, ?, 'Author', ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		b.Fatalf("prepare entry: %v", err)
	}
	now := time.Now().UTC()
	for i := 0; i < entryCount; i++ {
		fid := feedIDs[i%feedCount]
		pub := now.Add(-time.Duration(i) * time.Minute).Format("2006-01-02 15:04:05")
		if _, err := stmtEntry.ExecContext(
			ctx,
			userID,
			fid,
			fmt.Sprintf("订阅源-%03d", i%feedCount),
			fmt.Sprintf("bench-dp-%d", i),
			fmt.Sprintf("SQLite WAL 读写分离基准 #%d", i),
			fmt.Sprintf("https://bench.example.com/dp/%d", i),
			"并发读取吞吐对比测试摘要",
			"<p>并发读取吞吐对比测试正文。</p>",
			pub,
			i%2,
			0,
			int64(i+1),
		); err != nil {
			b.Fatalf("insert entry %d: %v", i, err)
		}
	}
	_ = stmtEntry.Close()
	if err := tx.Commit(); err != nil {
		b.Fatalf("commit seed: %v", err)
	}
	return store, userID, feedIDs[0]
}

func BenchmarkDualPoolConcurrentReads(b *testing.B) {
	modes := []struct {
		name string
		opts func(dir string) Options
	}{
		{
			name: "SingleConn",
			opts: func(dir string) Options {
				return Options{DataDir: dir, CacheSizeMB: 8, DisableReadPool: true}
			},
		},
		{
			name: "DualPool4",
			opts: func(dir string) Options {
				return Options{DataDir: dir, CacheSizeMB: 8, ReadMaxOpenConns: 4}
			},
		},
	}

	for _, mode := range modes {
		b.Run(mode.name, func(b *testing.B) {
			store, userID, _ := seedBenchmarkDBWithOptions(b, mode.opts(b.TempDir()), 5000)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			doneWriter := make(chan struct{})
			go func() {
				defer close(doneWriter)
				isRead := true
				for {
					select {
					case <-ctx.Done():
						return
					default:
						_ = store.UpdateEntryState(ctx, userID, 1, EntryStateUpdate{IsRead: &isRead})
						isRead = !isRead
					}
				}
			}()

			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if _, _, err := store.ListEntries(ctx, EntryFilter{
						UserID:      userID,
						Scope:       "all",
						OmitContent: true,
						Limit:       50,
					}); err != nil {
						if ctx.Err() == nil {
							b.Error(err)
						}
						return
					}
				}
			})
			b.StopTimer()
			cancel()
			<-doneWriter
		})
	}
}
