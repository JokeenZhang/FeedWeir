package siyuan

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

func TestSyncEntryCreateUnchangedIncrementalUpdateAndRecreate(t *testing.T) {
	var mu sync.Mutex
	docs := make(map[string]string)
	appended := make(map[string][]string)
	attrs := make(map[string]map[string]string)
	uploaded := 0
	var lastAuth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		lastAuth = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/asset/upload":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				_, _ = w.Write([]byte(`{"code":-1,"msg":"bad multipart"}`))
				return
			}
			fhs := r.MultipartForm.File["file[]"]
			if len(fhs) == 0 {
				_, _ = w.Write([]byte(`{"code":-1,"msg":"no file"}`))
				return
			}
			mu.Lock()
			uploaded++
			mu.Unlock()
			name := fhs[0].Filename
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"msg":  "",
				"data": map[string]any{
					"succMap": map[string]string{name: "assets/" + name},
				},
			})
		case "/api/filetree/createDocWithMd":
			var body struct {
				Notebook string `json:"notebook"`
				Path     string `json:"path"`
				Markdown string `json:"markdown"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			docID := "doc-" + strings.ReplaceAll(body.Path, "/", "_")
			mu.Lock()
			docs[docID] = body.Markdown
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "", "data": docID})
		case "/api/attr/setBlockAttrs":
			var body struct {
				ID    string            `json:"id"`
				Attrs map[string]string `json:"attrs"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			attrs[body.ID] = body.Attrs
			mu.Unlock()
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":null}`))
		case "/api/attr/getBlockAttrs":
			var body struct {
				ID string `json:"id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			_, ok := docs[body.ID]
			mu.Unlock()
			if ok {
				_, _ = w.Write([]byte(`{"code":0,"msg":"","data":{}}`))
			} else {
				_, _ = w.Write([]byte(`{"code":-1,"msg":"not found","data":null}`))
			}
		case "/api/block/appendBlock":
			var body struct {
				ParentID string `json:"parentID"`
				Data     string `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			appended[body.ParentID] = append(appended[body.ParentID], body.Data)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Seed local offline image under AssetsDir.
	assetDir := filepath.Join(store.AssetsDir, "ab")
	_ = os.MkdirAll(assetDir, 0o755)
	_ = os.WriteFile(filepath.Join(assetDir, "sample.png"), []byte("pngdata"), 0o644)

	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'h', 'admin')`)
	var aliceID int64
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'alice'`).Scan(&aliceID)
	_, _ = store.SaveSiYuanConfig(ctx, aliceID, db.SiYuanConfig{
		Enabled:      true,
		BaseURL:      srv.URL,
		NotebookID:   "nb-1",
		PathPrefix:   "/FeedWeir",
		UploadAssets: true,
	})
	_ = store.SetUserSecret(ctx, aliceID, db.SecretSiYuanAPIToken, "secret-token-123")

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'Blog', 'https://blog.example.com/rss')`, aliceID)
	feedID, _ := fRes.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, url, content_html, published_at, is_read_later)
		VALUES (?, ?, 'e1', 'SQLite 笔记', 'https://blog.example.com/1', '<p>正文内容</p><p><img src="/api/media/asset/ab/sample.png" alt="pic"/></p>', ?, 1)
	`, aliceID, feedID, time.Now().UTC())
	entryID, _ := eRes.LastInsertId()

	// 1. First sync creates doc, uploads asset, and sets custom attrs.
	res1, err := SyncEntry(ctx, store, true, aliceID, entryID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res1.Status != "created" || res1.UploadedAssets != 1 {
		t.Fatalf("expected created with 1 uploaded asset, got %+v", res1)
	}
	mu.Lock()
	if lastAuth != "Token secret-token-123" {
		mu.Unlock()
		t.Fatalf("unexpected Authorization header: %q", lastAuth)
	}
	createdMd := docs[res1.DocID]
	mu.Unlock()
	if !strings.Contains(createdMd, "assets/ab-sample.png") || attrs[res1.DocID]["custom-feedweir-entry-id"] == "" {
		t.Fatalf("expected asset link rewritten and custom attrs set, md=%q attrs=%+v", createdMd, attrs[res1.DocID])
	}

	// 2. Second non-force sync without changes returns unchanged.
	res2, err := SyncEntry(ctx, store, true, aliceID, entryID, false)
	if err != nil || res2.Status != "unchanged" {
		t.Fatalf("expected unchanged, got %+v err=%v", res2, err)
	}

	// 3. Adding an annotation triggers incremental append preserving docID.
	if _, err := store.CreateEntryAnnotation(ctx, aliceID, entryID, db.EntryAnnotation{
		ViewMode:  "feed",
		QuoteText: "正文内容",
		Note:      "这条很关键",
	}); err != nil {
		t.Fatal(err)
	}
	res3, err := SyncEntry(ctx, store, true, aliceID, entryID, false)
	if err != nil || res3.Status != "updated" || res3.DocID != res1.DocID {
		t.Fatalf("expected incremental update preserving docID, got %+v err=%v", res3, err)
	}
	mu.Lock()
	appList := appended[res1.DocID]
	mu.Unlock()
	if len(appList) != 1 || !strings.Contains(appList[0], "这条很关键") || !strings.Contains(appList[0], "SQLite 笔记") {
		t.Fatalf("expected appended block containing both title metadata and annotation, got %+v", appList)
	}

	// 3b. Calling force=true when remote doc exists and contentHash matches must return unchanged without duplicating block.
	res3b, err := SyncEntry(ctx, store, true, aliceID, entryID, true)
	if err != nil || res3b.Status != "unchanged" {
		t.Fatalf("expected force sync on unchanged existing doc to return unchanged, got %+v err=%v", res3b, err)
	}
	mu.Lock()
	appLenAfterForce := len(appended[res1.DocID])
	mu.Unlock()
	if appLenAfterForce != 1 {
		t.Fatalf("expected no duplicate append block, got %d", appLenAfterForce)
	}

	// 4. Deleting the remote doc causes next sync to recreate cleanly.
	mu.Lock()
	delete(docs, res1.DocID)
	mu.Unlock()
	res4, err := SyncEntry(ctx, store, true, aliceID, entryID, true)
	if err != nil || res4.Status != "created" {
		t.Fatalf("expected recreate after remote delete, got %+v err=%v", res4, err)
	}
}

