package webdav

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

type mockWebDAVServer struct {
	mu       sync.Mutex
	user     string
	pass     string
	dirs     map[string]bool
	files    map[string]mockDAVEntry
	srv      *httptest.Server
	requests []string
}

type mockDAVEntry struct {
	data    []byte
	modTime time.Time
}

func newMockWebDAVServer(t *testing.T, user, pass string) *mockWebDAVServer {
	t.Helper()
	m := &mockWebDAVServer{
		user:  user,
		pass:  pass,
		dirs:  map[string]bool{"/": true, "/dav": true},
		files: make(map[string]mockDAVEntry),
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockWebDAVServer) checkAuth(r *http.Request) bool {
	if m.user == "" && m.pass == "" {
		return true
	}
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Basic ") {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(auth, "Basic "))
	if err != nil {
		return false
	}
	return string(raw) == m.user+":"+m.pass
}

func (m *mockWebDAVServer) handle(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(r) {
		w.Header().Set("WWW-Authenticate", `Basic realm="mockdav"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	cleanPath := "/" + strings.Trim(path.Clean("/"+r.URL.Path), "/")
	if cleanPath == "/." {
		cleanPath = "/"
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, r.Method+" "+cleanPath)

	switch r.Method {
	case "OPTIONS":
		w.Header().Set("Allow", "OPTIONS, PROPFIND, MKCOL, GET, PUT, DELETE")
		w.WriteHeader(http.StatusOK)
	case "MKCOL":
		if m.dirs[cleanPath] {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		parent := path.Dir(cleanPath)
		if parent != "/" && !m.dirs[parent] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		m.dirs[cleanPath] = true
		w.WriteHeader(http.StatusCreated)
	case "PROPFIND":
		if !m.dirs[cleanPath] {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		depth := r.Header.Get("Depth")
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
		dirHref := cleanPath
		if dirHref != "/" {
			dirHref += "/"
		}
		b.WriteString(fmt.Sprintf(`<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, xmlEscape(dirHref)))
		if depth != "0" {
			prefix := cleanPath
			if prefix != "/" {
				prefix += "/"
			}
			for fpath, ent := range m.files {
				if strings.HasPrefix(fpath, prefix) && !strings.Contains(strings.TrimPrefix(fpath, prefix), "/") {
					b.WriteString(fmt.Sprintf(
						`<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>%d</D:getcontentlength><D:getlastmodified>%s</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`,
						xmlEscape(fpath), len(ent.data), ent.modTime.UTC().Format(http.TimeFormat),
					))
				}
			}
		}
		b.WriteString(`</D:multistatus>`)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(b.String()))
	case http.MethodPut:
		parent := path.Dir(cleanPath)
		if parent != "/" && !m.dirs[parent] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		body, _ := io.ReadAll(r.Body)
		m.files[cleanPath] = mockDAVEntry{
			data:    body,
			modTime: time.Now().UTC(),
		}
		w.WriteHeader(http.StatusCreated)
	case http.MethodGet:
		ent, ok := m.files[cleanPath]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(ent.data)
	case http.MethodDelete:
		if _, ok := m.files[cleanPath]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(m.files, cleanPath)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func TestWebDAVBackupRotationAndRestoreProfileAndFull(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'alice', 'h', 'admin')`)

	dav := newMockWebDAVServer(t, "davuser", "davpass")

	// Save config & secret password
	if err := store.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"webdav_enabled":    "true",
		"webdav_url":        dav.srv.URL + "/dav",
		"webdav_username":   "davuser",
		"webdav_path":       "/backups/FeedWeir",
		"webdav_mode":       "profile",
		"webdav_keep_count": "2",
		"light_theme":       "warm-sand",
		"font_size":         "20",
	}); err != nil {
		t.Fatalf("UpdateSettingsForUser: %v", err)
	}
	if err := store.SetUserSecret(ctx, 1, db.SecretWebDAVPassword, "davpass"); err != nil {
		t.Fatal(err)
	}

	// Wrong password test must fail
	badClient, err := NewClient(ClientConfig{
		URL:          dav.srv.URL + "/dav",
		Username:     "davuser",
		Password:     "wrong",
		Path:         "/backups/FeedWeir",
		AllowPrivate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := badClient.TestConnection(ctx); err == nil {
		t.Fatalf("expected wrong WebDAV credentials to fail TestConnection")
	}

	// Valid connection test
	loaded, err := LoadUserConfig(ctx, store, 1, "", true)
	if err != nil {
		t.Fatal(err)
	}
	goodClient, err := NewClient(loaded.ClientCfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := goodClient.TestConnection(ctx); err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}

	// Seed folder, feed, tag, entry, annotation
	fldRes, _ := store.DB.ExecContext(ctx, `INSERT INTO folders(user_id, name) VALUES (1, 'News')`)
	fldID, _ := fldRes.LastInsertId()
	feedRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, folder_id, title, feed_url) VALUES (1, ?, 'ExampleFeed', 'https://example.com/rss')`, fldID)
	feedID, _ := feedRes.LastInsertId()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO tags(user_id, name, color) VALUES (1, 'MustRead', '#ef4444')`)
	eRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, is_read_later) VALUES (1, ?, 'g1', 'Post1', 1)`, feedID)
	eID, _ := eRes.LastInsertId()
	_, _ = store.CreateEntryAnnotation(ctx, 1, eID, db.EntryAnnotation{ViewMode: "feed", QuoteText: "important", Note: "remember"})

	// Run 2 profile backups and 1 full backup (total 3 -> rotation keeps 2!)
	res1, err := RunBackupForUser(ctx, store, 1, "alice", "profile", "", true)
	if err != nil || res1.Mode != "profile" {
		t.Fatalf("backup 1 failed: %+v err=%v", res1, err)
	}
	// Pre-seed two older backups in mock server so keep_count=2 rotates cleanly even inside same second
	dav.mu.Lock()
	dav.files["/dav/backups/FeedWeir/feedweir-profile-alice-u1-20250101-000001.json"] = mockDAVEntry{
		data: []byte(`{}`), modTime: time.Now().Add(-48 * time.Hour),
	}
	dav.mu.Unlock()

	resFull, err := RunBackupForUser(ctx, store, 1, "alice", "full", "", true)
	if err != nil || resFull.Mode != "full" || !strings.HasSuffix(resFull.Filename, ".zip") {
		t.Fatalf("full backup failed: %+v err=%v", resFull, err)
	}

	listed, err := ListBackupsForUser(ctx, store, 1, "alice", "", true)
	if err != nil {
		t.Fatalf("ListBackupsForUser: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("expected rotation keep_count=2 to leave 2 files, got %d (%+v)", len(listed), listed)
	}

	// Verify stored JSON profile never contains davpass
	dav.mu.Lock()
	profBytes := dav.files["/dav/backups/FeedWeir/"+res1.Filename].data
	dav.mu.Unlock()
	if strings.Contains(string(profBytes), "davpass") {
		t.Fatalf("WebDAV password leaked into uploaded profile JSON")
	}

	// Mutate local user state (change theme/font, soft-unsubscribe feed, delete tag), then restore from BOTH full ZIP and profile JSON
	_ = store.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"light_theme": "pure-white",
		"font_size":   "14",
	})
	_ = store.UnsubscribeFeedKeepData(ctx, 1, feedID)
	_, _ = store.DB.ExecContext(ctx, `DELETE FROM tags WHERE user_id = 1`)

	summary, err := RestoreBackupForUser(ctx, store, 1, "alice", resFull.Filename, "", true)
	if err != nil {
		t.Fatalf("RestoreBackupForUser (full): %v", err)
	}
	if summary.RestoredFeeds != 1 || summary.RestoredTags != 1 || summary.RestoredSettings == 0 {
		t.Fatalf("unexpected restore summary (full): %+v", summary)
	}

	// Re-mutate and restore from lightweight profile JSON (when still present; re-create a profile backup first)
	profUploadRes, err := RunBackupForUser(ctx, store, 1, "alice", "profile", "", true)
	if err != nil {
		t.Fatalf("RunBackupForUser profile 2: %v", err)
	}
	_ = store.UpdateSettingsForUser(ctx, 1, false, map[string]string{"font_size": "15"})
	_ = store.UnsubscribeFeedKeepData(ctx, 1, feedID)
	profRestoreSum, err := RestoreBackupForUser(ctx, store, 1, "alice", profUploadRes.Filename, "", true)
	if err != nil {
		t.Fatalf("RestoreBackupForUser (profile): %v", err)
	}
	if profRestoreSum.Mode != "profile" || profRestoreSum.RestoredFeeds != 1 {
		t.Fatalf("unexpected restore summary (profile): %+v", profRestoreSum)
	}

	restoredSettings, _ := store.GetUserSettings(ctx, 1)
	if restoredSettings["light_theme"] != "warm-sand" || restoredSettings["font_size"] != "20" {
		t.Fatalf("expected user settings restored, got light_theme=%s font_size=%s", restoredSettings["light_theme"], restoredSettings["font_size"])
	}
	// Verify current WebDAV password remained untouched
	pwdStill, _ := store.GetUserSecret(ctx, 1, db.SecretWebDAVPassword)
	if pwdStill != "davpass" {
		t.Fatalf("expected WebDAV password untouched during restore")
	}
}

