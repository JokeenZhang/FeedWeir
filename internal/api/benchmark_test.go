package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
)

func setupBenchAPIServer(b *testing.B, entryCount int) (http.Handler, string, int64, []int64) {
	b.Helper()
	ctx := context.Background()
	dir := b.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })

	authSvc := auth.NewService(store, false)
	admin, err := authSvc.SetupUser(ctx, "benchadmin", "benchpass123")
	if err != nil {
		b.Fatal(err)
	}
	_, token, _, err := authSvc.LoginWithClient(ctx, "benchadmin", "benchpass123", auth.ClientTypeCLI, "bench")
	if err != nil {
		b.Fatal(err)
	}

	resFeed, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'BenchFeed', 'https://bench.example.com/rss')`, admin.ID)
	if err != nil {
		b.Fatal(err)
	}
	feedID, _ := resFeed.LastInsertId()

	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at, is_read, sync_seq)
		VALUES (?, ?, 'BenchFeed', ?, ?, ?, 'Summary text', ?, ?, 0, ?)
	`)
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC()
	ids := make([]int64, 0, entryCount)
	for i := 0; i < entryCount; i++ {
		r, err := stmt.ExecContext(
			ctx,
			admin.ID,
			feedID,
			fmt.Sprintf("api-bench-%d", i),
			fmt.Sprintf("API 基准测试文章 #%d", i),
			fmt.Sprintf("https://bench.example.com/post/%d", i),
			"<article><h2>章节</h2><p>用于基准测试 Markdown 导出与列表接口的正文内容。</p></article>",
			now.Add(-time.Duration(i)*time.Minute).Format("2006-01-02 15:04:05"),
			int64(i+1),
		)
		if err != nil {
			_ = tx.Rollback()
			b.Fatal(err)
		}
		id, _ := r.LastInsertId()
		ids = append(ids, id)
	}
	_ = stmt.Close()
	if _, err := tx.ExecContext(ctx, `UPDATE sync_meta SET value = ? WHERE key = 'sync_seq'`, fmt.Sprintf("%d", entryCount)); err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	cfg := &config.Config{
		DataDir:    dir,
		AssetsDir:  filepath.Join(dir, "assets"),
		BackupsDir: filepath.Join(dir, "backups"),
		ExportsDir: filepath.Join(dir, "exports"),
	}
	srv := NewServer(cfg, store, authSvc, fetcher.NewService(store, "", true), media.NewService(store), nil)
	b.Cleanup(srv.Wait)
	return srv.Handler(), token, feedID, ids
}

func BenchmarkAPIListEntries(b *testing.B) {
	handler, token, _, _ := setupBenchAPIServer(b, 5000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/entries?limit=50&omit_content=true", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

func BenchmarkAPISyncBootstrap(b *testing.B) {
	handler, token, _, _ := setupBenchAPIServer(b, 5000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/bootstrap", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

func BenchmarkAPIExportEntryMarkdown(b *testing.B) {
	handler, token, _, ids := setupBenchAPIServer(b, 100)
	path := fmt.Sprintf("/api/entries/%d/markdown?mode=full", ids[0])
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

func BenchmarkAPIMarkReadAndUnreadBatch(b *testing.B) {
	handler, token, feedID, ids := setupBenchAPIServer(b, 500)
	readPayload, _ := json.Marshal(map[string]any{"scope": "feed", "target_id": feedID})
	unreadPayload, _ := json.Marshal(map[string]any{"entry_ids": ids})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r1 := httptest.NewRequest(http.MethodPost, "/api/entries/mark-read", bytes.NewReader(readPayload))
		r1.Header.Set("Authorization", "Bearer "+token)
		r1.Header.Set("Content-Type", "application/json")
		rec1 := httptest.NewRecorder()
		handler.ServeHTTP(rec1, r1)
		if rec1.Code != http.StatusOK {
			b.Fatalf("mark-read status = %d", rec1.Code)
		}

		r2 := httptest.NewRequest(http.MethodPost, "/api/entries/mark-unread", bytes.NewReader(unreadPayload))
		r2.Header.Set("Authorization", "Bearer "+token)
		r2.Header.Set("Content-Type", "application/json")
		rec2 := httptest.NewRecorder()
		handler.ServeHTTP(rec2, r2)
		if rec2.Code != http.StatusOK {
			b.Fatalf("mark-unread status = %d", rec2.Code)
		}
	}
}