func TestNormalizePathPrefix(t *testing.T) {
	if p, err := NormalizePathPrefix(""); err != nil || p != "/FeedWeir" {
		t.Fatalf("expected default /FeedWeir, got %q %v", p, err)
	}
	if p, err := NormalizePathPrefix("Notes/RSS/"); err != nil || p != "/Notes/RSS" {
		t.Fatalf("expected /Notes/RSS, got %q %v", p, err)
	}
	if _, err := NormalizePathPrefix("/Notes/../Secret"); err == nil {
		t.Fatal("expected traversal rejected")
	}
}

func TestSyncEntryConcurrentAndNoRedirect(t *testing.T) {
	var mu sync.Mutex
	createCalls := 0
	docs := make(map[string]string)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/filetree/createDocWithMd":
			time.Sleep(80 * time.Millisecond)
			mu.Lock()
			createCalls++
			id := "doc-once"
			docs[id] = "md"
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "", "data": id})
		case "/api/attr/setBlockAttrs":
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":null}`))
		case "/api/attr/getBlockAttrs":
			mu.Lock()
			_, ok := docs["doc-once"]
			mu.Unlock()
			if ok {
				_, _ = w.Write([]byte(`{"code":0,"msg":"","data":{}}`))
			} else {
				_, _ = w.Write([]byte(`{"code":-1,"msg":"not found","data":null}`))
			}
		case "/redirect":
			http.Redirect(w, r, "/api/notebook/lsNotebooks", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'h', 'admin')`)
	var aliceID int64
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'alice'`).Scan(&aliceID)
	_, _ = store.SaveSiYuanConfig(ctx, aliceID, db.SiYuanConfig{
		Enabled:    true,
		BaseURL:    srv.URL,
		NotebookID: "nb-1",
		PathPrefix: "/FeedWeir",
	})
	_ = store.SetUserSecret(ctx, aliceID, db.SecretSiYuanAPIToken, "tok")
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'Blog', 'https://blog.example.com/rss')`, aliceID)
	feedID, _ := fRes.LastInsertId()
	eRes, _ := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html, published_at, is_read_later) VALUES (?, ?, 'c1', 'Concurrent', '<p>hi</p>', ?, 1)`, aliceID, feedID, time.Now().UTC())
	entryID, _ := eRes.LastInsertId()

	var wg sync.WaitGroup
	errs := make([]error, 2)
	results := make([]*SyncResult, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = SyncEntry(ctx, store, true, aliceID, entryID, false)
		}(i)
	}
	wg.Wait()
	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent sync %d failed: %v", i, errs[i])
		}
	}
	mu.Lock()
	gotCalls := createCalls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("expected exactly 1 CreateDocWithMd call under concurrency, got %d (results=%+v, %+v)", gotCalls, results[0], results[1])
	}

	// Verify 302 redirects are not followed by SiYuan client.
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/api/notebook/lsNotebooks", http.StatusFound)
	}))
	defer redirSrv.Close()
	redirClient, err := NewClient(redirSrv.URL, "tok", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := redirClient.ListNotebooks(ctx); err == nil {
		t.Fatal("expected SiYuan client not to follow 302 redirect")
	}
}