func TestParsePropfindChunkedXMLAndCleanBaseURL(t *testing.T) {
	c, err := NewClient(ClientConfig{
		URL:          "https://dav.example.com/dav/?foo=1#frag",
		Path:         "/FeedWeir",
		AllowPrivate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.targetDirURL(); got != "https://dav.example.com/dav/FeedWeir/" {
		t.Fatalf("expected clean targetDirURL without query/fragment, got %q", got)
	}

	rawXML := []byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
  <D:response>
    <D:href>
      /dav/FeedWeir/feedweir-profile-alice-u1-20260102-030405.json
    </D:href>
    <D:propstat><D:prop>
      <D:resourcetype/>
      <D:getcontentlength>12<!-- chunk -->345</D:getcontentlength>
      <D:getlastmodified>  Fri, 02 Jan<!-- split --> 2026 03:04:05 GMT  </D:getlastmodified>
    </D:prop></D:propstat>
  </D:response>
</D:multistatus>`)

	files, err := parsePropfindResponses(rawXML)
	if err != nil {
		t.Fatalf("parsePropfindResponses failed: %v", err)
	}
	if len(files) != 1 || files[0].Size != 12345 || files[0].ModifiedAt.IsZero() {
		t.Fatalf("expected chunked XML parsed accurately (size=12345, valid ModifiedAt), got %+v", files)
	}
}

func TestFullZIPCrossContainerDeepRestoreAndIdempotency(t *testing.T) {
	ctx := context.Background()
	srcStore, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer srcStore.Close()
	_, _ = srcStore.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'alice', 'h', 'admin')`)

	dav := newMockWebDAVServer(t, "davuser", "davpass")
	if err := srcStore.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"webdav_enabled":     "true",
		"webdav_url":         dav.srv.URL + "/dav",
		"webdav_username":    "davuser",
		"webdav_path":        "/backups/FeedWeir",
		"webdav_mode":        "full",
		"webdav_asset_scope": "protected",
		"webdav_keep_count":  "5",
		"font_size":          "19",
	}); err != nil {
		t.Fatal(err)
	}
	if err := srcStore.SetUserSecret(ctx, 1, db.SecretWebDAVPassword, "davpass"); err != nil {
		t.Fatal(err)
	}

	fldRes, _ := srcStore.DB.ExecContext(ctx, `INSERT INTO folders(user_id, name) VALUES (1, 'Tech')`)
	fldID, _ := fldRes.LastInsertId()
	fRes, err := srcStore.DB.ExecContext(ctx, `
		INSERT INTO feeds(user_id, folder_id, title, feed_url, site_url, auto_fulltext, use_proxy, default_view, margin_notes_mode, is_pinned, refresh_interval_min, scraper_selector, user_agent)
		VALUES (1, ?, 'DeepBlog', 'https://example.com/deep.xml', 'https://example.com', 1, 1, 'fulltext', 'on', 1, 45, 'article.main', 'CustomAgent/1.0')
	`, fldID)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()
	tRes, _ := srcStore.DB.ExecContext(ctx, `INSERT INTO tags(user_id, name, color) VALUES (1, 'DeepTag', '#10b981')`)
	tagID, _ := tRes.LastInsertId()

	protRel := db.BuildFeedAssetDir(feedID, "DeepBlog") + "/" + strings.Repeat("a", 64) + ".png"
	unprotRel := db.BuildFeedAssetDir(feedID, "DeepBlog") + "/" + strings.Repeat("b", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(srcStore.AssetsDir, filepath.Dir(protRel)), 0o755)
	_ = os.WriteFile(filepath.Join(srcStore.AssetsDir, protRel), []byte("PROT-PNG"), 0o644)
	_ = os.WriteFile(filepath.Join(srcStore.AssetsDir, unprotRel), []byte("UNPROT-PNG"), 0o644)

	now := time.Now().UTC()
	e1Res, err := srcStore.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, author, summary, content_html, fulltext_html, has_fulltext, thumbnail_url, is_read_later, is_media_archived, is_media_pinned, published_at)
		VALUES (1, ?, 'DeepBlog', 'deep-g1', 'ProtectedDeepEntry', 'https://example.com/p1', 'Alice', 'DeepSummary', ?, '<p>FulltextDeepBodyUniqueToken</p>', 1, ?, 1, 1, 1, ?)
	`, feedID, `<p>Quote paragraph here.</p><img src="/api/media/asset/`+protRel+`">`, "/api/media/asset/"+protRel, now)
	if err != nil {
		t.Fatal(err)
	}
	e1ID, _ := e1Res.LastInsertId()
	_, _ = srcStore.DB.ExecContext(ctx, `INSERT INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, e1ID, tagID)

	// Unprotected entry (content still backed up, unprotected image skipped under asset_scope=protected)
	_, err = srcStore.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, content_html, is_read_later, is_media_archived, published_at)
		VALUES (1, ?, 'DeepBlog', 'deep-g2', 'NormalDeepEntry', ?, 0, 1, ?)
	`, feedID, `<p>Normal body</p><img src="/api/media/asset/`+unprotRel+`">`, now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}

	// Orphan saved entry (feed_id IS NULL)
	_, err = srcStore.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, content_html, is_read_later, published_at)
		VALUES (1, NULL, 'OldRemovedFeed', 'orphan-g3', 'OrphanSavedEntry', 'https://example.com/orphan', '<p>Orphan body</p>', 1, ?)
	`, now.Add(-2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}

	ann, err := srcStore.CreateEntryAnnotation(ctx, 1, e1ID, db.EntryAnnotation{
		ViewMode:  "feed",
		QuoteText: "Quote paragraph here.",
		Color:     "green",
		Note:      "First thought",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srcStore.CreateAnnotationComment(ctx, 1, ann.ID, "Second chronological note"); err != nil {
		t.Fatal(err)
	}

	backupRes, err := RunBackupForUserWithOptions(ctx, srcStore, 1, "alice", BackupOptions{ModeOverride: "full"}, "", true)
	if err != nil {
		t.Fatalf("RunBackupForUserWithOptions(full): %v", err)
	}

	// Restore into brand-new Container B
	dstStore, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dstStore.Close()
	_, _ = dstStore.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'alice', 'h2', 'admin')`)
	_ = dstStore.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"webdav_url":      dav.srv.URL + "/dav",
		"webdav_username": "davuser",
		"webdav_path":     "/backups/FeedWeir",
	})
	_ = dstStore.SetUserSecret(ctx, 1, db.SecretWebDAVPassword, "davpass")

	sum1, err := RestoreBackupForUserWithRole(ctx, dstStore, 1, "alice", backupRes.Filename, false, "", true)
	if err != nil {
		t.Fatalf("RestoreBackupForUserWithRole(full): %v", err)
	}
	if sum1.RestoredEntries != 3 || sum1.RestoredAnnotations != 1 || sum1.RestoredAssets != 1 || sum1.RestoredTags != 1 {
		t.Fatalf("unexpected deep restore summary: %+v", sum1)
	}

	// Verify feed preferences preserved
	var autoFT, useProxy, isPinned, refreshMin int
	var defView, marginMode, selector, ua string
	if err := dstStore.DB.QueryRowContext(ctx, `
		SELECT auto_fulltext, use_proxy, default_view, margin_notes_mode, is_pinned, refresh_interval_min, scraper_selector, user_agent
		FROM feeds WHERE user_id = 1 AND feed_url = 'https://example.com/deep.xml'
	`).Scan(&autoFT, &useProxy, &defView, &marginMode, &isPinned, &refreshMin, &selector, &ua); err != nil {
		t.Fatalf("query restored feed: %v", err)
	}
	if autoFT != 1 || useProxy != 1 || defView != "fulltext" || marginMode != "on" || isPinned != 1 || refreshMin != 45 || selector != "article.main" || ua != "CustomAgent/1.0" {
		t.Fatalf("feed preferences not restored cleanly: autoFT=%d proxy=%d view=%q margin=%q pin=%d min=%d sel=%q ua=%q",
			autoFT, useProxy, defView, marginMode, isPinned, refreshMin, selector, ua)
	}

	// Verify protected asset restored & unprotected asset omitted under asset_scope=protected
	protBytes, err := os.ReadFile(filepath.Join(dstStore.AssetsDir, filepath.FromSlash(protRel)))
	if err != nil || string(protBytes) != "PROT-PNG" {
		t.Fatalf("expected protected asset restored, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dstStore.AssetsDir, filepath.FromSlash(unprotRel))); !os.IsNotExist(err) {
		t.Fatalf("expected unprotected asset omitted under protected scope")
	}

	// Verify FTS5 & sync_seq & annotation comment timeline
	var ftsCnt int
	if err := dstStore.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'FulltextDeepBodyUniqueToken'`).Scan(&ftsCnt); err != nil || ftsCnt != 1 {
		t.Fatalf("expected FTS5 indexed restored entry, got cnt=%d err=%v", ftsCnt, err)
	}
	var seqVal int64
	_ = dstStore.DB.QueryRowContext(ctx, `SELECT sync_seq FROM entries WHERE guid = 'deep-g1'`).Scan(&seqVal)
	if seqVal <= 0 {
		t.Fatalf("expected sync_seq > 0 for restored entry")
	}
	var orphanFeedNull bool
	_ = dstStore.DB.QueryRowContext(ctx, `SELECT feed_id IS NULL FROM entries WHERE guid = 'orphan-g3'`).Scan(&orphanFeedNull)
	if !orphanFeedNull {
		t.Fatalf("expected orphan saved entry restored with feed_id IS NULL")
	}
	allAnns, err := dstStore.ListAllAnnotationsForUser(ctx, 1)
	if err != nil || len(allAnns) != 1 || len(allAnns[0].Comments) != 2 {
		t.Fatalf("expected 1 annotation with 2 comments restored, got %+v err=%v", allAnns, err)
	}
	// Verify HTML still keeps /api/media/asset/ URL intact after sanitization
	var restoredContent string
	_ = dstStore.DB.QueryRowContext(ctx, `SELECT content_html FROM entries WHERE guid = 'deep-g1'`).Scan(&restoredContent)
	if !strings.Contains(restoredContent, "/api/media/asset/"+protRel) {
		t.Fatalf("expected /api/media/asset path preserved in sanitized content_html, got %q", restoredContent)
	}

	// Second restore must be idempotent (0 new entries/annotations/assets/tags)
	sum2, err := RestoreBackupForUserWithRole(ctx, dstStore, 1, "alice", backupRes.Filename, false, "", true)
	if err != nil {
		t.Fatalf("second idempotent restore failed: %v", err)
	}
	if sum2.RestoredEntries != 0 || sum2.RestoredAnnotations != 0 || sum2.RestoredAssets != 0 || sum2.RestoredTags != 0 {
		t.Fatalf("expected idempotent second restore with 0 additions, got %+v", sum2)
	}
}

