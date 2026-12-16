package webdav

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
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