func TestSyncEntryUploadsPercentEncodedUnicodeFeedAssets(t *testing.T) {
	var mu sync.Mutex
	var uploadedNames []string
	var createdMarkdown string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/asset/upload":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				_, _ = w.Write([]byte(`{"code":-1,"msg":"bad multipart"}`))
				return
			}
			fhs := r.MultipartForm.File["file[]"]
			if len(fhs) == 0 {
				_, _ = w.Write([]byte(`{"code":-1,"msg":"no file"}`))
				return
			}
			name := fhs[0].Filename
			mu.Lock()
			uploadedNames = append(uploadedNames, name)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"msg":  "",
				"data": map[string]any{
					"succMap": map[string]string{name: "assets/" + name},
				},
			})
		case "/api/filetree/createDocWithMd":
			var body struct {
				Markdown string `json:"markdown"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			createdMarkdown = body.Markdown
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "", "data": "doc-unicode-1"})
		case "/api/attr/setBlockAttrs":
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":null}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	const unicodeDir = "feed-1_网页剪藏"
	const imgFile = "120b27e97f944521ef2e6c510f3c54e46ec33357ae09295a0e02104c719c5745.png"
	assetDir := filepath.Join(store.AssetsDir, unicodeDir)
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetDir, imgFile), []byte("fakepngdata"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'h', 'admin')`)
	var aliceID int64
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'alice'`).Scan(&aliceID)
	_, _ = store.SaveSiYuanConfig(ctx, aliceID, db.SiYuanConfig{
		Enabled:      true,
		BaseURL:      srv.URL,
		NotebookID:   "nb-1",
		PathPrefix:   "/FeedWeir",
		UploadAssets: true,
	})
	_ = store.SetUserSecret(ctx, aliceID, db.SecretSiYuanAPIToken, "tok")
	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, '网页剪藏', 'feedweir://clipper')`, aliceID)
	feedID, _ := fRes.LastInsertId()

	// Include both a valid Unicode feed asset path (percent-encoded by html-to-markdown/v2) and a traversal attempt.
	html := `<p><img src="/api/media/asset/` + unicodeDir + `/` + imgFile + `" alt="图1"/></p>` +
		`<p><img src="/api/media/asset/..%2F..%2Fetc/passwd" alt="bad"/></p>`
	eRes, _ := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, published_at, is_read_later)
		VALUES (?, ?, 'u1', 'Unicode Asset', ?, ?, 1)
	`, aliceID, feedID, html, time.Now().UTC())
	entryID, _ := eRes.LastInsertId()

	res, err := SyncEntry(ctx, store, true, aliceID, entryID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.UploadedAssets != 1 {
		t.Fatalf("expected exactly 1 uploaded asset, got %+v", res)
	}
	mu.Lock()
	names := append([]string(nil), uploadedNames...)
	md := createdMarkdown
	mu.Unlock()
	if len(names) != 1 {
		t.Fatalf("expected 1 upload call, got %v", names)
	}
	for i := 0; i < len(names[0]); i++ {
		if names[0][i] > 127 {
			t.Fatalf("expected pure ASCII upload filename, got %q", names[0])
		}
	}
	if !strings.Contains(md, "assets/"+names[0]) {
		t.Fatalf("expected rewritten SiYuan asset link assets/%s, got markdown=%q", names[0], md)
	}
	if strings.Contains(md, "/api/media/asset/feed-1_") {
		t.Fatalf("expected no remaining /api/media/asset/feed-1_ link, got markdown=%q", md)
	}
}