func TestWebDAVAssetScopeSlimming(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'alice', 'h', 'admin')`)
	dav := newMockWebDAVServer(t, "u", "p")
	_ = store.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"webdav_url":      dav.srv.URL + "/dav",
		"webdav_username": "u",
		"webdav_path":     "/davtest",
	})
	_ = store.SetUserSecret(ctx, 1, db.SecretWebDAVPassword, "p")

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'F', 'https://example.com/rss')`)
	feedID, _ := fRes.LastInsertId()
	protRel := "aa/" + strings.Repeat("1", 64) + ".png"
	unprotRel := "bb/" + strings.Repeat("2", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, "aa"), 0o755)
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, "bb"), 0o755)
	_ = os.WriteFile(filepath.Join(store.AssetsDir, protRel), []byte("p"), 0o644)
	_ = os.WriteFile(filepath.Join(store.AssetsDir, unprotRel), []byte("u"), 0o644)
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read_later) VALUES (1, ?, 'g1', 'P', ?, 1)`, feedID, `<img src="/api/media/asset/`+protRel+`">`)
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read_later) VALUES (1, ?, 'g2', 'U', ?, 0)`, feedID, `<img src="/api/media/asset/`+unprotRel+`">`)

	resNone, err := RunBackupForUserWithOptions(ctx, store, 1, "alice", BackupOptions{ModeOverride: "full", AssetScopeOverride: "none"}, "", true)
	if err != nil {
		t.Fatal(err)
	}
	resAll, err := RunBackupForUserWithOptions(ctx, store, 1, "alice", BackupOptions{ModeOverride: "full", AssetScopeOverride: "all"}, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if resAll.SizeBytes <= resNone.SizeBytes {
		t.Fatalf("expected asset_scope=all (%d) > asset_scope=none (%d)", resAll.SizeBytes, resNone.SizeBytes)
	}
}

