package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPhase4HealthCheckFulltextFTSAndSyncReset(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, _, _ := setupTwoUsersForPhaseD(t)

	// 1. /api/health returns 200 when DB is healthy
	hResp, err := http.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	hResp.Body.Close()
	if hResp.StatusCode != http.StatusOK {
		t.Fatalf("expected healthy /api/health 200, got %d", hResp.StatusCode)
	}

	// 2. Fulltext endpoint atomically persists entries.fulltext_html AND entries_fts
	articleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>FT Test</title></head><body><article><h1>Fulltext Atomic Header</h1><p>Phase4AtomicFulltextSearchableToken inside the main article body so readability extracts it cleanly with enough content length for extraction to succeed.</p></article></body></html>`)
	}))
	defer articleSrv.Close()

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'P4Feed', 'https://example.com/p4.xml')`, adminID)
	feedID, _ := fRes.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, url, content_html, sync_seq)
		VALUES (?, ?, 'p4-g1', 'Phase4Entry', ?, '<p>summary</p>', 10)
	`, adminID, feedID, articleSrv.URL+"/post1")
	entryID, _ := eRes.LastInsertId()
	_, _ = store.DB.ExecContext(ctx, `UPDATE sync_meta SET value = 10 WHERE key = 'last_seq'`)

	ftResp := doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/entries/%d/fulltext", srv.URL, entryID), adminTok, nil)
	ftResp.Body.Close()
	if ftResp.StatusCode != http.StatusOK {
		t.Fatalf("POST fulltext failed: %d", ftResp.StatusCode)
	}
	var ftsHits int
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'Phase4AtomicFulltextSearchableToken'`).Scan(&ftsHits); err != nil || ftsHits != 1 {
		t.Fatalf("expected atomic FTS5 update after fulltext endpoint, got hits=%d err=%v", ftsHits, err)
	}

	// 3. Bootstrap sync_seq and tombstone compaction triggering reset_required
	bResp := doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/bootstrap", adminTok, nil)
	if bResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/sync/bootstrap failed: %d", bResp.StatusCode)
	}
	var boot struct {
		SyncSeq int64 `json:"sync_seq"`
	}
	_ = json.NewDecoder(bResp.Body).Decode(&boot)
	bResp.Body.Close()
	if boot.SyncSeq <= 10 {
		t.Fatalf("expected bootstrap sync_seq > 10 after fulltext update, got %d", boot.SyncSeq)
	}

	oldTime := time.Now().UTC().Add(-100 * 24 * time.Hour)
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO deleted_entries(user_id, entry_id, sync_seq, deleted_at) VALUES (?, 999, ?, ?)`, adminID, boot.SyncSeq, oldTime)
	if _, _, _, err := store.CompactSyncTombstones(ctx, 90*24*time.Hour); err != nil {
		t.Fatalf("CompactSyncTombstones: %v", err)
	}
	cResp := doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d", srv.URL, boot.SyncSeq-1), adminTok, nil)
	if cResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/sync/changes failed: %d", cResp.StatusCode)
	}
	var ch struct {
		ResetRequired bool `json:"reset_required"`
	}
	_ = json.NewDecoder(cResp.Body).Decode(&ch)
	cResp.Body.Close()
	if !ch.ResetRequired {
		t.Fatalf("expected reset_required=true after tombstone compaction advanced min_valid_seq")
	}

	// 4. Closing store DB makes /api/health report 503 Service Unavailable
	_ = store.Close()
	hDownResp, err := http.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	hDownResp.Body.Close()
	if hDownResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected /api/health 503 when DB closed, got %d", hDownResp.StatusCode)
	}
}
