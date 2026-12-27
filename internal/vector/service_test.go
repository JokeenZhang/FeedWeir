package vector

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

func seedVectorTestDB(t *testing.T) (*db.Store, int64, int64, int64, int64) {
	t.Helper()
	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	insUser := func(name string) int64 {
		res, e := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES (?, 'h', 'user')`, name)
		if e != nil {
			t.Fatal(e)
		}
		id, _ := res.LastInsertId()
		return id
	}
	alice := insUser("alice")
	bob := insUser("bob")

	resFA, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'AliceFeed', 'https://a.example.com/rss')`, alice)
	feedAlice, _ := resFA.LastInsertId()
	resFB, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'BobFeed', 'https://b.example.com/rss')`, bob)
	feedBob, _ := resFB.LastInsertId()

	return store, alice, bob, feedAlice, feedBob
}

func insertVectorEntry(t *testing.T, store *db.Store, userID, feedID int64, guid, title, summary, content string) int64 {
	t.Helper()
	res, err := store.DB.ExecContext(context.Background(), `
		INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at)
		VALUES (?, ?, 'Feed', ?, ?, ?, ?, ?, ?)
	`, userID, feedID, guid, title, "https://example.com/"+guid, summary, content, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestNormalizeEmbeddingsURL(t *testing.T) {
	cases := []struct {
		raw     string
		want    string
		wantErr bool
	}{
		{"", "", true},
		{"ftp://example.com/v1", "", true},
		{"https://", "", true},
		{"https://api.example.com/v1", "https://api.example.com/v1/embeddings", false},
		{"https://api.example.com/v1/", "https://api.example.com/v1/embeddings", false},
		{"https://api.example.com/v1/embeddings/?api-version=1", "https://api.example.com/v1/embeddings?api-version=1", false},
		{"HTTP://127.0.0.1:8080/custom/EMBEDDINGS", "http://127.0.0.1:8080/custom/EMBEDDINGS", false},
	}
	for _, tc := range cases {
		got, err := NormalizeEmbeddingsURL(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("NormalizeEmbeddingsURL(%q) expected error, got %q", tc.raw, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeEmbeddingsURL(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
		}
	}
}

func TestBuildEntryEmbeddingInput(t *testing.T) {
	text1, hash1 := BuildEntryEmbeddingInput(db.EntryForEmbedding{
		ID:           1,
		Title:        "标题",
		FeedTitle:    "来源A",
		Summary:      "摘要文本",
		ContentHTML:  "<p>RSS 正文</p>",
		FulltextHTML: "<p>抓取全文内容</p>",
		HasFulltext:  true,
	})
	if !strings.Contains(text1, "抓取全文内容") || strings.Contains(text1, "RSS 正文") {
		t.Fatalf("expected fulltext preferred over content_html, got %q", text1)
	}
	if len(hash1) != 64 {
		t.Fatalf("expected sha256 hex hash, got %q", hash1)
	}

	_, hash2 := BuildEntryEmbeddingInput(db.EntryForEmbedding{
		ID:           1,
		Title:        "标题",
		FeedTitle:    "来源A",
		Summary:      "摘要文本",
		ContentHTML:  "<p>RSS 正文</p>",
		FulltextHTML: "<p>抓取全文内容</p>",
		HasFulltext:  true,
	})
	if hash1 != hash2 {
		t.Fatalf("expected deterministic hash")
	}

	emptyText, _ := BuildEntryEmbeddingInput(db.EntryForEmbedding{ID: 42})
	if emptyText != "article #42" {
		t.Fatalf("expected fallback article #42, got %q", emptyText)
	}

	longText, _ := BuildEntryEmbeddingInput(db.EntryForEmbedding{
		ID:      7,
		Summary: strings.Repeat("字", maxEmbeddingRunes+500),
	})
	if len([]rune(longText)) > maxEmbeddingRunes {
		t.Fatalf("expected truncated runes <= %d, got %d", maxEmbeddingRunes, len([]rune(longText)))
	}
}

func TestEmbedTextsValidationErrorsAndRedirectBlock(t *testing.T) {
	store, _, _, _, _ := seedVectorTestDB(t)
	svc := NewService(store, context.Background())
	defer svc.Wait()

	var authForwarded atomic.Bool
	var mode atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			authForwarded.Store(true)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			// Normal batch response returned in reversed index order.
			if r.Header.Get("Authorization") != "Bearer test-secret" {
				http.Error(w, "missing auth", http.StatusUnauthorized)
				return
			}
			var req struct {
				Model      string   `json:"model"`
				Input      []string `json:"input"`
				Dimensions int      `json:"dimensions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.Dimensions != 3 {
				http.Error(w, "expected dimensions=3", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"index": 1, "embedding": []float32{0, 1, 0}},
					{"index": 0, "embedding": []float32{1, 0, 0}},
				},
			})
		case 1:
			http.Redirect(w, r, target.URL, http.StatusFound)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":{"message":"upstream overloaded"}}`))
		case 3:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"index": 0, "embedding": []float32{1, 0, 0}}},
			})
		case 4:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"index": 0, "embedding": []float32{1, 0}},
					{"index": 1, "embedding": []float32{1, 0, 0}},
				},
			})
		case 5:
			// Observe default provider dimensions when cfg.Dimensions == 0.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"index": 0, "embedding": []float32{0.6, 0.8}},
				},
			})
		}
	}))
	defer srv.Close()

	cfg := Config{Enabled: true, BaseURL: srv.URL + "/v1", Model: "text-embed-test", APIKey: "test-secret", Dimensions: 3}
	if vecs, err := svc.EmbedTexts(context.Background(), cfg, nil); err != nil || vecs != nil {
		t.Fatalf("empty input expected (nil, nil), got (%v, %v)", vecs, err)
	}
	vecs, err := svc.EmbedTexts(context.Background(), cfg, []string{"first", "second"})
	if err != nil {
		t.Fatalf("EmbedTexts failed: %v", err)
	}
	if len(vecs) != 2 || vecs[0][0] != 1 || vecs[1][1] != 1 {
		t.Fatalf("expected reordered vectors, got %+v", vecs)
	}

	res, err := svc.TestConnection(context.Background(), Config{Enabled: true, BaseURL: srv.URL + "/v1", Model: "m", APIKey: "test-secret", Dimensions: 3})
	if err == nil {
		t.Fatalf("expected TestConnection error for count mismatch on mode 0 returning 2 items")
	}
	_ = res

	// Redirect must NOT follow or leak Authorization.
	mode.Store(1)
	if _, err := svc.EmbedTexts(context.Background(), cfg, []string{"a"}); err == nil {
		t.Fatalf("expected error on 302 redirect")
	}
	if authForwarded.Load() {
		t.Fatalf("Authorization header leaked across redirect!")
	}

	// API error message propagated.
	mode.Store(2)
	if _, err := svc.EmbedTexts(context.Background(), cfg, []string{"a"}); err == nil || !strings.Contains(err.Error(), "upstream overloaded") {
		t.Fatalf("expected upstream error message, got %v", err)
	}

	// Count mismatch.
	mode.Store(3)
	if _, err := svc.EmbedTexts(context.Background(), cfg, []string{"a", "b"}); err == nil {
		t.Fatalf("expected count mismatch error")
	}

	// Dimension mismatch.
	mode.Store(4)
	if _, err := svc.EmbedTexts(context.Background(), cfg, []string{"a", "b"}); err == nil {
		t.Fatalf("expected dimension mismatch error")
	}

	// Auto-recorded observed dimensions when cfg.Dimensions == 0.
	mode.Store(5)
	autoCfg := Config{Enabled: true, BaseURL: srv.URL + "/v1", Model: "auto-model", APIKey: "test-secret"}
	tRes, err := svc.TestConnection(context.Background(), autoCfg)
	if err != nil || !tRes.OK || tRes.Dimensions != 2 {
		t.Fatalf("TestConnection failed: %+v err=%v", tRes, err)
	}
	if got := svc.EffectiveDimensions(context.Background(), autoCfg); got != 2 {
		t.Fatalf("EffectiveDimensions = %d, want 2", got)
	}
}