func TestAdminDBSnapshotBackupAndBootRestore(t *testing.T) {
	ctx := context.Background()
	srcStore, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer srcStore.Close()
	_, _ = srcStore.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h', 'admin')`)
	fRes, _ := srcStore.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'SnapFeed', 'https://example.com/snap.xml')`)
	fid, _ := fRes.LastInsertId()
	_, _ = srcStore.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title) VALUES (1, ?, 'db-g1', 'DBSnapshotEntryTitle')`, fid)

	dav := newMockWebDAVServer(t, "u", "p")
	_ = srcStore.UpdateSettingsForUser(ctx, 1, true, map[string]string{
		"webdav_url":      dav.srv.URL + "/dav",
		"webdav_username": "u",
		"webdav_path":     "/davdb",
	})
	_ = srcStore.SetUserSecret(ctx, 1, db.SecretWebDAVPassword, "p")

	// Non-admin blocked from db mode backup
	if _, err := RunBackupForUserWithOptions(ctx, srcStore, 1, "admin", BackupOptions{ModeOverride: "db", IsAdmin: false}, "", true); err == nil {
		t.Fatalf("expected non-admin db backup rejected")
	}
	resDB, err := RunBackupForUserWithOptions(ctx, srcStore, 1, "admin", BackupOptions{ModeOverride: "db", IsAdmin: true}, "", true)
	if err != nil {
		t.Fatalf("admin db backup failed: %v", err)
	}
	if resDB.Mode != "db" || !strings.HasPrefix(resDB.Filename, "feedweir-db-") {
		t.Fatalf("unexpected db backup result: %+v", resDB)
	}

	// Upload a corrupt db zip too and verify rejected without staging
	corruptName := "feedweir-db-admin-u1-20260101-000001.zip"
	var badBuf bytes.Buffer
	zw := zip.NewWriter(&badBuf)
	fw, _ := zw.Create("feedweir.db")
	_, _ = fw.Write([]byte("corrupt bytes"))
	_ = zw.Close()
	dav.mu.Lock()
	dav.files["/dav/davdb/"+corruptName] = mockDAVEntry{data: badBuf.Bytes(), modTime: time.Now().UTC()}
	dav.mu.Unlock()

	dstDir := t.TempDir()
	dstStore, err := db.Open(dstDir)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = dstStore.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'admin', 'h2', 'admin')`)
	_ = dstStore.UpdateSettingsForUser(ctx, 1, true, map[string]string{
		"webdav_url":      dav.srv.URL + "/dav",
		"webdav_username": "u",
		"webdav_path":     "/davdb",
	})
	_ = dstStore.SetUserSecret(ctx, 1, db.SecretWebDAVPassword, "p")

	// Corrupt ZIP must fail without writing PendingRestoreFilename
	if _, err := RestoreBackupForUserWithRole(ctx, dstStore, 1, "admin", corruptName, true, "", true); err == nil {
		t.Fatalf("expected corrupt db zip rejected")
	}
	if _, err := os.Stat(filepath.Join(dstDir, db.PendingRestoreFilename)); !os.IsNotExist(err) {
		t.Fatalf("corrupt db zip must not leave pending restore file")
	}

	// Non-admin blocked from db restore
	if _, err := RestoreBackupForUserWithRole(ctx, dstStore, 1, "admin", resDB.Filename, false, "", true); err == nil {
		t.Fatalf("expected non-admin db restore rejected")
	}

	// Admin restore stages PendingRestoreFilename cleanly
	sum, err := RestoreBackupForUserWithRole(ctx, dstStore, 1, "admin", resDB.Filename, true, "", true)
	if err != nil {
		t.Fatalf("admin db restore failed: %v", err)
	}
	if !sum.RestartRequired || sum.Mode != "db" || sum.StagedPath != db.PendingRestoreFilename {
		t.Fatalf("unexpected db restore summary: %+v", sum)
	}
	_ = dstStore.Close()

	// Reopening applies pending restore automatically
	reopened, err := db.Open(dstDir)
	if err != nil {
		t.Fatalf("reopen after staged restore: %v", err)
	}
	defer reopened.Close()
	var gotTitle string
	if err := reopened.DB.QueryRowContext(ctx, `SELECT title FROM entries WHERE guid = 'db-g1'`).Scan(&gotTitle); err != nil || gotTitle != "DBSnapshotEntryTitle" {
		t.Fatalf("expected restored entry after reboot, got %q err=%v", gotTitle, err)
	}
}

func TestFullZIPRestoreRejectsZipSlipAssets(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'alice', 'h', 'admin')`)

	dav := newMockWebDAVServer(t, "u", "p")
	_ = store.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"webdav_url":      dav.srv.URL + "/dav",
		"webdav_username": "u",
		"webdav_path":     "/dav",
	})
	_ = store.SetUserSecret(ctx, 1, db.SecretWebDAVPassword, "p")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mf, _ := zw.Create("metadata.json")
	_, _ = mf.Write([]byte(`{"settings":{},"folders":[],"feeds":[],"tags":[],"entries":[],"annotations":[]}`))
	evil, _ := zw.Create("assets/../../evil.txt")
	_, _ = evil.Write([]byte("pwned"))
	unreferencedRel := "aa/" + strings.Repeat("d", 64) + ".png"
	unref, _ := zw.Create("assets/" + unreferencedRel)
	_, _ = unref.Write([]byte("unreferenced-payload"))
	_ = zw.Close()

	zipName := "feedweir-full-alice-u1-20260101-000001.zip"
	dav.mu.Lock()
	dav.dirs["/dav/dav"] = true
	dav.files["/dav/dav/"+zipName] = mockDAVEntry{data: buf.Bytes(), modTime: time.Now().UTC()}
	dav.mu.Unlock()

	sum, err := RestoreBackupForUserWithRole(ctx, store, 1, "alice", zipName, false, "", true)
	if err != nil {
		t.Fatalf("restore should safely ignore invalid asset entries without error, got %v", err)
	}
	if sum.RestoredAssets != 0 {
		t.Fatalf("expected 0 assets restored for traversal/unreferenced paths, got %d", sum.RestoredAssets)
	}
	evilTarget := filepath.Clean(filepath.Join(store.AssetsDir, "../../evil.txt"))
	if _, err := os.Stat(evilTarget); !os.IsNotExist(err) {
		t.Fatalf("zip-slip path wrote file outside AssetsDir!")
	}
	if _, err := os.Stat(filepath.Join(store.AssetsDir, filepath.FromSlash(unreferencedRel))); !os.IsNotExist(err) {
		t.Fatalf("expected unreferenced asset to not be extracted")
	}

	// Empty ZIP (missing metadata.json and subscriptions.opml) must error cleanly
	var emptyBuf bytes.Buffer
	ezw := zip.NewWriter(&emptyBuf)
	readmeF, _ := ezw.Create("README.txt")
	_, _ = readmeF.Write([]byte("only readme"))
	_ = ezw.Close()
	emptyName := "feedweir-full-alice-u1-20260101-000002.zip"
	dav.mu.Lock()
	dav.files["/dav/dav/"+emptyName] = mockDAVEntry{data: emptyBuf.Bytes(), modTime: time.Now().UTC()}
	dav.mu.Unlock()
	if _, err := RestoreBackupForUserWithRole(ctx, store, 1, "alice", emptyName, false, "", true); err == nil {
		t.Fatalf("expected empty full zip without metadata/opml to fail")
	}
}

