package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/webdav"
)

func setupTwoUsersForPhaseD(t *testing.T) (*httptest.Server, *db.Store, string, int64, string, int64) {
	t.Helper()
	_, srv, store := newTestSyncServer(t, nil)

	resp := doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/setup", "", map[string]string{
		"username": "admin",
		"password": "password123",
	})
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username":    "admin",
		"password":    "password123",
		"client_type": "desktop",
	})
	var adminLogin struct {
		User  struct{ ID int64 `json:"id"` } `json:"user"`
		Token string                         `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&adminLogin)
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/admin/users", adminLogin.Token, map[string]string{
		"username": "bob",
		"password": "bobpassword123",
		"role":     "user",
	})
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username":    "bob",
		"password":    "bobpassword123",
		"client_type": "desktop",
	})
	var bobLogin struct {
		User  struct{ ID int64 `json:"id"` } `json:"user"`
		Token string                         `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&bobLogin)
	resp.Body.Close()

	return srv, store, adminLogin.Token, adminLogin.User.ID, bobLogin.Token, bobLogin.User.ID
}

func TestSyncMutationsIdempotencyAndFieldLevelLWW(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, _, _ := setupTwoUsersForPhaseD(t)

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'SyncFeed', 'https://example.com/rss')`, adminID)
	feedID, _ := fRes.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title) VALUES (?, ?, 's1', 'SyncItem')`, adminID, feedID)
	entryID, _ := eRes.LastInsertId()

	tNow := time.Now().UTC()
	tsNew := tNow.Format(time.RFC3339Nano)
	tsOld := tNow.Add(-10 * time.Minute).Format(time.RFC3339Nano)
	tsFuture := tNow.Add(2 * time.Hour).Format(time.RFC3339Nano)

	// 1. Apply set_read=true with tsNew and mutID="mut-1"
	resp := doBearerJSON(t, http.MethodPost, srv.URL+"/api/sync/mutations", adminTok, map[string]any{
		"mutations": []map[string]any{
			{
				"client_mutation_id": "mut-1",
				"op":                 "set_read",
				"entry_id":           entryID,
				"value":              true,
				"client_ts":          tsNew,
			},
		},
	})
	var res1 struct {
		Results []syncMutationResult `json:"results"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&res1)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(res1.Results) != 1 || !res1.Results[0].OK || res1.Results[0].SyncSeq == 0 {
		t.Fatalf("unexpected mut-1 response: %d %+v", resp.StatusCode, res1)
	}
	firstSeq := res1.Results[0].SyncSeq

	// 2. Replay same client_mutation_id="mut-1" with false -> idempotent cached response, does NOT flip is_read
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/sync/mutations", adminTok, map[string]any{
		"mutations": []map[string]any{
			{
				"client_mutation_id": "mut-1",
				"op":                 "set_read",
				"entry_id":           entryID,
				"value":              false,
				"client_ts":          tNow.Add(1 * time.Minute).Format(time.RFC3339Nano),
			},
		},
	})
	var res2 struct {
		Results []syncMutationResult `json:"results"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&res2)
	resp.Body.Close()
	if !res2.Results[0].OK || res2.Results[0].SyncSeq != firstSeq {
		t.Fatalf("expected idempotent cached sync_seq=%d, got %+v", firstSeq, res2.Results[0])
	}
	entAfterReplay, _ := store.GetEntryForUser(ctx, adminID, entryID)
	if !entAfterReplay.IsRead {
		t.Fatalf("expected replayed mut-1 not to revert is_read")
	}

	// 3. Stale offline mutation (tsOld < tsNew) with new mutID="mut-stale" is conflict-skipped
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/sync/mutations", adminTok, map[string]any{
		"mutations": []map[string]any{
			{
				"client_mutation_id": "mut-stale",
				"op":                 "set_read",
				"entry_id":           entryID,
				"value":              false,
				"client_ts":          tsOld,
			},
		},
	})
	var res3 struct {
		Results []syncMutationResult `json:"results"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&res3)
	resp.Body.Close()
	if !res3.Results[0].OK || !res3.Results[0].ConflictSkipped {
		t.Fatalf("expected stale set_read to return ConflictSkipped=true, got %+v", res3.Results[0])
	}
	entAfterStale, _ := store.GetEntryForUser(ctx, adminID, entryID)
	if !entAfterStale.IsRead {
		t.Fatalf("expected stale set_read not to overwrite newer read=true")
	}

	// 4. Independent field check: stale tsOld on set_read_later still applies because read_later_updated_at is nil
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/sync/mutations", adminTok, map[string]any{
		"mutations": []map[string]any{
			{
				"client_mutation_id": "mut-rl-1",
				"op":                 "set_read_later",
				"entry_id":           entryID,
				"value":              true,
				"client_ts":          tsOld,
			},
		},
	})
	resp.Body.Close()
	entAfterRL, _ := store.GetEntryForUser(ctx, adminID, entryID)
	if !entAfterRL.IsReadLater {
		t.Fatalf("expected independent read_later field to update when read_later_updated_at was unset")
	}

	// 5. Future client_ts (+2h) is clamped to <= now + 5m in read_later_updated_at
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/sync/mutations", adminTok, map[string]any{
		"mutations": []map[string]any{
			{
				"client_mutation_id": "mut-future",
				"op":                 "set_read_later",
				"entry_id":           entryID,
				"value":              false,
				"client_ts":          tsFuture,
			},
		},
	})
	resp.Body.Close()
	var storedRLTS time.Time
	if err := store.DB.QueryRowContext(ctx, `SELECT read_later_updated_at FROM entries WHERE id = ?`, entryID).Scan(&storedRLTS); err != nil {
		t.Fatal(err)
	}
	if storedRLTS.Sub(time.Now().UTC()) > 6*time.Minute {
		t.Fatalf("expected future client_ts clamped to <= now+5m, got delta %v", storedRLTS.Sub(time.Now().UTC()))
	}
}

func TestAnnotationsAndWebDAVAPI(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, bobTok, _ := setupTwoUsersForPhaseD(t)

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'F', 'https://example.com/rss')`, adminID)
	feedID, _ := fRes.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title) VALUES (?, ?, 'a1', 'Annotated')`, adminID, feedID)
	entryID, _ := eRes.LastInsertId()

	// Annotations CRUD + cross-user isolation
	resp := doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/entries/%d/annotations", srv.URL, entryID), adminTok, map[string]string{
		"view_mode":  "feed",
		"quote_text": "hello world",
		"color":      "pink",
		"note":       "n1",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating annotation, got %d", resp.StatusCode)
	}
	var ann db.EntryAnnotation
	_ = json.NewDecoder(resp.Body).Decode(&ann)
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/entries/%d/annotations", srv.URL, entryID), bobTok, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-user annotation read, got %d", resp.StatusCode)
	}

	resp = doBearerJSON(t, http.MethodPatch, fmt.Sprintf("%s/api/annotations/%d", srv.URL, ann.ID), adminTok, map[string]string{
		"color": "blue",
		"note":  "n2",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 updating annotation, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// WebDAV mock server & write-only password endpoints
	var davMu sync.Mutex
	davFiles := make(map[string][]byte)
	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "u1" || p != "secret-pass" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		davMu.Lock()
		defer davMu.Unlock()
		switch r.Method {
		case "PROPFIND":
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			if r.Header.Get("Depth") == "0" {
				_, _ = w.Write([]byte(`<?xml version="1.0"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`))
				return
			}
			var b strings.Builder
			b.WriteString(`<?xml version="1.0"?><D:multistatus xmlns:D="DAV:">`)
			for pth, data := range davFiles {
				b.WriteString(fmt.Sprintf(`<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>%d</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, pth, len(data)))
			}
			b.WriteString(`</D:multistatus>`)
			_, _ = w.Write([]byte(b.String()))
		case "MKCOL":
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			var buf strings.Builder
			tmp := make([]byte, 4096)
			for {
				n, err := r.Body.Read(tmp)
				if n > 0 {
					buf.Write(tmp[:n])
				}
				if err != nil {
					break
				}
			}
			davFiles[r.URL.Path] = []byte(buf.String())
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			data, exists := davFiles[r.URL.Path]
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer davSrv.Close()

	// Save WebDAV config with password
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/webdav/config", adminTok, map[string]any{
		"enabled":    true,
		"url":        davSrv.URL + "/remote.php/dav",
		"username":   "u1",
		"password":   "secret-pass",
		"path":       "/FeedWeir",
		"mode":       "profile",
		"keep_count": 5,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/webdav/config failed: %d", resp.StatusCode)
	}
	var cfgBody struct {
		Config webdav.ConfigView `json:"config"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&cfgBody)
	resp.Body.Close()
	if !cfgBody.Config.HasPassword || !cfgBody.Config.Enabled {
		t.Fatalf("expected HasPassword=true and Enabled=true, got %+v", cfgBody.Config)
	}

	// Verify /api/webdav/config and /api/settings never leak plaintext password
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/webdav/config", adminTok, nil)
	rawCfgBytes := make([]byte, 4096)
	n, _ := resp.Body.Read(rawCfgBytes)
	resp.Body.Close()
	if strings.Contains(string(rawCfgBytes[:n]), "secret-pass") {
		t.Fatalf("plaintext password leaked in GET /api/webdav/config")
	}

	// Updating URL without password preserves saved password; Test + Backup + List + Restore work!
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/webdav/config", adminTok, map[string]any{
		"path": "/FeedWeirV2",
	})
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/webdav/test", adminTok, map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/webdav/test failed: %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/webdav/backup", adminTok, map[string]string{"mode": "profile"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/webdav/backup failed: %d", resp.StatusCode)
	}
	var bakRes webdav.BackupResult
	_ = json.NewDecoder(resp.Body).Decode(&bakRes)
	resp.Body.Close()

	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/webdav/backups", adminTok, nil)
	var listRes struct {
		Files []webdav.RemoteFile `json:"files"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(listRes.Files) != 1 || listRes.Files[0].Name != bakRes.Filename {
		t.Fatalf("unexpected /api/webdav/backups response: %+v", listRes)
	}

	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/webdav/restore", adminTok, map[string]string{
		"filename": bakRes.Filename,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/webdav/restore failed: %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestAnnotationsFeedListAndUnicodeFeedAssetServe(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, bobTok, bobID := setupTwoUsersForPhaseD(t)

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, '测试订阅源', 'https://example.com/rss')`, adminID)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()
	e1Res, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (?, ?, 'a1', '第一篇正文', '<p>hello world</p>')`, adminID, feedID)
	e1ID, _ := e1Res.LastInsertId()

	fBobRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'Bob源', 'https://bob.example/rss')`, bobID)
	fBobID, _ := fBobRes.LastInsertId()
	eBobRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (?, ?, 'b1', 'Bob篇', '<p>bob</p>')`, bobID, fBobID)
	eBobID, _ := eBobRes.LastInsertId()

	if _, err := store.CreateEntryAnnotation(ctx, adminID, e1ID, db.EntryAnnotation{
		ViewMode: "feed", Color: "yellow", QuoteText: "核心观点一", Note: "Go后端",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateEntryAnnotation(ctx, adminID, e1ID, db.EntryAnnotation{
		ViewMode: "fulltext", Color: "blue", QuoteText: "次要引用二", Note: "",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateEntryAnnotation(ctx, bobID, eBobID, db.EntryAnnotation{
		ViewMode: "feed", Color: "green", QuoteText: "Bob隐私笔记", Note: "Go后端",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. /api/feeds and /api/sync/bootstrap report annotations_count without mixing users
	resp := doBearerJSON(t, http.MethodGet, srv.URL+"/api/feeds", adminTok, nil)
	var feedsBody struct {
		AnnotationsCount int `json:"annotations_count"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&feedsBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || feedsBody.AnnotationsCount != 2 {
		t.Fatalf("expected /api/feeds annotations_count=2, got %d status=%d", feedsBody.AnnotationsCount, resp.StatusCode)
	}

	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/bootstrap", bobTok, nil)
	var bootBody struct {
		AnnotationsCount int `json:"annotations_count"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&bootBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || bootBody.AnnotationsCount != 1 {
		t.Fatalf("expected bob /api/sync/bootstrap annotations_count=1, got %d status=%d", bootBody.AnnotationsCount, resp.StatusCode)
	}

	// 2. GET /api/annotations search + pagination + user isolation
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/annotations?q=Go&limit=1&offset=0", adminTok, nil)
	var annBody struct {
		Annotations []db.EntryAnnotationItem `json:"annotations"`
		Total       int                      `json:"total"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&annBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || annBody.Total != 1 || len(annBody.Annotations) != 1 || annBody.Annotations[0].QuoteText != "核心观点一" {
		t.Fatalf("unexpected GET /api/annotations response: %+v status=%d", annBody, resp.StatusCode)
	}

	// 3. Serving archived PNG from Unicode per-feed asset directory via signed URL
	feedDir := db.BuildFeedAssetDir(feedID, "测试订阅源")
	assetName := strings.Repeat("c", 64) + ".png"
	assetDirFull := filepath.Join(store.AssetsDir, feedDir)
	if err := os.MkdirAll(assetDirFull, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetDirFull, assetName), []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, 0o644); err != nil {
		t.Fatal(err)
	}

	signedResp := doBearerJSON(t, http.MethodPost, srv.URL+"/api/media/sign", adminTok, map[string]any{
		"paths": []string{"/api/media/asset/" + feedDir + "/" + assetName},
	})
	var signBody struct {
		Items []struct {
			SignedURL string `json:"signed_url"`
		} `json:"items"`
	}
	_ = json.NewDecoder(signedResp.Body).Decode(&signBody)
	signedResp.Body.Close()
	if signedResp.StatusCode != http.StatusOK || len(signBody.Items) != 1 || signBody.Items[0].SignedURL == "" {
		t.Fatalf("POST /api/media/sign failed: status=%d body=%+v", signedResp.StatusCode, signBody)
	}

	assetResp, err := http.Get(srv.URL + signBody.Items[0].SignedURL)
	if err != nil {
		t.Fatal(err)
	}
	assetResp.Body.Close()
	if assetResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 serving Unicode per-feed signed asset %q, got %d", signBody.Items[0].SignedURL, assetResp.StatusCode)
	}
}

func TestUnarchiveEntryMedia(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, bobTok, _ := setupTwoUsersForPhaseD(t)

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'ArchiveFeed', 'https://example.com/archive.xml')`, adminID)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()
	feedDir := db.BuildFeedAssetDir(feedID, "ArchiveFeed")
	assetName := strings.Repeat("d", 64) + ".png"
	assetRel := feedDir + "/" + assetName
	assetFullPath := filepath.Join(store.AssetsDir, filepath.FromSlash(assetRel))
	if err := os.MkdirAll(filepath.Dir(assetFullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(assetFullPath, []byte("png-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	expectedHTML := fmt.Sprintf(`<p>text <img src="/api/media/asset/%s"></p>`, assetRel)
	eRes, err := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (?, ?, 'arch-1', 'ArchiveItem', ?)`, adminID, feedID, expectedHTML)
	if err != nil {
		t.Fatal(err)
	}
	entryID, _ := eRes.LastInsertId()

	// 1. Pin permanent offline archive
	resp := doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/entries/%d/archive-media", srv.URL, entryID), adminTok, nil)
	var archBody struct {
		Entry db.Entry `json:"entry"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&archBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !archBody.Entry.IsMediaPinned {
		t.Fatalf("expected is_media_pinned=true after POST archive-media, got status=%d entry=%+v", resp.StatusCode, archBody.Entry)
	}
	pinnedSeq := archBody.Entry.SyncSeq

	// 2. Other user cannot unarchive admin's entry
	resp = doBearerJSON(t, http.MethodDelete, fmt.Sprintf("%s/api/entries/%d/archive-media", srv.URL, entryID), bobTok, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when bob tries to unarchive admin entry, got %d", resp.StatusCode)
	}

	// 3. Admin unarchives -> is_media_pinned=false and sync_seq increments
	resp = doBearerJSON(t, http.MethodDelete, fmt.Sprintf("%s/api/entries/%d/archive-media", srv.URL, entryID), adminTok, nil)
	var unarchBody struct {
		Entry db.Entry `json:"entry"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&unarchBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || unarchBody.Entry.IsMediaPinned {
		t.Fatalf("expected is_media_pinned=false after DELETE archive-media, got status=%d entry=%+v", resp.StatusCode, unarchBody.Entry)
	}
	if unarchBody.Entry.SyncSeq <= pinnedSeq {
		t.Fatalf("expected sync_seq > %d after unarchive, got %d", pinnedSeq, unarchBody.Entry.SyncSeq)
	}
	if unarchBody.Entry.ContentHTML != expectedHTML {
		t.Fatalf("expected content_html preserved after unarchive, got %q", unarchBody.Entry.ContentHTML)
	}
	if _, statErr := os.Stat(assetFullPath); statErr != nil {
		t.Fatalf("expected cached asset %q preserved after unarchive: %v", assetFullPath, statErr)
	}
}

func TestSyncChangesIncludesAnnotationsAndTombstones(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, bobTok, _ := setupTwoUsersForPhaseD(t)

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'AnnSyncFeed', 'https://example.com/ann.xml')`, adminID)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()
	eRes, err := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (?, ?, 'ann-1', 'AnnEntry', '<p>hello world</p>')`, adminID, feedID)
	if err != nil {
		t.Fatal(err)
	}
	entryID, _ := eRes.LastInsertId()

	type syncResp struct {
		Entries              []db.Entry           `json:"entries"`
		DeletedEntryIDs      []int64              `json:"deleted_entry_ids"`
		Annotations          []db.EntryAnnotation `json:"annotations"`
		DeletedAnnotationIDs []int64              `json:"deleted_annotation_ids"`
		NextSeq              int64                `json:"next_seq"`
	}

	// 0. Legacy pre-existing annotation with sync_seq = 0 is returned on since_seq=0
	legacyRes, err := store.DB.ExecContext(ctx, `
		INSERT INTO entry_annotations(user_id, entry_id, view_mode, quote_text, color, note, sync_seq)
		VALUES (?, ?, 'feed', 'legacy quote', 'yellow', 'legacy note', 0)
	`, adminID, entryID)
	if err != nil {
		t.Fatal(err)
	}
	legacyID, _ := legacyRes.LastInsertId()

	// 1. Create annotation via API -> sync/changes from seq=0 returns both legacy and newly created annotations
	resp := doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/entries/%d/annotations", srv.URL, entryID), adminTok, map[string]any{
		"view_mode":  "feed",
		"quote_text": "hello",
		"color":      "yellow",
		"note":       "first note",
	})
	var created db.EntryAnnotation
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || created.ID <= 0 || created.SyncSeq <= 0 {
		t.Fatalf("create annotation failed: status=%d body=%+v", resp.StatusCode, created)
	}

	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/changes?since_seq=0&include_content=false", adminTok, nil)
	var s1 syncResp
	_ = json.NewDecoder(resp.Body).Decode(&s1)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(s1.Annotations) != 2 || s1.Annotations[0].ID != legacyID || s1.Annotations[1].ID != created.ID || s1.Annotations[1].Note != "first note" {
		t.Fatalf("expected legacy and created annotations in sync/changes, got status=%d %+v", resp.StatusCode, s1)
	}

	// Bob must NOT see admin's annotations
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/changes?since_seq=0&include_content=false", bobTok, nil)
	var bobS1 syncResp
	_ = json.NewDecoder(resp.Body).Decode(&bobS1)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(bobS1.Annotations) != 0 {
		t.Fatalf("expected 0 annotations for bob, got %+v", bobS1.Annotations)
	}

	// 2. Update annotation -> incremental sync from s1.NextSeq returns updated note
	resp = doBearerJSON(t, http.MethodPatch, fmt.Sprintf("%s/api/annotations/%d", srv.URL, created.ID), adminTok, map[string]any{
		"note":  "updated note",
		"color": "blue",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update annotation failed: %d", resp.StatusCode)
	}

	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d&include_content=false", srv.URL, s1.NextSeq), adminTok, nil)
	var s2 syncResp
	_ = json.NewDecoder(resp.Body).Decode(&s2)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(s2.Annotations) != 1 || s2.Annotations[0].Note != "updated note" || s2.Annotations[0].Color != "blue" {
		t.Fatalf("expected updated annotation in sync/changes, got status=%d %+v", resp.StatusCode, s2)
	}

	// 3. Delete annotation -> incremental sync returns tombstone in deleted_annotation_ids
	resp = doBearerJSON(t, http.MethodDelete, fmt.Sprintf("%s/api/annotations/%d", srv.URL, created.ID), adminTok, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete annotation failed: %d", resp.StatusCode)
	}

	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d&include_content=false", srv.URL, s2.NextSeq), adminTok, nil)
	var s3 syncResp
	_ = json.NewDecoder(resp.Body).Decode(&s3)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(s3.DeletedAnnotationIDs) != 1 || s3.DeletedAnnotationIDs[0] != created.ID {
		t.Fatalf("expected deleted_annotation_ids=[%d], got status=%d %+v", created.ID, resp.StatusCode, s3)
	}

	// 4. Create second annotation and cascade-delete via DELETE /api/feeds/{id}?cleanup=all -> tombstone recorded
	resp = doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/entries/%d/annotations", srv.URL, entryID), adminTok, map[string]any{
		"view_mode":  "feed",
		"quote_text": "world",
		"color":      "green",
		"note":       "cascade test",
	})
	var created2 db.EntryAnnotation
	_ = json.NewDecoder(resp.Body).Decode(&created2)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || created2.ID <= 0 {
		t.Fatalf("create second annotation failed: %d", resp.StatusCode)
	}

	resp = doBearerJSON(t, http.MethodDelete, fmt.Sprintf("%s/api/feeds/%d?cleanup=all", srv.URL, feedID), adminTok, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete feed cleanup=all failed: %d", resp.StatusCode)
	}

	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d&include_content=false", srv.URL, s3.NextSeq), adminTok, nil)
	var s4 syncResp
	_ = json.NewDecoder(resp.Body).Decode(&s4)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(s4.DeletedAnnotationIDs) != 2 || s4.DeletedAnnotationIDs[0] != legacyID || s4.DeletedAnnotationIDs[1] != created2.ID {
		t.Fatalf("expected cascaded deleted_annotation_ids=[%d %d], got status=%d %+v", legacyID, created2.ID, resp.StatusCode, s4)
	}
}

func TestAnnotationCommentsTimelineAndMigration(t *testing.T) {
	ctx := context.Background()

	// Verify idempotent legacy annotation note -> entry_annotation_comments backfill across restarts.
	dbPath := filepath.Join(t.TempDir(), "legacy_comments.db")
	st1, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st1.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'hash', 'admin')`); err != nil {
		t.Fatal(err)
	}
	fRes, _ := st1.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'LegacyFeed', 'https://example.com/leg.xml')`)
	fID, _ := fRes.LastInsertId()
	eRes, _ := st1.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, ?, 'g1', 'LegacyEntry', '<p>text</p>')`, fID)
	eID, _ := eRes.LastInsertId()
	aRes, err := st1.DB.ExecContext(ctx, `
		INSERT INTO entry_annotations(user_id, entry_id, view_mode, quote_text, color, note, sync_seq)
		VALUES (1, ?, 'feed', 'text', 'yellow', 'legacy backfill note', 1)
	`, eID)
	if err != nil {
		t.Fatal(err)
	}
	aID, _ := aRes.LastInsertId()
	// Simulate upgrading a pre-baseline database that has not yet recorded version 1.
	if _, err := st1.DB.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = 1`); err != nil {
		t.Fatal(err)
	}
	st1.Close()

	for round := 0; round < 2; round++ {
		st2, err := db.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		anns, err := st2.ListEntryAnnotations(ctx, 1, eID)
		st2.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(anns) != 1 || anns[0].ID != aID || len(anns[0].Comments) != 1 || anns[0].Comments[0].Content != "legacy backfill note" {
			t.Fatalf("round %d expected 1 backfilled comment, got %+v", round, anns)
		}
	}

	// Verify chronological comment CRUD, cross-user isolation, search, and sync hydration via HTTP API.
	srv, store, adminTok, adminID, bobTok, _ := setupTwoUsersForPhaseD(t)
	feedRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'CommentFeed', 'https://example.com/c.xml')`, adminID)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := feedRes.LastInsertId()
	entryRes, err := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (?, ?, 'c-1', 'CommentEntry', '<p>alpha beta gamma</p>')`, adminID, feedID)
	if err != nil {
		t.Fatal(err)
	}
	entryID, _ := entryRes.LastInsertId()

	resp := doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/entries/%d/annotations", srv.URL, entryID), adminTok, map[string]any{
		"view_mode":  "feed",
		"quote_text": "alpha",
		"color":      "yellow",
		"note":       "first thought",
	})
	var ann db.EntryAnnotation
	_ = json.NewDecoder(resp.Body).Decode(&ann)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || len(ann.Comments) != 1 || ann.Comments[0].Content != "first thought" {
		t.Fatalf("expected 1 initial comment, got status=%d %+v", resp.StatusCode, ann)
	}

	resp = doBearerJSON(t, http.MethodPost, fmt.Sprintf("%s/api/annotations/%d/comments", srv.URL, ann.ID), adminTok, map[string]any{
		"content": "second thought",
	})
	var ann2 db.EntryAnnotation
	_ = json.NewDecoder(resp.Body).Decode(&ann2)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || len(ann2.Comments) != 2 || ann2.Comments[1].Content != "second thought" || ann2.Note != "second thought" || ann2.SyncSeq <= ann.SyncSeq {
		t.Fatalf("expected 2 chronological comments, got status=%d %+v", resp.StatusCode, ann2)
	}
	c2ID := ann2.Comments[1].ID

	// Cross-user isolation on comment endpoints
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, fmt.Sprintf("/api/annotations/%d/comments", ann.ID), map[string]string{"content": "hijack"}},
		{http.MethodPatch, fmt.Sprintf("/api/annotations/%d/comments/%d", ann.ID, c2ID), map[string]string{"content": "hijack"}},
		{http.MethodDelete, fmt.Sprintf("/api/annotations/%d/comments/%d", ann.ID, c2ID), nil},
	} {
		r2 := doBearerJSON(t, tc.method, srv.URL+tc.path, bobTok, tc.body)
		r2.Body.Close()
		if r2.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 for bob on %s %s, got %d", tc.method, tc.path, r2.StatusCode)
		}
	}

	// Search by historical comment content ("first") even though summary note is now "second thought"
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/annotations?q=first", adminTok, nil)
	var listRes struct {
		Annotations []db.EntryAnnotationItem `json:"annotations"`
		Total       int                      `json:"total"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || listRes.Total != 1 || len(listRes.Annotations) != 1 || len(listRes.Annotations[0].Comments) != 2 {
		t.Fatalf("expected search match with 2 comments, got status=%d %+v", resp.StatusCode, listRes)
	}

	// Edit second comment
	resp = doBearerJSON(t, http.MethodPatch, fmt.Sprintf("%s/api/annotations/%d/comments/%d", srv.URL, ann.ID, c2ID), adminTok, map[string]any{
		"content": "edited second thought",
	})
	var ann3 db.EntryAnnotation
	_ = json.NewDecoder(resp.Body).Decode(&ann3)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || ann3.Note != "edited second thought" || len(ann3.Comments) != 2 || ann3.Comments[1].Content != "edited second thought" {
		t.Fatalf("expected edited comment, got status=%d %+v", resp.StatusCode, ann3)
	}

	// Delete second comment -> summary note reverts cleanly to first comment
	resp = doBearerJSON(t, http.MethodDelete, fmt.Sprintf("%s/api/annotations/%d/comments/%d", srv.URL, ann.ID, c2ID), adminTok, nil)
	var ann4 db.EntryAnnotation
	_ = json.NewDecoder(resp.Body).Decode(&ann4)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(ann4.Comments) != 1 || ann4.Note != "first thought" {
		t.Fatalf("expected summary note reverted to first thought, got status=%d %+v", resp.StatusCode, ann4)
	}

	// Sync changes includes hydrated comments
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/changes?since_seq=0&include_content=false", adminTok, nil)
	var syncRes struct {
		Annotations []db.EntryAnnotation `json:"annotations"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&syncRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(syncRes.Annotations) != 1 || len(syncRes.Annotations[0].Comments) != 1 || syncRes.Annotations[0].Comments[0].Content != "first thought" {
		t.Fatalf("expected hydrated comments in sync/changes, got status=%d %+v", resp.StatusCode, syncRes)
	}
}

func TestFeedMarginNotesAndWorkspaceSettingsSync(t *testing.T) {
	ctx := context.Background()
	srv, store, adminTok, adminID, _, _ := setupTwoUsersForPhaseD(t)

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'MarginFeed', 'https://example.com/m.xml')`, adminID)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	// Feed margin_notes_mode validation and updates
	for _, mode := range []string{"on", "off", "global"} {
		resp := doBearerJSON(t, http.MethodPatch, fmt.Sprintf("%s/api/feeds/%d", srv.URL, feedID), adminTok, map[string]any{
			"margin_notes_mode": mode,
		})
		var updated db.Feed
		_ = json.NewDecoder(resp.Body).Decode(&updated)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || updated.MarginNotesMode != mode {
			t.Fatalf("expected margin_notes_mode=%q, got status=%d %+v", mode, resp.StatusCode, updated)
		}
	}
	resp := doBearerJSON(t, http.MethodPatch, fmt.Sprintf("%s/api/feeds/%d", srv.URL, feedID), adminTok, map[string]any{
		"margin_notes_mode": "invalid_mode",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid margin_notes_mode, got %d", resp.StatusCode)
	}

	// Baseline sync snapshot -> next poll with no settings changes omits settings
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/sync/changes?since_seq=0&include_content=false", adminTok, nil)
	var s0 struct {
		NextSeq  int64             `json:"next_seq"`
		Settings map[string]string `json:"settings"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&s0)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || s0.Settings["annotation_margin_notes"] != "false" || s0.Settings["annotation_display_mode"] != "popup" {
		t.Fatalf("expected initial settings with annotation_margin_notes=false and annotation_display_mode=popup, got status=%d %+v", resp.StatusCode, s0)
	}

	// Invalid Phase 2 settings must be rejected
	for _, bad := range []map[string]string{
		{"content_width": "400"},
		{"annotations_panel_width": "900"},
		{"collapsed_folder_ids": "null"},
		{"collapsed_folder_ids": "[-1]"},
		{"last_workspace_state": "null"},
		{"last_workspace_state": `{"scope":"bogus"}`},
	} {
		rBad := doBearerJSON(t, http.MethodPut, srv.URL+"/api/settings", adminTok, map[string]any{"settings": bad})
		rBad.Body.Close()
		if rBad.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for bad settings %+v, got %d", bad, rBad.StatusCode)
		}
	}

	// Valid Phase 2 settings update triggers incremental settings sync
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/settings", adminTok, map[string]any{
		"settings": map[string]string{
			"content_width":            "0",
			"start_page":               "last",
			"annotation_margin_notes":  "true",
			"annotations_panel_pinned": "true",
			"annotations_panel_width":  "360",
			"collapsed_folder_ids":     "[1,2]",
			"last_workspace_state":     `{"scope":"feed","target_id":1,"entry_id":2,"updated_at":123}`,
		},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid settings update failed: %d", resp.StatusCode)
	}

	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d&include_content=false", srv.URL, s0.NextSeq), adminTok, nil)
	var s1 struct {
		NextSeq  int64             `json:"next_seq"`
		Settings map[string]string `json:"settings"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&s1)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || s1.Settings == nil ||
		s1.Settings["content_width"] != "0" ||
		s1.Settings["start_page"] != "last" ||
		s1.Settings["annotation_margin_notes"] != "true" ||
		s1.Settings["annotation_display_mode"] != "sidebar" ||
		s1.Settings["annotations_panel_pinned"] != "true" ||
		s1.Settings["annotations_panel_width"] != "360" ||
		s1.Settings["collapsed_folder_ids"] != "[1,2]" {
		t.Fatalf("expected updated settings in sync/changes, got status=%d %+v", resp.StatusCode, s1)
	}

	// Subsequent poll with no changes omits settings
	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since_seq=%d&include_content=false", srv.URL, s1.NextSeq), adminTok, nil)
	var s2 struct {
		NextSeq  int64             `json:"next_seq"`
		Settings map[string]string `json:"settings"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&s2)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || s2.Settings != nil {
		t.Fatalf("expected nil settings when unchanged, got status=%d %+v", resp.StatusCode, s2.Settings)
	}
}