func TestSearchSimilarAndReindexWorkflow(t *testing.T) {
	ctx := context.Background()
	store, alice, bob, feedAlice, feedBob := seedVectorTestDB(t)
	e1 := insertVectorEntry(t, store, alice, feedAlice, "a1", "Go 并发", "Goroutine 教程", "<p>channel 与 context</p>")
	e2 := insertVectorEntry(t, store, alice, feedAlice, "a2", "SQLite 调优", "WAL 模式", "<p>数据库缓存</p>")
	eBob := insertVectorEntry(t, store, bob, feedBob, "b1", "Bob 私有", "秘密", "<p>private</p>")

	svc := NewService(store, ctx)
	defer svc.Wait()

	// Not configured returns ErrNotConfigured.
	if svc.IsReady(ctx) {
		t.Fatalf("expected not ready before config")
	}
	if _, _, err := svc.SearchEntries(ctx, alice, "Go", 5); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
	if _, _, err := svc.FindSimilarEntries(ctx, alice, e1, 5); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
	if _, _, err := svc.StartUserReindex(ctx, alice, 10, false); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		calls.Add(1)
		data := make([]map[string]any, len(req.Input))
		for i, text := range req.Input {
			vec := []float32{0.8, 0.2, 0.1}
			if strings.Contains(text, "SQLite") {
				vec = []float32{0.1, 0.9, 0.1}
			}
			data[i] = map[string]any{"index": i, "embedding": vec}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	if err := store.SetInternalSettings(ctx, map[string]string{
		"embedding_enabled":    "true",
		"embedding_base_url":   srv.URL + "/v1",
		"embedding_model":      "test-model",
		"embedding_dimensions": "3",
	}); err != nil {
		t.Fatal(err)
	}
	if !svc.IsReady(ctx) {
		t.Fatalf("expected service ready after config")
	}

	// Empty query returns empty slice without hitting provider.
	before := calls.Load()
	emptyRes, model, err := svc.SearchEntries(ctx, alice, "   ", 5)
	if err != nil || len(emptyRes) != 0 || model != "test-model" || calls.Load() != before {
		t.Fatalf("unexpected empty search: res=%v model=%q err=%v", emptyRes, model, err)
	}

	// Cross-user FindSimilarEntries returns sql.ErrNoRows.
	if _, _, err := svc.FindSimilarEntries(ctx, alice, eBob, 5); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for cross-user entry, got %v", err)
	}

	// Start background reindex for alice and wait.
	started, job, err := svc.StartUserReindex(ctx, alice, 100, false)
	if err != nil || !started || !job.Running {
		t.Fatalf("StartUserReindex failed: started=%v job=%+v err=%v", started, job, err)
	}
	svc.Wait()
	done := svc.GetUserJobStatus(alice)
	if done.Running || done.Succeeded != 2 || done.Failed != 0 {
		t.Fatalf("unexpected finished reindex job: %+v", done)
	}

	// Semantic search returns alice entries only, never bob's.
	hits, _, err := svc.SearchEntries(ctx, alice, "SQLite 数据库", 5)
	if err != nil || len(hits) == 0 || hits[0].ID != e2 {
		t.Fatalf("expected e2 ranked first, got %+v err=%v", hits, err)
	}
	for _, h := range hits {
		if h.ID == eBob {
			t.Fatalf("bob entry leaked into alice search results!")
		}
	}

	// FindSimilarEntries works using cached embedding.
	sim, _, err := svc.FindSimilarEntries(ctx, alice, e1, 5)
	if err != nil {
		t.Fatalf("FindSimilarEntries failed: %v", err)
	}
	if len(sim) != 1 || sim[0].ID != e2 {
		t.Fatalf("expected e2 as similar to e1, got %+v", sim)
	}

	// Re-running non-force reindex skips already-indexed identical hashes.
	started2, _, err := svc.StartUserReindex(ctx, alice, 100, false)
	if err != nil || !started2 {
		t.Fatalf("second StartUserReindex failed: %v", err)
	}
	svc.Wait()
	done2 := svc.GetUserJobStatus(alice)
	if done2.Running || done2.Failed != 0 || done2.Succeeded != 0 {
		t.Fatalf("expected no re-embeddings on unchanged second run, got %+v", done2)
	}
}