func TestWebDAVClientUsesProxyValidationAndRedactsSecrets(t *testing.T) {
	if _, err := NewClient(ClientConfig{
		URL:          "https://nonexistent-dav-domain-test.example/dav",
		AllowPrivate: false,
	}); err == nil {
		t.Fatalf("expected direct NewClient without proxy to fail DNS lookup")
	}
	if _, err := NewClient(ClientConfig{
		URL:          "https://nonexistent-dav-domain-test.example/dav",
		ProxyURL:     "http://127.0.0.1:7890",
		AllowPrivate: false,
	}); err != nil {
		t.Fatalf("expected NewClient with proxy to defer public FQDN DNS lookup to proxy, got %v", err)
	}

	// Verify proxy credentials never leak into error strings or persisted last_error
	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'alice', 'h', 'user')`)
	_ = store.UpdateSettingsForUser(ctx, 1, false, map[string]string{
		"webdav_url":      "https://dav.example.com/dav",
		"webdav_username": "u",
	})
	_, bErr := RunBackupForUserWithOptions(ctx, store, 1, "alice", BackupOptions{ModeOverride: "profile"}, "http://proxyuser:supersecretpass@127.0.0.1:1", true)
	if bErr == nil {
		t.Fatalf("expected unreachable proxy backup to fail")
	}
	if strings.Contains(bErr.Error(), "supersecretpass") {
		t.Fatalf("proxy password leaked into returned error: %q", bErr.Error())
	}
	cfg, _ := LoadUserConfig(ctx, store, 1, "", true)
	if strings.Contains(cfg.View.LastError, "supersecretpass") {
		t.Fatalf("proxy password leaked into stored LastError: %q", cfg.View.LastError)
	}
}
