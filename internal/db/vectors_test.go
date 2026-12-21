package db

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestVectorEncodingNormalizationAndSearchIsolation(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Encode/decode & unit normalization check.
	if _, err := EncodeNormalizedFloat32([]float32{0, 0, 0}); err == nil {
		t.Fatalf("expected error on zero-norm vector")
	}
	blob, err := EncodeNormalizedFloat32([]float32{3, 4, 0})
	if err != nil {
		t.Fatalf("EncodeNormalizedFloat32: %v", err)
	}
	unit, err := DecodeFloat32Vector(blob)
	if err != nil || len(unit) != 3 {
		t.Fatalf("DecodeFloat32Vector: %v %+v", err, unit)
	}
	if math.Abs(float64(unit[0])-0.6) > 1e-5 || math.Abs(float64(unit[1])-0.8) > 1e-5 {
		t.Fatalf("unexpected unit vector: %+v", unit)
	}

	insUser := func(name string) int64 {
		r, e := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES (?, 'hash', 'user')`, name)
		if e != nil {
			t.Fatal(e)
		}
		id, _ := r.LastInsertId()
		return id
	}
	u1 := insUser("alice")
	u2 := insUser("bob")

	resF1, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'AFeed', 'https://a.example.com/rss')`, u1)
	f1, _ := resF1.LastInsertId()
	resF2, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'BFeed', 'https://b.example.com/rss')`, u2)
	f2, _ := resF2.LastInsertId()

	now := time.Now().UTC()
	insEntry := func(uid, fid int64, guid, title string) int64 {
		r, e := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at)
			VALUES (?, ?, 'Feed', ?, ?, ?, 'sum', '<p>body</p>', ?)
		`, uid, fid, guid, title, "https://example.com/"+guid, now)
		if e != nil {
			t.Fatal(e)
		}
		id, _ := r.LastInsertId()
		return id
	}

	eGo := insEntry(u1, f1, "go", "Go Concurrency")
	eSQL := insEntry(u1, f1, "sql", "SQLite Storage")
	eCook := insEntry(u1, f1, "cook", "Pasta Recipe")
	eBob := insEntry(u2, f2, "bob-go", "Bob Go Secret")

	const model = "text-embedding-test"
	if err := store.UpsertEntryEmbedding(ctx, u1, eGo, model, "h1", []float32{1, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertEntryEmbedding(ctx, u1, eSQL, model, "h2", []float32{0.8, 0.6, 0}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertEntryEmbedding(ctx, u1, eCook, model, "h3", []float32{0, 0, 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertEntryEmbedding(ctx, u2, eBob, model, "h4", []float32{1, 0, 0}); err != nil {
		t.Fatal(err)
	}

	// Cross-user upsert must fail.
	if err := store.UpsertEntryEmbedding(ctx, u1, eBob, model, "hx", []float32{1, 0, 0}); err == nil {
		t.Fatalf("expected error upserting embedding for another user's entry")
	}

	// Search for u1 near [1, 0, 0] excluding eGo must return eSQL only (NOT eCook=0, NOT Bob's entry!).
	matches, err := store.SearchSimilarEmbeddings(ctx, u1, model, []float32{1, 0, 0}, eGo, 10, 0.5)
	if err != nil {
		t.Fatalf("SearchSimilarEmbeddings: %v", err)
	}
	if len(matches) != 1 || matches[0].ID != eSQL || math.Abs(matches[0].Score-0.8) > 1e-3 {
		t.Fatalf("unexpected matches: %+v", matches)
	}

	// Check settings redaction for embedding_api_key and vector_available flag.
	if err := store.UpdateSettingsForUser(ctx, u1, true, map[string]string{
		"embedding_enabled":  "true",
		"embedding_base_url": "http://127.0.0.1:11434/v1",
		"embedding_model":    "bge-m3",
		"embedding_api_key":  "sk-super-secret-value",
	}); err != nil {
		t.Fatalf("UpdateSettingsForUser embedding: %v", err)
	}
	adminEff, err := store.GetEffectiveSettings(ctx, u1, true)
	if err != nil {
		t.Fatal(err)
	}
	if adminEff["embedding_api_key"] != "" || adminEff["embedding_has_api_key"] != "true" || adminEff["vector_available"] != "true" {
		t.Fatalf("embedding_api_key leaked or flags wrong: %+v", adminEff)
	}
	userEff, err := store.GetEffectiveSettings(ctx, u2, false)
	if err != nil {
		t.Fatal(err)
	}
	if userEff["vector_available"] != "true" || userEff["embedding_api_key"] != "" {
		t.Fatalf("unexpected non-admin effective settings: vector_available=%q key=%q", userEff["vector_available"], userEff["embedding_api_key"])
	}
	// Internal GetSetting still retrieves raw key for backend calls.
	if got := store.GetSetting(ctx, "embedding_api_key"); got != "sk-super-secret-value" {
		t.Fatalf("expected internal GetSetting to retain key, got %q", got)
	}
}
