package api

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/feedweir/feedweir/internal/webui"
)

func TestAPIEndToEndFlow(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Mock upstream RSS + article page
	var upstreamURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss.xml":
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>测试播客与博客</title><link>%s</link>
<item><guid>item-1</guid><title>第一期：聊聊 NAS 数据安全</title><link>%s/post-1</link><description>摘要内容</description></item>
</channel></rss>`, upstreamURL, upstreamURL)
		case "/post-1":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<html><head><title>NAS 数据安全</title></head><body><article><h1>NAS 数据安全</h1><p>这是一篇用于全文抓取测试的文章正文，包含足够的字符和段落以确保 Readability 准确识别主内容容器。</p><p>第二段继续补充自托管与本地备份的重要性。</p></article></body></html>`)
		}
	}))
	defer upstream.Close()
	upstreamURL = upstream.URL

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	// 1. Health check (public) & auth guard check
	resp, err := client.Get(appSrv.URL + "/api/health")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("health check failed: %v %v", resp, err)
	}
	resp.Body.Close()

	resp, _ = client.Get(appSrv.URL + "/api/feeds")
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401 before login, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 2. Setup initial user
	setupBody := `{"username":"zzq","password":"strongpassword"}`
	resp, err = client.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(setupBody))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("setup failed: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	// 3. Create feed directly (triggers sync initial fetch)
	feedPayload := fmt.Sprintf(`{"feed_url":"%s/rss.xml","title":"测试订阅"}`, upstream.URL)
	resp, err = client.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(feedPayload))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("create feed failed: %v %v", resp, err)
	}
	resp.Body.Close()

	// 4. List entries & test search
	resp, err = client.Get(appSrv.URL + "/api/entries?q=数据安全")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("list entries failed: %v", err)
	}
	var listRes struct {
		Entries []db.Entry `json:"entries"`
		Total   int        `json:"total"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listRes)
	resp.Body.Close()
	if listRes.Total != 1 || len(listRes.Entries) != 1 {
		t.Fatalf("expected 1 entry matching '数据安全', got %+v", listRes)
	}
	entryID := listRes.Entries[0].ID

	// 5. Fetch fulltext + mark read_later + attach tag
	resp, err = client.Post(fmt.Sprintf("%s/api/entries/%d/fulltext", appSrv.URL, entryID), "application/json", nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("fetch fulltext failed: %v %v", resp.StatusCode, err)
	}
	resp.Body.Close()

	reqPatch, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/entries/%d", appSrv.URL, entryID), strings.NewReader(`{"is_read_later":true}`))
	reqPatch.Header.Set("Content-Type", "application/json")
	resp, _ = client.Do(reqPatch)
	if resp.StatusCode != 200 {
		t.Fatalf("patch read_later failed: %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 6. Trigger manual backup & verify list
	resp, err = client.Post(appSrv.URL+"/api/backups", "application/json", nil)
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("create backup failed: %d err=%v", resp.StatusCode, err)
	}
	var bak db.BackupRecord
	_ = json.NewDecoder(resp.Body).Decode(&bak)
	resp.Body.Close()

	resp, err = client.Get(fmt.Sprintf("%s/api/backups/%s/download", appSrv.URL, bak.Filename))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("download backup failed: %v", err)
	}
	resp.Body.Close()

	// 7. Export archive ZIP
	resp, err = client.Get(appSrv.URL + "/api/export/archive")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("export archive failed: %v", err)
	}
	var zipBuf bytes.Buffer
	_, _ = zipBuf.ReadFrom(resp.Body)
	resp.Body.Close()

	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(bufLen(&zipBuf)))
	if err != nil || len(zr.File) < 4 {
		t.Fatalf("invalid exported zip: len=%d err=%v", len(zr.File), err)
	}

	// 8. Test batch tags + 404 backup + CSRF Origin: null + delete feed preserving protected entry
	resp, err = client.Post(appSrv.URL+"/api/tags", "application/json", strings.NewReader(`{"name":"精选"}`))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("create tag failed: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	resp, _ = client.Get(appSrv.URL + "/api/tags")
	var tagRes struct{ Tags []db.Tag `json:"tags"` }
	_ = json.NewDecoder(resp.Body).Decode(&tagRes)
	resp.Body.Close()
	if len(tagRes.Tags) != 1 {
		t.Fatalf("expected 1 tag, got %d", len(tagRes.Tags))
	}

	batchPayload := fmt.Sprintf(`{"entry_ids":[%d],"tag_id":%d}`, entryID, tagRes.Tags[0].ID)
	resp, _ = client.Post(appSrv.URL+"/api/entries/batch-tags", "application/json", strings.NewReader(batchPayload))
	if resp.StatusCode != 200 {
		t.Fatalf("batch tags failed: %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Missing backup download must return 404 JSON
	resp, _ = client.Get(appSrv.URL + "/api/backups/feedweir-nonexistent.db/download")
	if resp.StatusCode != 404 {
		t.Fatalf("expected 404 for nonexistent backup, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// CSRF check: Origin: null must be blocked on POST
	reqCSRF, _ := http.NewRequest(http.MethodPost, appSrv.URL+"/api/tags", strings.NewReader(`{"name":"csrf"}`))
	reqCSRF.Header.Set("Content-Type", "application/json")
	reqCSRF.Header.Set("Origin", "null")
	resp, _ = client.Do(reqCSRF)
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 for Origin: null, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Delete feed -> protected entry MUST remain accessible
	resp, _ = client.Get(appSrv.URL + "/api/feeds")
	var feedsRes struct{ Feeds []db.Feed `json:"feeds"` }
	_ = json.NewDecoder(resp.Body).Decode(&feedsRes)
	resp.Body.Close()
	reqDel, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/feeds/%d", appSrv.URL, feedsRes.Feeds[0].ID), nil)
	resp, _ = client.Do(reqDel)
	if resp.StatusCode != 200 {
		t.Fatalf("delete feed failed: %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp, _ = client.Get(fmt.Sprintf("%s/api/entries/%d", appSrv.URL, entryID))
	if resp.StatusCode != 200 {
		t.Fatalf("expected protected entry still readable after feed deletion, got %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func bufLen(b *bytes.Buffer) int { return b.Len() }

func TestMultiUserIsolationAndAdminControls(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var upstreamURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss.xml":
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>AdminSecretFeed</title><link>%s</link>
<item><guid>admin-1</guid><title>Admin Secret Article</title><link>%s/p1</link><description>AdminSecretBody</description></item>
</channel></rss>`, upstreamURL, upstreamURL)
		case "/alice.xml":
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>AlicePublicFeed</title><link>%s</link>
<item><guid>alice-1</guid><title>Alice Own Post</title><link>%s/p2</link><description>AliceBodyText</description></item>
</channel></rss>`, upstreamURL, upstreamURL)
		}
	}))
	defer upstream.Close()
	upstreamURL = upstream.URL

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	adminJar, _ := cookiejar.New(nil)
	adminClient := &http.Client{Jar: adminJar}
	aliceJar, _ := cookiejar.New(nil)
	aliceClient := &http.Client{Jar: aliceJar}

	// 1. Setup initial admin
	resp, err := adminClient.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"adminpass1"}`))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("admin setup failed: %v %v", resp, err)
	}
	resp.Body.Close()

	// Admin creates feed & read_later entry
	resp, _ = adminClient.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(fmt.Sprintf(`{"feed_url":"%s/rss.xml","title":"AdminFeed"}`, upstream.URL)))
	var adminFeed db.Feed
	_ = json.NewDecoder(resp.Body).Decode(&adminFeed)
	resp.Body.Close()

	resp, _ = adminClient.Get(appSrv.URL + "/api/entries")
	var adminEntries struct{ Entries []db.Entry `json:"entries"` }
	_ = json.NewDecoder(resp.Body).Decode(&adminEntries)
	resp.Body.Close()
	adminEntryID := adminEntries.Entries[0].ID

	// 2. Admin creates regular user alice
	resp, err = adminClient.Post(appSrv.URL+"/api/admin/users", "application/json", strings.NewReader(`{"username":"alice","password":"alicepass1","role":"user"}`))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("create user alice failed: status=%v err=%v", resp.StatusCode, err)
	}
	var createRes struct{ User auth.User `json:"user"` }
	_ = json.NewDecoder(resp.Body).Decode(&createRes)
	resp.Body.Close()
	aliceID := createRes.User.ID

	// 3. Alice logs in and tests strict isolation + 403 admin guards
	resp, err = aliceClient.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"alice","password":"alicepass1"}`))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("alice login failed: %v %v", resp.StatusCode, err)
	}
	resp.Body.Close()

	// Alice cannot call admin endpoints or backups or global settings
	for _, path := range []string{"/api/admin/users", "/api/backups"} {
		r, _ := aliceClient.Get(appSrv.URL + path)
		if r.StatusCode != 403 {
			t.Fatalf("expected 403 for alice on %s, got %d", path, r.StatusCode)
		}
		r.Body.Close()
	}
	reqGlobalSet, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"proxy_url":"http://1.2.3.4:8080"}}`))
	reqGlobalSet.Header.Set("Content-Type", "application/json")
	resp, _ = aliceClient.Do(reqGlobalSet)
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 for alice modifying global settings, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// IDOR: Alice cannot view, edit, or delete admin's feed or entry
	resp, _ = aliceClient.Get(fmt.Sprintf("%s/api/entries/%d", appSrv.URL, adminEntryID))
	if resp.StatusCode != 404 {
		t.Fatalf("IDOR failure: alice read admin entry got %d", resp.StatusCode)
	}
	resp.Body.Close()

	reqDelAdminFeed, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/feeds/%d", appSrv.URL, adminFeed.ID), nil)
	resp, _ = aliceClient.Do(reqDelAdminFeed)
	if resp.StatusCode != 404 {
		t.Fatalf("IDOR failure: alice delete admin feed got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Alice subscribes her own feed and checks export isolation
	resp, _ = aliceClient.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(fmt.Sprintf(`{"feed_url":"%s/alice.xml","title":"AliceFeed"}`, upstream.URL)))
	if resp.StatusCode != 201 {
		t.Fatalf("alice create feed failed: %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp, _ = aliceClient.Get(appSrv.URL + "/api/opml/export")
	opmlBytes := new(bytes.Buffer)
	_, _ = opmlBytes.ReadFrom(resp.Body)
	resp.Body.Close()
	if strings.Contains(opmlBytes.String(), "AdminFeed") || !strings.Contains(opmlBytes.String(), "AliceFeed") {
		t.Fatalf("OPML isolation leak: %s", opmlBytes.String())
	}

	// 4. Admin disables alice -> alice's existing session becomes 401 and login becomes 403
	reqDisable, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/admin/users/%d", appSrv.URL, aliceID), strings.NewReader(`{"disabled":true}`))
	reqDisable.Header.Set("Content-Type", "application/json")
	resp, _ = adminClient.Do(reqDisable)
	if resp.StatusCode != 200 {
		t.Fatalf("admin disable alice failed: %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp, _ = aliceClient.Get(appSrv.URL + "/api/entries")
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401 for disabled alice cookie, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp, _ = aliceClient.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"alice","password":"alicepass1"}`))
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 for disabled alice login, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 5. Admin deletes alice -> cleans up alice's entries & FTS without harming admin
	reqDelAlice, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/admin/users/%d", appSrv.URL, aliceID), nil)
	resp, _ = adminClient.Do(reqDelAlice)
	if resp.StatusCode != 200 {
		t.Fatalf("delete alice failed: %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp, _ = adminClient.Get(appSrv.URL + "/api/entries")
	var remaining struct{ Entries []db.Entry `json:"entries"` }
	_ = json.NewDecoder(resp.Body).Decode(&remaining)
	resp.Body.Close()
	if len(remaining.Entries) != 1 || remaining.Entries[0].ID != adminEntryID {
		t.Fatalf("expected admin entry untouched, got %+v", remaining.Entries)
	}
}

func TestMultiUserSecurityBoundaries(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	adminAssetRel := "ab/" + strings.Repeat("c", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(store.AssetsDir, "ab"), 0o755)
	_ = os.WriteFile(filepath.Join(store.AssetsDir, adminAssetRel), []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, 0o644)

	var upstreamURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin.xml":
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>AdminFeed</title><link>%s</link>
<item><guid>a-1</guid><title>AdminSecretTitle</title><link>%s/a1</link><description>AdminSecretBody &lt;img src="/api/media/asset/%s"&gt;</description></item>
</channel></rss>`, upstreamURL, upstreamURL, adminAssetRel)
		case "/alice.xml":
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>AliceFeed</title><link>%s</link>
<item><guid>al-1</guid><title>AliceArticle</title><link>%s/al1</link><description>AliceSecretUniquePhrase</description></item>
</channel></rss>`, upstreamURL, upstreamURL)
		}
	}))
	defer upstream.Close()
	upstreamURL = upstream.URL

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	adminJar, _ := cookiejar.New(nil)
	adminClient := &http.Client{Jar: adminJar}
	aliceJar, _ := cookiejar.New(nil)
	aliceClient := &http.Client{Jar: aliceJar}

	// Setup admin
	resp, err := adminClient.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"adminpass1"}`))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("setup failed: %v %v", resp, err)
	}
	resp.Body.Close()

	// Admin sets proxy_url, creates folder, tag, feed, and marks entry read_later
	reqSetProxy, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"proxy_url":"http://secret-proxy:1080","theme":"light"}}`))
	reqSetProxy.Header.Set("Content-Type", "application/json")
	resp, _ = adminClient.Do(reqSetProxy)
	resp.Body.Close()

	resp, _ = adminClient.Post(appSrv.URL+"/api/folders", "application/json", strings.NewReader(`{"name":"AdminFolder"}`))
	var adminFolder db.Folder
	_ = json.NewDecoder(resp.Body).Decode(&adminFolder)
	resp.Body.Close()

	resp, _ = adminClient.Post(appSrv.URL+"/api/tags", "application/json", strings.NewReader(`{"name":"AdminTag"}`))
	var adminTag db.Tag
	_ = json.NewDecoder(resp.Body).Decode(&adminTag)
	resp.Body.Close()

	resp, _ = adminClient.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(fmt.Sprintf(`{"feed_url":"%s/admin.xml","folder_id":%d}`, upstream.URL, adminFolder.ID)))
	resp.Body.Close()

	resp, _ = adminClient.Get(appSrv.URL + "/api/entries")
	var adminEntRes struct{ Entries []db.Entry `json:"entries"` }
	_ = json.NewDecoder(resp.Body).Decode(&adminEntRes)
	resp.Body.Close()
	adminEntryID := adminEntRes.Entries[0].ID

	// Mark admin entry as read_later so it would export in ZIP for admin
	reqRL, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/entries/%d", appSrv.URL, adminEntryID), strings.NewReader(`{"is_read_later":true}`))
	reqRL.Header.Set("Content-Type", "application/json")
	resp, _ = adminClient.Do(reqRL)
	resp.Body.Close()

	// Check Cache-Control on /api/media/asset/... is private
	resp, err = adminClient.Get(appSrv.URL + "/api/media/asset/" + adminAssetRel)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("get media asset failed: %v %v", resp, err)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.HasPrefix(cc, "private") {
		t.Fatalf("expected private Cache-Control on asset, got %q", cc)
	}
	resp.Body.Close()

	// Create alice and log in
	resp, _ = adminClient.Post(appSrv.URL+"/api/admin/users", "application/json", strings.NewReader(`{"username":"alice","password":"alicepass1","role":"user"}`))
	var aliceCreated struct{ User auth.User `json:"user"` }
	_ = json.NewDecoder(resp.Body).Decode(&aliceCreated)
	resp.Body.Close()
	aliceID := aliceCreated.User.ID

	resp, _ = aliceClient.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"alice","password":"alicepass1"}`))
	resp.Body.Close()

	resp, _ = aliceClient.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(fmt.Sprintf(`{"feed_url":"%s/alice.xml"}`, upstream.URL)))
	resp.Body.Close()
	resp, _ = aliceClient.Get(appSrv.URL + "/api/entries")
	var aliceEntRes struct{ Entries []db.Entry `json:"entries"` }
	_ = json.NewDecoder(resp.Body).Decode(&aliceEntRes)
	resp.Body.Close()
	aliceEntryID := aliceEntRes.Entries[0].ID

	resp, _ = aliceClient.Post(appSrv.URL+"/api/tags", "application/json", strings.NewReader(`{"name":"AliceTag"}`))
	var aliceTag db.Tag
	_ = json.NewDecoder(resp.Body).Decode(&aliceTag)
	resp.Body.Close()

	// 1. Settings isolation: alice omits proxy_url and theme change doesn't touch admin
	resp, _ = aliceClient.Get(appSrv.URL + "/api/settings")
	var aliceSet struct{ Settings map[string]string `json:"settings"` }
	_ = json.NewDecoder(resp.Body).Decode(&aliceSet)
	resp.Body.Close()
	if _, hasProxy := aliceSet.Settings["proxy_url"]; hasProxy {
		t.Fatalf("global proxy_url leaked to non-admin settings")
	}
	reqAliceTheme, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"theme":"dark"}}`))
	reqAliceTheme.Header.Set("Content-Type", "application/json")
	resp, _ = aliceClient.Do(reqAliceTheme)
	resp.Body.Close()

	resp, _ = adminClient.Get(appSrv.URL + "/api/settings")
	var adminSet struct{ Settings map[string]string `json:"settings"` }
	_ = json.NewDecoder(resp.Body).Decode(&adminSet)
	resp.Body.Close()
	if adminSet.Settings["theme"] != "light" {
		t.Fatalf("alice theme change overwrote admin theme: got %q", adminSet.Settings["theme"])
	}

	// 2. Non-admin 403 checks on backups and admin user routes
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/backups", ""},
		{http.MethodDelete, "/api/backups/feedweir-20260101-000000.db", ""},
		{http.MethodGet, "/api/backups/feedweir-20260101-000000.db/download", ""},
		{http.MethodPost, "/api/admin/users", `{"username":"bob","password":"bobpass1","role":"user"}`},
		{http.MethodPatch, "/api/admin/users/1", `{"disabled":true}`},
		{http.MethodDelete, "/api/admin/users/1", ""},
	} {
		req, _ := http.NewRequest(tc.method, appSrv.URL+tc.path, strings.NewReader(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		r, err := aliceClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if r.StatusCode != 403 {
			t.Fatalf("expected 403 for %s %s, got %d", tc.method, tc.path, r.StatusCode)
		}
		r.Body.Close()
	}

	// 3. Cross-user write / batch / FTS5 search IDOR checks
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodPatch, fmt.Sprintf("/api/entries/%d", adminEntryID), `{"is_read":true}`, 404},
		{http.MethodPost, fmt.Sprintf("/api/entries/%d/fulltext", adminEntryID), ``, 404},
		{http.MethodPost, fmt.Sprintf("/api/entries/%d/archive-media", adminEntryID), ``, 404},
		{http.MethodPost, "/api/entries/batch-tags", fmt.Sprintf(`{"entry_ids":[%d],"tag_id":%d}`, aliceEntryID, adminTag.ID), 404},
		{http.MethodPatch, fmt.Sprintf("/api/folders/%d", adminFolder.ID), `{"name":"Hack"}`, 404},
		{http.MethodDelete, fmt.Sprintf("/api/folders/%d", adminFolder.ID), ``, 404},
		{http.MethodPatch, fmt.Sprintf("/api/tags/%d", adminTag.ID), `{"name":"Hack"}`, 404},
		{http.MethodDelete, fmt.Sprintf("/api/tags/%d", adminTag.ID), ``, 404},
		{http.MethodPost, "/api/feeds", fmt.Sprintf(`{"feed_url":"%s/alice.xml","folder_id":%d}`, upstream.URL, adminFolder.ID), 400},
	} {
		req, _ := http.NewRequest(tc.method, appSrv.URL+tc.path, strings.NewReader(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		r, err := aliceClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if r.StatusCode != tc.want {
			t.Fatalf("IDOR %s %s: expected %d, got %d", tc.method, tc.path, tc.want, r.StatusCode)
		}
		r.Body.Close()
	}

	// mark-read & batch-tags with admin entry ID must NOT mutate admin entry
	resp, _ = aliceClient.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(fmt.Sprintf(`{"entry_ids":[%d]}`, adminEntryID)))
	resp.Body.Close()
	resp, _ = aliceClient.Post(appSrv.URL+"/api/entries/batch-tags", "application/json", strings.NewReader(fmt.Sprintf(`{"entry_ids":[%d],"tag_id":%d}`, adminEntryID, aliceTag.ID)))
	resp.Body.Close()

	resp, _ = adminClient.Get(fmt.Sprintf("%s/api/entries/%d", appSrv.URL, adminEntryID))
	var checkAdminEntry db.Entry
	_ = json.NewDecoder(resp.Body).Decode(&checkAdminEntry)
	resp.Body.Close()
	if checkAdminEntry.IsRead || len(checkAdminEntry.Tags) != 0 {
		t.Fatalf("alice mutated admin entry via batch endpoints: %+v", checkAdminEntry)
	}

	// Cross-user FTS5 search must return 0
	resp, _ = aliceClient.Get(appSrv.URL + "/api/entries?q=AdminSecretBody")
	var searchRes struct{ Total int `json:"total"` }
	_ = json.NewDecoder(resp.Body).Decode(&searchRes)
	resp.Body.Close()
	if searchRes.Total != 0 {
		t.Fatalf("alice FTS search saw admin content: total=%d", searchRes.Total)
	}

	// 4. Cross-user /api/export/archive ZIP isolation
	resp, _ = aliceClient.Get(appSrv.URL + "/api/export/archive")
	var aliceZip bytes.Buffer
	_, _ = aliceZip.ReadFrom(resp.Body)
	resp.Body.Close()
	zr, err := zip.NewReader(bytes.NewReader(aliceZip.Bytes()), int64(aliceZip.Len()))
	if err != nil {
		t.Fatalf("read alice zip: %v", err)
	}
	for _, f := range zr.File {
		if strings.Contains(f.Name, adminAssetRel) {
			t.Fatalf("admin asset %s leaked into alice archive", f.Name)
		}
		rc, _ := f.Open()
		var content bytes.Buffer
		_, _ = content.ReadFrom(rc)
		rc.Close()
		if strings.Contains(content.String(), "AdminSecretTitle") || strings.Contains(content.String(), "secret-proxy") {
			t.Fatalf("admin content/proxy leaked into alice archive file %s", f.Name)
		}
	}

	// 5. Deleting alice cleans alice's rows out of entries_fts
	reqDelAlice, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/admin/users/%d", appSrv.URL, aliceID), nil)
	resp, _ = adminClient.Do(reqDelAlice)
	if resp.StatusCode != 200 {
		t.Fatalf("delete alice failed: %d", resp.StatusCode)
	}
	resp.Body.Close()

	var ftsCnt int
	if err := store.DB.QueryRow(`SELECT COUNT(*) FROM entries_fts WHERE entries_fts MATCH 'AliceSecretUniquePhrase'`).Scan(&ftsCnt); err != nil {
		t.Fatal(err)
	}
	if ftsCnt != 0 {
		t.Fatalf("expected alice entries_fts cleaned up on user delete, got %d", ftsCnt)
	}
}

func TestFetchFulltextSmartErrorsAndFallback(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var upstreamURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss.xml":
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>FTFeed</title><link>%s</link>
<item><guid>g-sogou</guid><title>SogouItem</title><link>http://weixin.sogou.com/weixin?type=2&amp;query=test</link><description><![CDATA[<p>%s</p>]]></description></item>
<item><guid>g-waf</guid><title>WAFItem</title><link>%s/waf</link><description>short summary</description></item>
<item><guid>g-gallery</guid><title>GalleryItem</title><link>%s/gallery</link><description>cover</description></item>
</channel></rss>`, upstreamURL, strings.Repeat("这是一段完整的订阅源正文内容用于测试。", 10), upstreamURL, upstreamURL)
		case "/waf":
			w.WriteHeader(521)
		case "/gallery":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><body><article><img src="/pic.jpg" alt="gallery"></article></body></html>`))
		}
	}))
	defer upstream.Close()
	upstreamURL = upstream.URL

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	resp, _ := client.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"adminpass1"}`))
	resp.Body.Close()

	resp, _ = client.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(fmt.Sprintf(`{"feed_url":"%s/rss.xml"}`, upstream.URL)))
	resp.Body.Close()

	resp, _ = client.Get(appSrv.URL + "/api/entries")
	var list struct{ Entries []db.Entry `json:"entries"` }
	_ = json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()

	byGUID := make(map[string]int64)
	for _, e := range list.Entries {
		byGUID[e.GUID] = e.ID
	}

	// 1. Sogou search URL with full RSS body -> 422 friendly Chinese message
	resp, err = client.Post(fmt.Sprintf("%s/api/entries/%d/fulltext", appSrv.URL, byGUID["g-sogou"]), "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for sogou search link, got %v err=%v", resp.StatusCode, err)
	}
	var errBody map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&errBody)
	resp.Body.Close()
	if !strings.Contains(errBody["error"], "搜狗搜索页") {
		t.Fatalf("unexpected sogou error message: %q", errBody["error"])
	}

	// 2. HTTP 521 upstream -> 502 with Chinese explanation including HTTP 521
	resp, err = client.Post(fmt.Sprintf("%s/api/entries/%d/fulltext", appSrv.URL, byGUID["g-waf"]), "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 for waf 521, got %v err=%v", resp.StatusCode, err)
	}
	errBody = map[string]string{}
	_ = json.NewDecoder(resp.Body).Decode(&errBody)
	resp.Body.Close()
	if !strings.Contains(errBody["error"], "HTTP 521") || !strings.Contains(errBody["error"], "反爬") {
		t.Fatalf("unexpected 521 error message: %q", errBody["error"])
	}

	// 3. Image gallery <article><img src="/pic.jpg"></article> -> 200 & has_fulltext=true
	resp, err = client.Post(fmt.Sprintf("%s/api/entries/%d/fulltext", appSrv.URL, byGUID["g-gallery"]), "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for gallery fallback, got %v err=%v", resp.StatusCode, err)
	}
	var updated db.Entry
	_ = json.NewDecoder(resp.Body).Decode(&updated)
	resp.Body.Close()
	if !updated.HasFulltext || !strings.Contains(updated.FulltextHTML, upstream.URL+"/pic.jpg") {
		t.Fatalf("expected gallery fulltext saved with resolved image URL, got %+v", updated)
	}
}

func TestDefaultReadingModeAPIAndValidation(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var upstreamURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>ModeFeed</title><link>%s</link></channel></rss>`, upstreamURL)
	}))
	defer upstream.Close()
	upstreamURL = upstream.URL

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	adminJar, _ := cookiejar.New(nil)
	adminClient := &http.Client{Jar: adminJar}
	aliceJar, _ := cookiejar.New(nil)
	aliceClient := &http.Client{Jar: aliceJar}

	resp, _ := adminClient.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"adminpass1"}`))
	resp.Body.Close()
	resp, _ = adminClient.Post(appSrv.URL+"/api/admin/users", "application/json", strings.NewReader(`{"username":"alice","password":"alicepass1","role":"user"}`))
	resp.Body.Close()
	resp, _ = aliceClient.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"alice","password":"alicepass1"}`))
	resp.Body.Close()

	// Create feed -> default_view defaults to "global"
	resp, err = adminClient.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(fmt.Sprintf(`{"feed_url":"%s/rss.xml"}`, upstream.URL)))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("create feed failed: %v %v", resp.StatusCode, err)
	}
	var feed db.Feed
	_ = json.NewDecoder(resp.Body).Decode(&feed)
	resp.Body.Close()
	if feed.DefaultView != "global" {
		t.Fatalf("expected default default_view='global', got %q", feed.DefaultView)
	}

	// Update feed default_view across valid options, and reject invalid with 400
	for _, valid := range []string{"fulltext", "embed", "feed", "global"} {
		req, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/feeds/%d", appSrv.URL, feed.ID), strings.NewReader(fmt.Sprintf(`{"default_view":%q}`, valid)))
		req.Header.Set("Content-Type", "application/json")
		r, _ := adminClient.Do(req)
		if r.StatusCode != 200 {
			t.Fatalf("expected 200 for default_view=%s, got %d", valid, r.StatusCode)
		}
		var updated db.Feed
		_ = json.NewDecoder(r.Body).Decode(&updated)
		r.Body.Close()
		if updated.DefaultView != valid {
			t.Fatalf("expected updated default_view=%q, got %q", valid, updated.DefaultView)
		}
	}

	reqBadFeed, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/feeds/%d", appSrv.URL, feed.ID), strings.NewReader(`{"default_view":"bogus"}`))
	reqBadFeed.Header.Set("Content-Type", "application/json")
	resp, _ = adminClient.Do(reqBadFeed)
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid feed default_view, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Update user default_read_mode: invalid -> 400, valid -> persisted per user
	reqBadMode, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"default_read_mode":"bogus"}}`))
	reqBadMode.Header.Set("Content-Type", "application/json")
	resp, _ = aliceClient.Do(reqBadMode)
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid default_read_mode, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	reqAliceMode, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"default_read_mode":"fulltext"}}`))
	reqAliceMode.Header.Set("Content-Type", "application/json")
	resp, _ = aliceClient.Do(reqAliceMode)
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 updating alice default_read_mode, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp, _ = adminClient.Get(appSrv.URL + "/api/settings")
	var adminSet struct{ Settings map[string]string `json:"settings"` }
	_ = json.NewDecoder(resp.Body).Decode(&adminSet)
	resp.Body.Close()
	if adminSet.Settings["default_read_mode"] != "feed" {
		t.Fatalf("expected admin default_read_mode still 'feed', got %q", adminSet.Settings["default_read_mode"])
	}

	// Pinning second feed puts it before alphabetically earlier feed in GET /api/feeds
	resp2, _ := adminClient.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(fmt.Sprintf(`{"feed_url":"%s/z.xml","title":"ZetaFeed"}`, upstream.URL)))
	var feed2 db.Feed
	_ = json.NewDecoder(resp2.Body).Decode(&feed2)
	resp2.Body.Close()

	reqPin, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/feeds/%d", appSrv.URL, feed2.ID), strings.NewReader(`{"is_pinned":true}`))
	reqPin.Header.Set("Content-Type", "application/json")
	respPin, _ := adminClient.Do(reqPin)
	if respPin.StatusCode != 200 {
		t.Fatalf("expected 200 pinning feed, got %d", respPin.StatusCode)
	}
	var pinnedFeed db.Feed
	_ = json.NewDecoder(respPin.Body).Decode(&pinnedFeed)
	respPin.Body.Close()
	if !pinnedFeed.IsPinned {
		t.Fatalf("expected IsPinned=true after PATCH")
	}

	respList, _ := adminClient.Get(appSrv.URL + "/api/feeds")
	var listRes struct{ Feeds []db.Feed `json:"feeds"` }
	_ = json.NewDecoder(respList.Body).Decode(&listRes)
	respList.Body.Close()
	if len(listRes.Feeds) < 2 || listRes.Feeds[0].ID != feed2.ID {
		t.Fatalf("expected pinned ZetaFeed sorted first, got %+v", listRes.Feeds)
	}

	// Invalid line_height returns 400
	reqBadLH, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"line_height":"9.5"}}`))
	reqBadLH.Header.Set("Content-Type", "application/json")
	respBadLH, _ := adminClient.Do(reqBadLH)
	if respBadLH.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid line_height, got %d", respBadLH.StatusCode)
	}
	respBadLH.Body.Close()

	// Retention min 3 days check & manual archive pinning + maintenance prune endpoint
	for _, bad := range []string{`{"settings":{"retention_days":"2"}}`, `{"settings":{"unread_retention_days":"1"}}`} {
		req, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(bad))
		req.Header.Set("Content-Type", "application/json")
		r, _ := adminClient.Do(req)
		if r.StatusCode != 400 {
			t.Fatalf("expected 400 for %s, got %d", bad, r.StatusCode)
		}
		r.Body.Close()
	}

	reqRetOK, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"retention_days":"3","unread_retention_days":"3"}}`))
	reqRetOK.Header.Set("Content-Type", "application/json")
	respRetOK, _ := adminClient.Do(reqRetOK)
	if respRetOK.StatusCode != 200 {
		t.Fatalf("expected 200 for retention=3, got %d", respRetOK.StatusCode)
	}
	respRetOK.Body.Close()

	oldPublished := time.Now().UTC().AddDate(0, 0, -10)
	relAsset := "dd/" + strings.Repeat("d", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(cfg.AssetsDir, "dd"), 0o755)
	_ = os.WriteFile(filepath.Join(cfg.AssetsDir, relAsset), []byte("old-png"), 0o644)

	resExp, _ := store.DB.Exec(`
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read, is_media_archived, published_at)
		VALUES (1, ?, 'exp-api', 'OldAPI', ?, 0, 1, ?)
	`, feed.ID, `<img src="/api/media/asset/`+relAsset+`">`, oldPublished)
	_, _ = resExp.LastInsertId()

	resKeep, _ := store.DB.Exec(`
		INSERT INTO entries(user_id, feed_id, guid, title, content_html, is_read, published_at)
		VALUES (1, ?, 'keep-api', 'PinnedAPI', '<p>hi</p>', 1, ?)
	`, feed.ID, oldPublished)
	keepID, _ := resKeep.LastInsertId()

	// POST /api/entries/{id}/archive-media pins entry against pruning
	respPinMedia, err := adminClient.Post(fmt.Sprintf("%s/api/entries/%d/archive-media", appSrv.URL, keepID), "application/json", nil)
	if err != nil || respPinMedia.StatusCode != 200 {
		t.Fatalf("expected 200 on manual archive-media, got %v %v", respPinMedia, err)
	}
	var archOut struct {
		Entry db.Entry `json:"entry"`
	}
	_ = json.NewDecoder(respPinMedia.Body).Decode(&archOut)
	respPinMedia.Body.Close()
	if !archOut.Entry.IsMediaPinned {
		t.Fatalf("expected is_media_pinned=true after manual archive-media, got %+v", archOut.Entry)
	}

	// Non-admin cannot run maintenance prune
	respAlicePrune, _ := aliceClient.Post(appSrv.URL+"/api/maintenance/prune", "application/json", nil)
	if respAlicePrune.StatusCode != 403 {
		t.Fatalf("expected 403 for non-admin prune, got %d", respAlicePrune.StatusCode)
	}
	respAlicePrune.Body.Close()

	// Admin runs prune -> deletes exp-api + relAsset, keeps keep-api
	respPrune, err := adminClient.Post(appSrv.URL+"/api/maintenance/prune", "application/json", nil)
	if err != nil || respPrune.StatusCode != 200 {
		t.Fatalf("expected 200 on admin prune, got %v %v", respPrune, err)
	}
	var pruneOut struct {
		PrunedEntries int64 `json:"pruned_entries"`
		RemovedAssets int   `json:"removed_assets"`
	}
	_ = json.NewDecoder(respPrune.Body).Decode(&pruneOut)
	respPrune.Body.Close()
	if pruneOut.PrunedEntries != 1 || pruneOut.RemovedAssets != 1 {
		t.Fatalf("expected 1 pruned entry and 1 removed asset, got %+v", pruneOut)
	}
	if _, statErr := os.Stat(filepath.Join(cfg.AssetsDir, relAsset)); !os.IsNotExist(statErr) {
		t.Fatalf("expected expired asset file removed, got err=%v", statErr)
	}

	// Custom selector validation, header injection rejection, Cookie masking + export redaction, & renderer fallback
	for _, badBody := range []string{
		`{"scraper_selector":"div[unclosed"}`,
		`{"user_agent":"BadUA\r\nX-Injected: 1"}`,
		`{"request_cookie":"sid=1\nbad"}`,
	} {
		req, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/feeds/%d", appSrv.URL, feed.ID), strings.NewReader(badBody))
		req.Header.Set("Content-Type", "application/json")
		r, _ := adminClient.Do(req)
		if r.StatusCode != 400 {
			t.Fatalf("expected 400 for %s, got %d", badBody, r.StatusCode)
		}
		r.Body.Close()
	}

	reqRule, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/feeds/%d", appSrv.URL, feed.ID), strings.NewReader(`{
		"scraper_selector": "div.only-main",
		"user_agent": "FeedWeirCustom/2.0",
		"request_cookie": "super_secret_cookie=xyz123"
	}`))
	reqRule.Header.Set("Content-Type", "application/json")
	respRule, _ := adminClient.Do(reqRule)
	if respRule.StatusCode != 200 {
		t.Fatalf("expected 200 saving valid feed rules, got %d", respRule.StatusCode)
	}
	var rawRuleBuf bytes.Buffer
	_, _ = rawRuleBuf.ReadFrom(respRule.Body)
	respRule.Body.Close()
	if strings.Contains(rawRuleBuf.String(), "super_secret_cookie") {
		t.Fatalf("API JSON response leaked plaintext cookie: %s", rawRuleBuf.String())
	}
	var ruleFeed db.Feed
	_ = json.Unmarshal(rawRuleBuf.Bytes(), &ruleFeed)
	if !ruleFeed.HasCookie || ruleFeed.ScraperSelector != "div.only-main" || ruleFeed.UserAgent != "FeedWeirCustom/2.0" {
		t.Fatalf("expected has_cookie=true & selector/UA returned, got %+v", ruleFeed)
	}

	// Verify export ZIP never leaks request_cookie
	respZip, _ := adminClient.Get(appSrv.URL + "/api/export/archive")
	var zipBuf bytes.Buffer
	_, _ = zipBuf.ReadFrom(respZip.Body)
	respZip.Body.Close()
	zr, _ := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	for _, f := range zr.File {
		if f.Name == "metadata.json" {
			rc, _ := f.Open()
			var metaBuf bytes.Buffer
			_, _ = metaBuf.ReadFrom(rc)
			rc.Close()
			if strings.Contains(metaBuf.String(), "super_secret_cookie") {
				t.Fatalf("export metadata.json leaked plaintext request_cookie")
			}
		}
	}

	// Renderer fallback for JS-only fulltext entry
	rendererSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer rtok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"html":"<html><head><title>Rendered</title></head><body><div class=\"only-main\"><p>Rendered body text extracted via Firecrawl fallback service.</p></div></body></html>"}}`))
	}))
	defer rendererSrv.Close()
	_ = store.UpdateSettingsForUser(t.Context(), 1, true, map[string]string{
		"renderer_url":   rendererSrv.URL,
		"renderer_token": "rtok",
	})
	jsOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer jsOrigin.Close()
	resJSEntry, _ := store.DB.Exec(`
		INSERT INTO entries(user_id, feed_id, guid, title, url, published_at)
		VALUES (1, ?, 'js-1', 'JSPage', ?, ?)
	`, feed.ID, jsOrigin.URL+"/article", time.Now().UTC())
	jsID, _ := resJSEntry.LastInsertId()
	respFT, err := adminClient.Post(fmt.Sprintf("%s/api/entries/%d/fulltext", appSrv.URL, jsID), "application/json", nil)
	if err != nil || respFT.StatusCode != 200 {
		t.Fatalf("expected 200 from renderer fulltext fallback, got %v %v", respFT, err)
	}
	var jsUpdated db.Entry
	_ = json.NewDecoder(respFT.Body).Decode(&jsUpdated)
	respFT.Body.Close()
	if !jsUpdated.HasFulltext || !strings.Contains(jsUpdated.FulltextHTML, "Rendered body text extracted via Firecrawl fallback service") {
		t.Fatalf("expected rendered selector content saved, got %+v", jsUpdated)
	}

	// Clear cookie flag clears stored cookie
	reqClearCookie, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/feeds/%d", appSrv.URL, feed.ID), strings.NewReader(`{"clear_cookie":true}`))
	reqClearCookie.Header.Set("Content-Type", "application/json")
	respClear, _ := adminClient.Do(reqClearCookie)
	var clearedFeed db.Feed
	_ = json.NewDecoder(respClear.Body).Decode(&clearedFeed)
	respClear.Body.Close()
	if clearedFeed.HasCookie {
		t.Fatalf("expected has_cookie=false after clear_cookie=true")
	}
}

func TestPhaseCFeedCleanupRestoreAndUserRetentionAPI(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	authSvc := auth.NewService(store, false)
	mediaSvc := media.NewService(store)
	fetchSvc := fetcher.NewService(store, "", true)
	srv := NewServer(cfg, store, authSvc, fetchSvc, mediaSvc, webui.Handler())
	defer srv.Wait()
	appSrv := httptest.NewServer(srv.Handler())
	defer appSrv.Close()

	feedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>PhaseC</title><link>https://example.com</link><item><guid>pc-1</guid><title>Item 1</title><link>https://example.com/1</link></item></channel></rss>`))
	}))
	defer feedSrv.Close()

	// Setup admin + user alice
	_, _ = http.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	jarAdmin, _ := cookiejar.New(nil)
	adminClient := &http.Client{Jar: jarAdmin}
	_, _ = adminClient.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	_, _ = adminClient.Post(appSrv.URL+"/api/admin/users", "application/json", strings.NewReader(`{"username":"alice","password":"password123","role":"user"}`))

	jarAlice, _ := cookiejar.New(nil)
	aliceClient := &http.Client{Jar: jarAlice}
	_, _ = aliceClient.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"alice","password":"password123"}`))

	// Alice subscribes to a feed -> 1 entry fetched
	respSub, err := aliceClient.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(fmt.Sprintf(`{"feed_url":%q,"title":"MySub"}`, feedSrv.URL+"/rss")))
	if err != nil || respSub.StatusCode != 201 {
		t.Fatalf("alice subscribe failed: %v %v", respSub, err)
	}
	var subFeed db.Feed
	_ = json.NewDecoder(respSub.Body).Decode(&subFeed)
	respSub.Body.Close()

	// Invalid cleanup mode rejected with 400
	reqBadDel, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/feeds/%d?cleanup=invalid", appSrv.URL, subFeed.ID), nil)
	respBadDel, _ := aliceClient.Do(reqBadDel)
	if respBadDel.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid cleanup mode, got %d", respBadDel.StatusCode)
	}
	respBadDel.Body.Close()

	// Soft unsubscribe (cleanup=none) -> active feeds list empty, unsubscribed list has 1, entry still visible in all
	reqSoftDel, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/feeds/%d?cleanup=none", appSrv.URL, subFeed.ID), nil)
	respSoftDel, _ := aliceClient.Do(reqSoftDel)
	if respSoftDel.StatusCode != 200 {
		t.Fatalf("expected 200 on soft delete, got %d", respSoftDel.StatusCode)
	}
	respSoftDel.Body.Close()

	respUnsub, _ := aliceClient.Get(appSrv.URL + "/api/feeds/unsubscribed")
	var unsubOut struct {
		Feeds []db.Feed `json:"feeds"`
	}
	_ = json.NewDecoder(respUnsub.Body).Decode(&unsubOut)
	respUnsub.Body.Close()
	if len(unsubOut.Feeds) != 1 || unsubOut.Feeds[0].ID != subFeed.ID || unsubOut.Feeds[0].EntryCount != 1 {
		t.Fatalf("expected 1 unsubscribed feed with 1 entry, got %+v", unsubOut.Feeds)
	}

	// Re-subscribing via POST /api/feeds with trailing slash restores same feed ID in place (200)
	respResub, _ := aliceClient.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(fmt.Sprintf(`{"feed_url":%q}`, feedSrv.URL+"/rss/")))
	if respResub.StatusCode != 200 {
		t.Fatalf("expected 200 restoring unsubscribed feed on POST /api/feeds, got %d", respResub.StatusCode)
	}
	var restoredFeed db.Feed
	_ = json.NewDecoder(respResub.Body).Decode(&restoredFeed)
	respResub.Body.Close()
	if restoredFeed.ID != subFeed.ID || restoredFeed.UnsubscribedAt != nil {
		t.Fatalf("expected restored feed ID %d, got %+v", subFeed.ID, restoredFeed)
	}
	srv.Wait()

	// Admin sets max_user_retention_days=10 -> Alice setting 0 or 20 returns 400; setting 3 returns 200
	reqCap, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"max_user_retention_days":"10"}}`))
	reqCap.Header.Set("Content-Type", "application/json")
	respCap, _ := adminClient.Do(reqCap)
	if respCap.StatusCode != 200 {
		t.Fatalf("expected 200 setting admin cap, got %d", respCap.StatusCode)
	}
	respCap.Body.Close()

	for _, bad := range []string{`{"settings":{"user_retention_days":"0"}}`, `{"settings":{"user_retention_days":"25"}}`} {
		req, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(bad))
		req.Header.Set("Content-Type", "application/json")
		r, _ := aliceClient.Do(req)
		if r.StatusCode != 400 {
			t.Fatalf("expected 400 for alice %s under cap=10, got %d", bad, r.StatusCode)
		}
		r.Body.Close()
	}

	reqAliRet, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"user_retention_days":"3","user_unread_retention_days":"3"}}`))
	reqAliRet.Header.Set("Content-Type", "application/json")
	respAliRet, _ := aliceClient.Do(reqAliRet)
	if respAliRet.StatusCode != 200 {
		t.Fatalf("expected 200 setting alice retention=3, got %d", respAliRet.StatusCode)
	}
	respAliRet.Body.Close()

	// Seed 5d old unread entry for Alice -> POST /api/me/prune removes it and returns retention_policy
	oldTime := time.Now().UTC().AddDate(0, 0, -5)
	var aliceID int64
	_ = store.DB.QueryRow(`SELECT id FROM users WHERE username='alice'`).Scan(&aliceID)
	_, _ = store.DB.Exec(`INSERT INTO entries(user_id, feed_id, guid, title, is_read, published_at) VALUES (?, ?, 'ali-old', 'OldAli', 0, ?)`,
		aliceID, subFeed.ID, oldTime)
	respMyPrune, err := aliceClient.Post(appSrv.URL+"/api/me/prune", "application/json", nil)
	if err != nil || respMyPrune.StatusCode != 200 {
		t.Fatalf("expected 200 on POST /api/me/prune, got %v %v", respMyPrune, err)
	}
	var myPruneOut struct {
		PrunedEntries   int64                  `json:"pruned_entries"`
		RetentionPolicy db.UserRetentionPolicy `json:"retention_policy"`
	}
	_ = json.NewDecoder(respMyPrune.Body).Decode(&myPruneOut)
	respMyPrune.Body.Close()
	if myPruneOut.PrunedEntries != 1 || myPruneOut.RetentionPolicy.MaxDays != 10 {
		t.Fatalf("unexpected /api/me/prune response: %+v", myPruneOut)
	}

	// Cross-user isolation: admin cannot see, restore, or delete Alice's feed
	reqSoft2, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/feeds/%d?cleanup=none", appSrv.URL, subFeed.ID), nil)
	rSoft2, _ := aliceClient.Do(reqSoft2)
	rSoft2.Body.Close()

	respAdminUnsub, _ := adminClient.Get(appSrv.URL + "/api/feeds/unsubscribed")
	var admUnsub struct {
		Feeds []db.Feed `json:"feeds"`
	}
	_ = json.NewDecoder(respAdminUnsub.Body).Decode(&admUnsub)
	respAdminUnsub.Body.Close()
	if len(admUnsub.Feeds) != 0 {
		t.Fatalf("expected 0 unsubscribed feeds for admin, got %+v", admUnsub.Feeds)
	}
	respCrossRestore, _ := adminClient.Post(fmt.Sprintf("%s/api/feeds/%d/restore", appSrv.URL, subFeed.ID), "application/json", nil)
	if respCrossRestore.StatusCode != 404 {
		t.Fatalf("expected 404 on cross-user restore, got %d", respCrossRestore.StatusCode)
	}
	respCrossRestore.Body.Close()

	// Test POST /api/feeds/{id}/restore then DELETE ?cleanup=all as Alice
	respRestore, err := aliceClient.Post(fmt.Sprintf("%s/api/feeds/%d/restore", appSrv.URL, subFeed.ID), "application/json", nil)
	if err != nil || respRestore.StatusCode != 200 {
		t.Fatalf("expected 200 on POST /restore, got %v %v", respRestore, err)
	}
	respRestore.Body.Close()
	srv.Wait()

	reqDelAll, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/feeds/%d?cleanup=all", appSrv.URL, subFeed.ID), nil)
	respDelAll, err := aliceClient.Do(reqDelAll)
	if err != nil || respDelAll.StatusCode != 200 {
		t.Fatalf("expected 200 on DELETE ?cleanup=all, got %v %v", respDelAll, err)
	}
	respDelAll.Body.Close()

	respAliStats, _ := aliceClient.Get(appSrv.URL + "/api/me/stats")
	var aliStatsOut struct {
		Stats db.StorageStats `json:"stats"`
	}
	_ = json.NewDecoder(respAliStats.Body).Decode(&aliStatsOut)
	respAliStats.Body.Close()
	if aliStatsOut.Stats.FeedCount != 0 || aliStatsOut.Stats.EntryCount != 0 {
		t.Fatalf("expected all entries/feeds removed for alice after cleanup=all, got %+v", aliStatsOut.Stats)
	}
}

func TestGzipAPIMiddlewareAndStaticCacheHeaders(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		CORSOrigins:       []string{"http://localhost:1420"},
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	// Explicit Transport with DisableCompression so we can inspect raw Content-Encoding: gzip
	rawClient := &http.Client{Transport: &http.Transport{DisableCompression: true}}

	reqGz, _ := http.NewRequest(http.MethodGet, appSrv.URL+"/api/health", nil)
	reqGz.Header.Set("Accept-Encoding", "gzip")
	respGz, err := rawClient.Do(reqGz)
	if err != nil {
		t.Fatal(err)
	}
	defer respGz.Body.Close()
	if respGz.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected Content-Encoding: gzip on /api/health, got %q", respGz.Header.Get("Content-Encoding"))
	}
	gr, err := gzip.NewReader(respGz.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	plain, _ := io.ReadAll(gr)
	_ = gr.Close()
	if !strings.Contains(string(plain), `"feedweir"`) {
		t.Fatalf("expected gunzipped /api/health JSON, got %q", string(plain))
	}

	// Verify /api/media/asset skips gzip and keeps original binary headers
	feedSub := "feed-1_Test"
	assetFile := strings.Repeat("c", 64) + ".png"
	_ = os.MkdirAll(filepath.Join(cfg.AssetsDir, feedSub), 0o755)
	_ = os.WriteFile(filepath.Join(cfg.AssetsDir, feedSub, assetFile), []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, 0o644)

	// Setup & login to get session cookie for media endpoint
	setupResp, _ := rawClient.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"adm","password":"strongpassword"}`))
	cookies := setupResp.Cookies()
	setupResp.Body.Close()
	// Seed feed id=1 owned by adm so per-user asset ownership check passes
	if _, err := store.DB.ExecContext(context.Background(), `INSERT INTO feeds(id, user_id, title, feed_url) VALUES (1, 1, 'Test', 'https://example.com/test.xml')`); err != nil {
		t.Fatal(err)
	}

	reqMedia, _ := http.NewRequest(http.MethodGet, appSrv.URL+"/api/media/asset/"+feedSub+"/"+assetFile, nil)
	reqMedia.Header.Set("Accept-Encoding", "gzip")
	for _, c := range cookies {
		reqMedia.AddCookie(c)
	}
	respMedia, err := rawClient.Do(reqMedia)
	if err != nil {
		t.Fatal(err)
	}
	defer respMedia.Body.Close()
	if respMedia.Header.Get("Content-Encoding") != "" {
		t.Fatalf("expected no gzip on /api/media/, got %q", respMedia.Header.Get("Content-Encoding"))
	}
	if !strings.Contains(respMedia.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable Cache-Control on media asset, got %q", respMedia.Header.Get("Cache-Control"))
	}

	// Verify HEAD /api/health and 204/206 responses do not emit Content-Encoding: gzip
	reqHead, _ := http.NewRequest(http.MethodHead, appSrv.URL+"/api/health", nil)
	reqHead.Header.Set("Accept-Encoding", "GZIP")
	respHead, err := rawClient.Do(reqHead)
	if err != nil {
		t.Fatal(err)
	}
	respHead.Body.Close()
	if respHead.Header.Get("Content-Encoding") != "" {
		t.Fatalf("expected no gzip on HEAD request, got %q", respHead.Header.Get("Content-Encoding"))
	}

	// Verify case-insensitive Accept-Encoding: GZIP works on GET JSON
	reqUpperGz, _ := http.NewRequest(http.MethodGet, appSrv.URL+"/api/health", nil)
	reqUpperGz.Header.Set("Accept-Encoding", "GZIP")
	respUpperGz, err := rawClient.Do(reqUpperGz)
	if err != nil {
		t.Fatal(err)
	}
	respUpperGz.Body.Close()
	if respUpperGz.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected case-insensitive gzip header, got %q", respUpperGz.Header.Get("Content-Encoding"))
	}

	// Verify Range/206 on media asset skips gzip and preserves partial status
	reqRange, _ := http.NewRequest(http.MethodGet, appSrv.URL+"/api/media/asset/"+feedSub+"/"+assetFile, nil)
	reqRange.Header.Set("Accept-Encoding", "gzip")
	reqRange.Header.Set("Range", "bytes=0-3")
	for _, c := range cookies {
		reqRange.AddCookie(c)
	}
	respRange, err := rawClient.Do(reqRange)
	if err != nil {
		t.Fatal(err)
	}
	respRange.Body.Close()
	if respRange.StatusCode != http.StatusPartialContent || respRange.Header.Get("Content-Encoding") != "" {
		t.Fatalf("expected 206 without gzip, got status=%d encoding=%q", respRange.StatusCode, respRange.Header.Get("Content-Encoding"))
	}

	// Verify 204 No Content (CORS preflight) skips gzip and writes empty body
	reqOpt, _ := http.NewRequest(http.MethodOptions, appSrv.URL+"/api/health", nil)
	reqOpt.Header.Set("Origin", "http://localhost:1420")
	reqOpt.Header.Set("Accept-Encoding", "gzip")
	respOpt, err := rawClient.Do(reqOpt)
	if err != nil {
		t.Fatal(err)
	}
	optBody, _ := io.ReadAll(respOpt.Body)
	respOpt.Body.Close()
	if respOpt.StatusCode != http.StatusNoContent || respOpt.Header.Get("Content-Encoding") != "" || len(optBody) != 0 {
		t.Fatalf("expected 204 empty response without gzip, got status=%d encoding=%q body=%d", respOpt.StatusCode, respOpt.Header.Get("Content-Encoding"), len(optBody))
	}

	// Verify /api/export/archive skips gzip
	reqExp, _ := http.NewRequest(http.MethodGet, appSrv.URL+"/api/export/archive", nil)
	reqExp.Header.Set("Accept-Encoding", "gzip")
	for _, c := range cookies {
		reqExp.AddCookie(c)
	}
	respExp, err := rawClient.Do(reqExp)
	if err != nil {
		t.Fatal(err)
	}
	respExp.Body.Close()
	if respExp.StatusCode != http.StatusOK || respExp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("expected 200 without gzip on /api/export/archive, got status=%d encoding=%q", respExp.StatusCode, respExp.Header.Get("Content-Encoding"))
	}

	// Verify embedded webui.Handler() sets no-cache on index.html and immutable on /assets/*
	reqIndex, _ := http.NewRequest(http.MethodGet, appSrv.URL+"/", nil)
	respIndex, err := rawClient.Do(reqIndex)
	if err != nil {
		t.Fatal(err)
	}
	indexBytes, _ := io.ReadAll(respIndex.Body)
	respIndex.Body.Close()
	if respIndex.StatusCode != http.StatusOK || !strings.Contains(respIndex.Header.Get("Cache-Control"), "no-cache") {
		t.Fatalf("expected 200 no-cache on /, got status=%d cache=%q", respIndex.StatusCode, respIndex.Header.Get("Cache-Control"))
	}
	if m := regexp.MustCompile(`(/assets/[^"'\s>]+\.js)`).FindSubmatch(indexBytes); len(m) == 2 {
		reqJS, _ := http.NewRequest(http.MethodGet, appSrv.URL+string(m[1]), nil)
		respJS, err := rawClient.Do(reqJS)
		if err != nil {
			t.Fatal(err)
		}
		respJS.Body.Close()
		if respJS.StatusCode != http.StatusOK || !strings.Contains(respJS.Header.Get("Cache-Control"), "immutable") {
			t.Fatalf("expected immutable Cache-Control on %s, got status=%d cache=%q", string(m[1]), respJS.StatusCode, respJS.Header.Get("Cache-Control"))
		}
	}
}

func TestFeedArchivePinnedScopeAndOPMLPreviewFlow(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "backups", "exports"} {
		_ = os.MkdirAll(filepath.Join(dir, sub), 0o755)
	}
	cfg := &config.Config{
		DataDir:           dir,
		AssetsDir:         filepath.Join(dir, "assets"),
		BackupsDir:        filepath.Join(dir, "backups"),
		ExportsDir:        filepath.Join(dir, "exports"),
		AllowPrivateFeeds: true,
	}
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, nil)
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	resp, err := client.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"owner","password":"strongpassword"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %v %v", err, resp)
	}
	resp.Body.Close()

	// Seed 1 folder + 2 feeds + 2 unread entries directly for deterministic assertions.
	fRes, _ := store.DB.Exec(`INSERT INTO folders(user_id, name) VALUES (1, '技术')`)
	folderID, _ := fRes.LastInsertId()
	r1, _ := store.DB.Exec(`INSERT INTO feeds(user_id, folder_id, title, feed_url, is_pinned) VALUES (1, ?, 'PinnedBlog', 'https://pinned.example.com/rss', 1)`, folderID)
	feed1ID, _ := r1.LastInsertId()
	r2, _ := store.DB.Exec(`INSERT INTO feeds(user_id, folder_id, title, feed_url, is_pinned) VALUES (1, ?, 'QuietBlog', 'https://quiet.example.com/rss', 1)`, folderID)
	feed2ID, _ := r2.LastInsertId()
	_, _ = store.DB.Exec(`INSERT INTO entries(user_id, feed_id, guid, title, is_read) VALUES (1, ?, 'g1', 'PinnedPost', 0)`, feed1ID)
	_, _ = store.DB.Exec(`INSERT INTO entries(user_id, feed_id, guid, title, is_read) VALUES (1, ?, 'g2', 'QuietPost', 0)`, feed2ID)

	// Archive feed2 -> is_pinned must be cleared, folder_id preserved, total_unread excludes feed2, pinned_unread == 1.
	reqArch, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/feeds/%d", appSrv.URL, feed2ID), strings.NewReader(`{"is_archived":true}`))
	reqArch.Header.Set("Content-Type", "application/json")
	respArch, err := client.Do(reqArch)
	if err != nil || respArch.StatusCode != http.StatusOK {
		t.Fatalf("archive feed2 failed: err=%v resp=%v", err, respArch)
	}
	var updatedFeed2 db.Feed
	_ = json.NewDecoder(respArch.Body).Decode(&updatedFeed2)
	respArch.Body.Close()
	if !updatedFeed2.IsArchived || updatedFeed2.IsPinned || updatedFeed2.FolderID == nil || *updatedFeed2.FolderID != folderID {
		t.Fatalf("expected archived=true pinned=false folder=%d, got %+v", folderID, updatedFeed2)
	}

	// Verify GET /api/feeds unread counters.
	respFeeds, _ := client.Get(appSrv.URL + "/api/feeds")
	var feedsPayload struct {
		Feeds        []db.Feed `json:"feeds"`
		TotalUnread  int       `json:"total_unread"`
		PinnedUnread int       `json:"pinned_unread"`
	}
	_ = json.NewDecoder(respFeeds.Body).Decode(&feedsPayload)
	respFeeds.Body.Close()
	if feedsPayload.TotalUnread != 1 || feedsPayload.PinnedUnread != 1 || len(feedsPayload.Feeds) != 2 {
		t.Fatalf("unexpected feed unread counts: total=%d pinned=%d count=%d", feedsPayload.TotalUnread, feedsPayload.PinnedUnread, len(feedsPayload.Feeds))
	}

	// Verify scope=all & scope=folder exclude archived feed2, scope=pinned returns only feed1, scope=archived returns only feed2, scope=feed still opens feed2.
	checkScope := func(qs string, wantTitles ...string) {
		t.Helper()
		r, err := client.Get(appSrv.URL + "/api/entries?" + qs)
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/entries?%s failed: %v %v", qs, err, r)
		}
		var out struct {
			Entries []db.Entry `json:"entries"`
			Total   int        `json:"total"`
		}
		_ = json.NewDecoder(r.Body).Decode(&out)
		r.Body.Close()
		if out.Total != len(wantTitles) || len(out.Entries) != len(wantTitles) {
			t.Fatalf("scope %s: want %v, got total=%d entries=%+v", qs, wantTitles, out.Total, out.Entries)
		}
		for i, want := range wantTitles {
			if out.Entries[i].Title != want {
				t.Fatalf("scope %s[%d]: want %q, got %q", qs, i, want, out.Entries[i].Title)
			}
		}
	}
	checkScope("scope=all", "PinnedPost")
	checkScope("scope=all&only_unread=true", "PinnedPost")
	checkScope(fmt.Sprintf("scope=folder&target_id=%d", folderID), "PinnedPost")
	checkScope("scope=pinned", "PinnedPost")
	checkScope("scope=archived", "QuietPost")
	checkScope(fmt.Sprintf("scope=feed&target_id=%d", feed2ID), "QuietPost")

	// Mark all as read must NOT touch archived feed2's unread entry.
	respMarkAll, err := client.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(`{"scope":"all"}`))
	if err != nil || respMarkAll.StatusCode != http.StatusOK {
		t.Fatalf("mark-read all failed: %v %v", err, respMarkAll)
	}
	respMarkAll.Body.Close()
	checkScope("scope=all&only_unread=true")
	checkScope("scope=archived&only_unread=true", "QuietPost")

	// start_page="pinned" must be accepted by PUT /api/settings.
	reqStart, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"start_page":"pinned"}}`))
	reqStart.Header.Set("Content-Type", "application/json")
	respStart, err := client.Do(reqStart)
	if err != nil || respStart.StatusCode != http.StatusOK {
		t.Fatalf("PUT start_page=pinned failed: %v %v", err, respStart)
	}
	respStart.Body.Close()

	// Test POST /api/opml/preview & POST /api/opml/import-selected.
	opmlXML := `<?xml version="1.0" encoding="UTF-8"?>
<opml version="2.0"><body>
  <outline text="精选" title="精选">
    <outline text="PinnedBlog" xmlUrl="https://pinned.example.com/rss" />
    <outline text="QuietBlog" xmlUrl="https://quiet.example.com/rss" />
    <outline text="FreshBlog" xmlUrl="https://fresh.example.com/rss" />
  </outline>
</body></opml>`
	respPrev, err := client.Post(appSrv.URL+"/api/opml/preview", "application/xml", strings.NewReader(opmlXML))
	if err != nil || respPrev.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/opml/preview failed: %v %v", err, respPrev)
	}
	var prevOut struct {
		Summary struct {
			Total         int `json:"total"`
			NewCount      int `json:"new_count"`
			ActiveCount   int `json:"active_count"`
			ArchivedCount int `json:"archived_count"`
		} `json:"summary"`
	}
	_ = json.NewDecoder(respPrev.Body).Decode(&prevOut)
	respPrev.Body.Close()
	if prevOut.Summary.Total != 3 || prevOut.Summary.ActiveCount != 1 || prevOut.Summary.ArchivedCount != 1 || prevOut.Summary.NewCount != 1 {
		t.Fatalf("unexpected preview summary: %+v", prevOut.Summary)
	}

	// Confirm importing QuietBlog (unarchive) only; FreshBlog stays unimported.
	respSel, err := client.Post(appSrv.URL+"/api/opml/import-selected", "application/json", strings.NewReader(`{
		"items":[{"feed_url":"https://quiet.example.com/rss","title":"QuietBlog","folder_name":"精选"}]
	}`))
	if err != nil || respSel.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/opml/import-selected failed: %v %v", err, respSel)
	}
	var selOut struct {
		ImportedFeeds   int `json:"imported_feeds"`
		UnarchivedFeeds int `json:"unarchived_feeds"`
		CreatedFolders  int `json:"created_folders"`
	}
	_ = json.NewDecoder(respSel.Body).Decode(&selOut)
	respSel.Body.Close()
	if selOut.UnarchivedFeeds != 1 || selOut.ImportedFeeds != 0 || selOut.CreatedFolders != 0 {
		t.Fatalf("unexpected import-selected result (must not create orphan folder): %+v", selOut)
	}
	checkScope("scope=archived")
	checkScope("scope=all&only_unread=true", "QuietPost")
}

func TestBatch1SecurityFixes(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.Config{
		DataDir:           dataDir,
		AssetsDir:         store.AssetsDir,
		BackupsDir:        store.BackupsDir,
		ExportsDir:        store.ExportsDir,
		AllowPrivateFeeds: true,
	}

	var mu sync.Mutex
	var thirdPartySawCookie, sameHostSawCookie bool
	thirdPartySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			mu.Lock()
			thirdPartySawCookie = true
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><article><p>Third-party fulltext article content long enough to extract cleanly.</p></article></body></html>`))
	}))
	defer thirdPartySrv.Close()

	sameHostSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Cookie"), "secret=tok") {
			mu.Lock()
			sameHostSawCookie = true
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><article><p>Same-host fulltext article content long enough to extract cleanly.</p></article></body></html>`))
	}))
	defer sameHostSrv.Close()

	authSvc := auth.NewService(store, false)
	fetcherSvc := fetcher.NewService(store, "", true)
	mediaSvc := media.NewService(store)
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()
	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	adminJar, _ := cookiejar.New(nil)
	adminClient := &http.Client{Jar: adminJar}
	bobJar, _ := cookiejar.New(nil)
	bobClient := &http.Client{Jar: bobJar}

	resp, err := adminClient.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %v %v", resp, err)
	}
	resp.Body.Close()

	resp, err = adminClient.Post(appSrv.URL+"/api/admin/users", "application/json", strings.NewReader(`{"username":"bob","password":"password123","role":"user"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create bob failed: %v %v", resp, err)
	}
	resp.Body.Close()

	resp, err = bobClient.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"bob","password":"password123"}`))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("bob login failed: %v %v", resp, err)
	}
	resp.Body.Close()

	// 1. handleCreateFeed must reject non-http schemes and internal feedweir:// URLs, and sanitize site_url
	for _, badURL := range []string{"feedweir://clipper", "feedweir://custom", "javascript:alert(1)", "file:///etc/passwd"} {
		body := fmt.Sprintf(`{"feed_url":%q,"title":"Bad"}`, badURL)
		r, err := adminClient.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(body))
		if err != nil || r.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 creating feed %q, got err=%v status=%v", badURL, err, r.StatusCode)
		}
		r.Body.Close()
	}
	rCreate, err := adminClient.Post(appSrv.URL+"/api/feeds", "application/json", strings.NewReader(
		fmt.Sprintf(`{"feed_url":%q,"site_url":"javascript:alert(1)","title":"CookieFeed","request_cookie":"secret=tok"}`, sameHostSrv.URL+"/feed.xml"),
	))
	if err != nil || rCreate.StatusCode != http.StatusCreated {
		t.Fatalf("create CookieFeed failed: %v %v", err, rCreate.StatusCode)
	}
	var createdFeed db.Feed
	_ = json.NewDecoder(rCreate.Body).Decode(&createdFeed)
	rCreate.Body.Close()
	if createdFeed.SiteURL != "" {
		t.Fatalf("expected javascript: site_url sanitized to empty string, got %q", createdFeed.SiteURL)
	}

	// 2. Manual fulltext fetch must NOT send feed's request_cookie to untrusted third-party entry.URL
	// Use "localhost" (distinct hostname from "127.0.0.1") so BuildAllowedCookieHosts differentiates the two origins.
	thirdPartyURL := strings.Replace(thirdPartySrv.URL, "127.0.0.1", "localhost", 1) + "/post"
	eThirdRes, err := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, url) VALUES (1, ?, 'g-third', 'ThirdParty', ?)`, createdFeed.ID, thirdPartyURL)
	if err != nil {
		t.Fatal(err)
	}
	eThirdID, _ := eThirdRes.LastInsertId()
	eSameRes, err := store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, url) VALUES (1, ?, 'g-same', 'SameHost', ?)`, createdFeed.ID, sameHostSrv.URL+"/post")
	if err != nil {
		t.Fatal(err)
	}
	eSameID, _ := eSameRes.LastInsertId()

	rFT1, err := adminClient.Post(fmt.Sprintf("%s/api/entries/%d/fulltext", appSrv.URL, eThirdID), "application/json", nil)
	if err != nil || rFT1.StatusCode != http.StatusOK {
		t.Fatalf("fetch third-party fulltext failed: %v %v", err, rFT1.StatusCode)
	}
	rFT1.Body.Close()
	rFT2, err := adminClient.Post(fmt.Sprintf("%s/api/entries/%d/fulltext", appSrv.URL, eSameID), "application/json", nil)
	if err != nil || rFT2.StatusCode != http.StatusOK {
		t.Fatalf("fetch same-host fulltext failed: %v %v", err, rFT2.StatusCode)
	}
	rFT2.Body.Close()

	mu.Lock()
	gotThird, gotSame := thirdPartySawCookie, sameHostSawCookie
	mu.Unlock()
	if gotThird {
		t.Fatalf("request_cookie leaked to third-party entry.URL during manual fulltext fetch!")
	}
	if !gotSame {
		t.Fatalf("expected request_cookie sent to same-host entry.URL matching feed_url")
	}

	// 3. Per-user media asset ownership enforcement on GET /api/media/asset and POST /api/media/sign
	feedAssetRel := db.BuildFeedAssetDir(createdFeed.ID, "CookieFeed") + "/" + strings.Repeat("7", 64) + ".png"
	legacyAssetRel := "cc/" + strings.Repeat("8", 64) + ".png"
	for _, rel := range []string{feedAssetRel, legacyAssetRel} {
		full := filepath.Join(store.AssetsDir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		_ = os.WriteFile(full, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, 0o644)
	}
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, content_html) VALUES (1, NULL, 'g-legacy', 'Legacy', ?)`, `<img src="/api/media/asset/`+legacyAssetRel+`">`)

	for _, rel := range []string{feedAssetRel, legacyAssetRel} {
		rA, _ := adminClient.Get(appSrv.URL + "/api/media/asset/" + rel)
		rA.Body.Close()
		if rA.StatusCode != http.StatusOK {
			t.Fatalf("expected owner 200 on %s, got %d", rel, rA.StatusCode)
		}
		rB, _ := bobClient.Get(appSrv.URL + "/api/media/asset/" + rel)
		rB.Body.Close()
		if rB.StatusCode != http.StatusNotFound {
			t.Fatalf("expected non-owner 404 on %s, got %d", rel, rB.StatusCode)
		}
		rSignB, _ := bobClient.Post(appSrv.URL+"/api/media/sign", "application/json", strings.NewReader(fmt.Sprintf(`{"paths":["/api/media/asset/%s"]}`, rel)))
		rSignB.Body.Close()
		if rSignB.StatusCode != http.StatusForbidden {
			t.Fatalf("expected non-owner 403 signing %s, got %d", rel, rSignB.StatusCode)
		}
	}
}

func TestMarkReadWatermarkQueryAndOfflineLWW(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.Config{
		DataDir:           dataDir,
		AssetsDir:         store.AssetsDir,
		BackupsDir:        store.BackupsDir,
		ExportsDir:        store.ExportsDir,
		AllowPrivateFeeds: true,
	}
	authSvc := auth.NewService(store, false)
	apiSrv := NewServer(cfg, store, authSvc, fetcher.NewService(store, "", true), media.NewService(store), webui.Handler())
	defer apiSrv.Wait()
	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	resp, err := client.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %v %v", resp, err)
	}
	resp.Body.Close()

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'F1', 'https://f1.example/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	tOld := time.Now().UTC().Add(-2 * time.Hour)
	tMid := time.Now().UTC().Add(-1 * time.Hour)
	tNew := time.Now().UTC().Add(-5 * time.Minute)

	ins := func(guid, title string, createdAt time.Time, readUpdatedAt any) int64 {
		res, iErr := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, summary, content_html, is_read, created_at, published_at, read_updated_at)
			VALUES (1, ?, ?, ?, '', '<p>body</p>', 0, ?, ?, ?)
		`, feedID, guid, title, createdAt, createdAt, readUpdatedAt)
		if iErr != nil {
			t.Fatal(iErr)
		}
		id, _ := res.LastInsertId()
		_ = store.SyncEntryFTS(ctx, id, title, "", "body", "")
		return id
	}

	eMatch := ins("m1", "Rust release notes", tOld, nil)
	eOther := ins("m2", "Go release notes", tOld, nil)
	eNewer := ins("m3", "Brand new post", tNew, nil)
	eReunread := ins("m4", "Marked unread later", tOld, tNew)

	// 1. Query-scoped mark-read only marks entries matching "Rust"
	rQ, err := client.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"feed","target_id":%d,"q":"Rust"}`, feedID),
	))
	if err != nil || rQ.StatusCode != http.StatusOK {
		t.Fatalf("query mark-read failed: %v %v", err, rQ.StatusCode)
	}
	rQ.Body.Close()
	assertRead := func(id int64, want int) {
		t.Helper()
		var got int
		if err := store.DB.QueryRowContext(ctx, `SELECT is_read FROM entries WHERE id = ?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("entry %d is_read = %d, want %d", id, got, want)
		}
	}
	assertRead(eMatch, 1)
	assertRead(eOther, 0)
	assertRead(eNewer, 0)
	assertRead(eReunread, 0)

	// 2. Offline mark_scope_read with client_ts = tMid must NOT swallow eNewer (created after tMid)
	//    and must NOT clobber eReunread (read_updated_at > tMid).
	rSync, err := client.Post(appSrv.URL+"/api/sync/mutations", "application/json", strings.NewReader(
		fmt.Sprintf(`{"mutations":[{"client_mutation_id":"ms-1","op":"mark_scope_read","scope":"feed","target_id":%d,"client_ts":%q}]}`, feedID, tMid.Format(time.RFC3339)),
	))
	if err != nil || rSync.StatusCode != http.StatusOK {
		t.Fatalf("sync mark_scope_read failed: %v %v", err, rSync.StatusCode)
	}
	rSync.Body.Close()
	assertRead(eOther, 1)
	assertRead(eNewer, 0)
	assertRead(eReunread, 0)

	// 3. Quote-only search query must match nothing instead of marking entire scope read
	rEmptyQ, err := client.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"feed","target_id":%d,"q":"\"\""}`, feedID),
	))
	if err != nil || rEmptyQ.StatusCode != http.StatusOK {
		t.Fatalf("quote-only query mark-read failed: %v %v", err, rEmptyQ.StatusCode)
	}
	rEmptyQ.Body.Close()
	assertRead(eNewer, 0)
	assertRead(eReunread, 0)

	// 5. Future `before` value must be clamped to <= now+5m so read_updated_at cannot be poisoned into far future
	farFuture := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	rFut, err := client.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"feed","target_id":%d,"before":%q}`, feedID, farFuture),
	))
	if err != nil || rFut.StatusCode != http.StatusOK {
		t.Fatalf("future before mark-read failed: %v %v", err, rFut.StatusCode)
	}
	rFut.Body.Close()
	var gotUpdated time.Time
	if err := store.DB.QueryRowContext(ctx, `SELECT read_updated_at FROM entries WHERE id = ?`, eNewer).Scan(&gotUpdated); err != nil {
		t.Fatal(err)
	}
	if gotUpdated.After(time.Now().UTC().Add(10 * time.Minute)) {
		t.Fatalf("expected read_updated_at clamped near now, got %s", gotUpdated)
	}

	// 6. RFC3339 'T'-separator created_at/read_updated_at rows are normalized consistently
	tIso := time.Now().UTC().Add(-30 * time.Minute).Format(time.RFC3339)
	resIso, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, summary, content_html, is_read, created_at, published_at)
		VALUES (1, ?, 'm5-iso', 'ISO8601 entry', '', '<p>body</p>', 0, ?, ?)
	`, feedID, tIso, tIso)
	if err != nil {
		t.Fatal(err)
	}
	eIso, _ := resIso.LastInsertId()
	rIso, err := client.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"feed","target_id":%d,"before":%q}`, feedID, time.Now().UTC().Add(-15*time.Minute).Format(time.RFC3339)),
	))
	if err != nil || rIso.StatusCode != http.StatusOK {
		t.Fatalf("iso before mark-read failed: %v %v", err, rIso.StatusCode)
	}
	rIso.Body.Close()
	assertRead(eIso, 1)
}

func TestHandleHealthDuringBackupInProgress(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	srv := NewServer(&config.Config{DataDir: dir}, store, auth.NewService(store, false), nil, nil, webui.Handler())
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("expected healthy 200 response, got %d %s", rec.Code, rec.Body.String())
	}
	// Occupy the single SQLite pool slot so ExportSnapshotTo sets backupActive and waits on VACUUM INTO.
	tx, err := store.DB.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	snapPath := filepath.Join(dir, "health-snap.db")
	expErrCh := make(chan error, 1)
	go func() {
		expErrCh <- store.ExportSnapshotTo(context.Background(), snapPath)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !store.IsBackupInProgress() {
		time.Sleep(5 * time.Millisecond)
	}
	if !store.IsBackupInProgress() {
		_ = tx.Rollback()
		t.Fatalf("expected IsBackupInProgress=true while ExportSnapshotTo is active")
	}

	mReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	mRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(mRec, mReq)
	if mRec.Code != http.StatusOK || !strings.Contains(mRec.Body.String(), `"maintenance":"backup_in_progress"`) {
		_ = tx.Rollback()
		t.Fatalf("expected 200 maintenance response during backup, got %d %s", mRec.Code, mRec.Body.String())
	}

	_ = tx.Rollback()
	if expErr := <-expErrCh; expErr != nil {
		t.Fatalf("ExportSnapshotTo failed: %v", expErr)
	}
	if store.IsBackupInProgress() {
		t.Fatalf("expected IsBackupInProgress=false after ExportSnapshotTo finished")
	}
}

func TestTodayAndHistoryScopesAndSettings(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.Config{
		DataDir:           dataDir,
		AssetsDir:         store.AssetsDir,
		BackupsDir:        store.BackupsDir,
		ExportsDir:        store.ExportsDir,
		AllowPrivateFeeds: true,
	}
	authSvc := auth.NewService(store, false)
	apiSrv := NewServer(cfg, store, authSvc, fetcher.NewService(store, "", true), media.NewService(store), webui.Handler())
	defer apiSrv.Wait()
	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	jarA, _ := cookiejar.New(nil)
	clientA := &http.Client{Jar: jarA}
	resp, err := clientA.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %v %v", resp, err)
	}
	resp.Body.Close()

	// Create second user for isolation check.
	rCreate, err := clientA.Post(appSrv.URL+"/api/admin/users", "application/json", strings.NewReader(`{"username":"bob","password":"password123","role":"user"}`))
	if err != nil || rCreate.StatusCode != http.StatusCreated {
		t.Fatalf("create user bob failed: %v %v", err, rCreate.StatusCode)
	}
	rCreate.Body.Close()

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'Active', 'https://a.example/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	activeFeedID, _ := fRes.LastInsertId()

	mRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url, archived_at) VALUES (1, 'Muted', 'https://m.example/rss', CURRENT_TIMESTAMP)`)
	if err != nil {
		t.Fatal(err)
	}
	mutedFeedID, _ := mRes.LastInsertId()

	now := time.Now().UTC()
	recent := now.Add(-2 * time.Hour)
	old := now.Add(-48 * time.Hour)

	ins := func(feedID int64, guid, title string, pub time.Time) int64 {
		res, iErr := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, summary, content_html, is_read, published_at, created_at)
			VALUES (1, ?, ?, ?, '', '<p>body</p>', 0, ?, ?)
		`, feedID, guid, title, pub.Format(time.RFC3339), pub.Format(time.RFC3339))
		if iErr != nil {
			t.Fatal(iErr)
		}
		id, _ := res.LastInsertId()
		return id
	}

	eRecent := ins(activeFeedID, "t1", "Recent Post", recent)
	eOld := ins(activeFeedID, "t2", "Old Post", old)
	eFolded := ins(activeFeedID, "t4", "Folded Recent Post", recent)
	if _, err := store.DB.ExecContext(ctx, `UPDATE entries SET archived_at = CURRENT_TIMESTAMP WHERE id = ?`, eFolded); err != nil {
		t.Fatal(err)
	}
	_ = ins(mutedFeedID, "t3", "Muted Recent Post", recent)

	sinceStr := now.Add(-6 * time.Hour).Format(time.RFC3339)

	// Invalid since returns 400 on GET and mark-read.
	rBad, err := clientA.Get(appSrv.URL + "/api/entries?scope=today&since=not-a-date")
	if err != nil || rBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid since, got %v %v", rBad.StatusCode, err)
	}
	rBad.Body.Close()
	rBadMR, err := clientA.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(`{"scope":"today","since":"bad-ts"}`))
	if err != nil || rBadMR.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid mark-read since, got %v %v", rBadMR.StatusCode, err)
	}
	rBadMR.Body.Close()

	// Today scope excludes old, folded, and muted-feed entries (both explicit since and default 24h window).
	for _, queryURL := range []string{
		appSrv.URL + "/api/entries?scope=today&since=" + url.QueryEscape(sinceStr),
		appSrv.URL + "/api/entries?scope=today",
	} {
		rToday, err := clientA.Get(queryURL)
		if err != nil || rToday.StatusCode != http.StatusOK {
			t.Fatalf("today list failed (%s): %v %v", queryURL, err, rToday.StatusCode)
		}
		var todayPayload struct {
			Entries []db.Entry `json:"entries"`
			Total   int        `json:"total"`
		}
		if err := json.NewDecoder(rToday.Body).Decode(&todayPayload); err != nil {
			t.Fatal(err)
		}
		rToday.Body.Close()
		if todayPayload.Total != 1 || len(todayPayload.Entries) != 1 || todayPayload.Entries[0].ID != eRecent {
			t.Fatalf("expected only eRecent (%d) in today scope (%s), got total=%d entries=%+v", eRecent, queryURL, todayPayload.Total, todayPayload.Entries)
		}
	}

	// Mark eRecent and eOld opened; then re-open eRecent and confirm opened_at stays frozen while last_opened_at advances and sync_seq stays unchanged.
	patchOpened := func(id int64) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/entries/%d", appSrv.URL, id), strings.NewReader(`{"opened":true}`))
		req.Header.Set("Content-Type", "application/json")
		r, pErr := clientA.Do(req)
		if pErr != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("patch opened %d failed: %v %v", id, pErr, r.StatusCode)
		}
		r.Body.Close()
	}
	var seqBefore int64
	_ = store.DB.QueryRowContext(ctx, `SELECT sync_seq FROM entries WHERE id = ?`, eRecent).Scan(&seqBefore)
	patchOpened(eRecent)
	var firstOpenedAt string
	_ = store.DB.QueryRowContext(ctx, `SELECT COALESCE(opened_at, '') FROM entries WHERE id = ?`, eRecent).Scan(&firstOpenedAt)
	time.Sleep(15 * time.Millisecond)
	patchOpened(eOld)
	time.Sleep(15 * time.Millisecond)
	patchOpened(eRecent)
	var seqAfter int64
	var openedAfter string
	_ = store.DB.QueryRowContext(ctx, `SELECT sync_seq, COALESCE(opened_at, '') FROM entries WHERE id = ?`, eRecent).Scan(&seqAfter, &openedAfter)
	if seqAfter != seqBefore {
		t.Fatalf("expected opened=true not to bump sync_seq: before=%d after=%d", seqBefore, seqAfter)
	}
	if firstOpenedAt == "" || openedAfter != firstOpenedAt {
		t.Fatalf("expected opened_at to stay frozen on re-open: before=%q after=%q", firstOpenedAt, openedAfter)
	}

	rHist, err := clientA.Get(appSrv.URL + "/api/entries?scope=history")
	if err != nil || rHist.StatusCode != http.StatusOK {
		t.Fatalf("history list failed: %v %v", err, rHist.StatusCode)
	}
	var histPayload struct {
		Entries []db.Entry `json:"entries"`
		Total   int        `json:"total"`
	}
	if err := json.NewDecoder(rHist.Body).Decode(&histPayload); err != nil {
		t.Fatal(err)
	}
	rHist.Body.Close()
	if histPayload.Total != 2 || histPayload.Entries[0].ID != eRecent || histPayload.Entries[1].ID != eOld {
		t.Fatalf("expected history ordered [eRecent=%d, eOld=%d], got %+v", eRecent, eOld, histPayload.Entries)
	}

	// Mark today scope read marks only eRecent read.
	rMR, err := clientA.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"today","since":"%s"}`, sinceStr),
	))
	if err != nil || rMR.StatusCode != http.StatusOK {
		t.Fatalf("today mark-read failed: %v %v", err, rMR.StatusCode)
	}
	rMR.Body.Close()
	var readRecent, readOld int
	_ = store.DB.QueryRowContext(ctx, `SELECT is_read FROM entries WHERE id = ?`, eRecent).Scan(&readRecent)
	_ = store.DB.QueryRowContext(ctx, `SELECT is_read FROM entries WHERE id = ?`, eOld).Scan(&readOld)
	if readRecent != 1 || readOld != 0 {
		t.Fatalf("expected eRecent read=1, eOld read=0; got %d, %d", readRecent, readOld)
	}

	// Mark history scope read marks remaining opened unread entry (eOld) read.
	rMRHist, err := clientA.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(`{"scope":"history"}`))
	if err != nil || rMRHist.StatusCode != http.StatusOK {
		t.Fatalf("history mark-read failed: %v %v", err, rMRHist.StatusCode)
	}
	rMRHist.Body.Close()
	_ = store.DB.QueryRowContext(ctx, `SELECT is_read FROM entries WHERE id = ?`, eOld).Scan(&readOld)
	if readOld != 1 {
		t.Fatalf("expected eOld read=1 after history mark-read, got %d", readOld)
	}

	// Second user bob sees empty history (strict multi-user isolation).
	jarB, _ := cookiejar.New(nil)
	clientB := &http.Client{Jar: jarB}
	rLoginB, err := clientB.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"bob","password":"password123"}`))
	if err != nil || rLoginB.StatusCode != http.StatusOK {
		t.Fatalf("login bob failed: %v %v", err, rLoginB.StatusCode)
	}
	rLoginB.Body.Close()
	rHistB, err := clientB.Get(appSrv.URL + "/api/entries?scope=history")
	if err != nil || rHistB.StatusCode != http.StatusOK {
		t.Fatalf("bob history failed: %v %v", err, rHistB.StatusCode)
	}
	var histB struct {
		Total int `json:"total"`
	}
	_ = json.NewDecoder(rHistB.Body).Decode(&histB)
	rHistB.Body.Close()
	if histB.Total != 0 {
		t.Fatalf("expected bob history total=0, got %d", histB.Total)
	}

	// New user settings list_infinite_scroll, start_page=today|history, and last_workspace_state validate cleanly.
	if err := store.UpdateSettingsForUser(ctx, 1, true, map[string]string{
		"list_infinite_scroll": "false",
		"start_page":           "today",
		"last_workspace_state": `{"scope":"today","target_id":0,"label":"今日"}`,
	}); err != nil {
		t.Fatalf("expected today start_page & workspace valid, got %v", err)
	}
	if err := store.UpdateSettingsForUser(ctx, 1, true, map[string]string{
		"start_page":           "history",
		"last_workspace_state": `{"scope":"history","target_id":0,"label":"最近阅读"}`,
	}); err != nil {
		t.Fatalf("expected history start_page & workspace valid, got %v", err)
	}
	if err := store.UpdateSettingsForUser(ctx, 1, true, map[string]string{
		"list_infinite_scroll": "maybe",
	}); !errors.Is(err, db.ErrInvalidSetting) {
		t.Fatalf("expected ErrInvalidSetting for list_infinite_scroll=maybe, got %v", err)
	}
}

func TestMarkReadPublishedBeforeAndMarkUnread(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.Config{
		DataDir:           dataDir,
		AssetsDir:         store.AssetsDir,
		BackupsDir:        store.BackupsDir,
		ExportsDir:        store.ExportsDir,
		AllowPrivateFeeds: true,
	}
	authSvc := auth.NewService(store, false)
	apiSrv := NewServer(cfg, store, authSvc, fetcher.NewService(store, "", true), media.NewService(store), webui.Handler())
	defer apiSrv.Wait()
	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	jarA, _ := cookiejar.New(nil)
	clientA := &http.Client{Jar: jarA}
	resp, err := clientA.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"alice","password":"password123"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup alice failed: %v %v", err, resp)
	}
	resp.Body.Close()

	// Create second user bob for cross-user isolation tests.
	rBob, err := clientA.Post(appSrv.URL+"/api/admin/users", "application/json", strings.NewReader(`{"username":"bob","password":"password123","role":"user"}`))
	if err != nil || rBob.StatusCode != http.StatusCreated {
		t.Fatalf("create bob failed: %v %v", err, rBob)
	}
	rBob.Body.Close()
	jarB, _ := cookiejar.New(nil)
	clientB := &http.Client{Jar: jarB}
	rLoginB, err := clientB.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"bob","password":"password123"}`))
	if err != nil || rLoginB.StatusCode != http.StatusOK {
		t.Fatalf("login bob failed: %v %v", err, rLoginB)
	}
	rLoginB.Body.Close()

	// 1. Bootstrap capabilities advertised additively.
	rBoot, err := clientA.Get(appSrv.URL + "/api/sync/bootstrap")
	if err != nil || rBoot.StatusCode != http.StatusOK {
		t.Fatalf("bootstrap failed: %v %v", err, rBoot)
	}
	var boot struct {
		Capabilities map[string]bool `json:"capabilities"`
	}
	if err := json.NewDecoder(rBoot.Body).Decode(&boot); err != nil {
		rBoot.Body.Close()
		t.Fatal(err)
	}
	rBoot.Body.Close()
	if !boot.Capabilities["mark_read_published_before"] || !boot.Capabilities["mark_unread"] {
		t.Fatalf("expected bootstrap capabilities true, got %+v", boot.Capabilities)
	}

	// Setup feed and test entries for alice.
	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'F1', 'https://f1.example/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	now := time.Now().UTC().Truncate(time.Second)
	before := now.Add(-10 * time.Minute)
	ins := func(guid string, publishedAt, createdAt time.Time, isRead int, readUpdatedAt any) int64 {
		res, iErr := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, summary, content_html, is_read, published_at, created_at, read_updated_at)
			VALUES (1, ?, ?, ?, '', '<p>body</p>', ?, ?, ?, ?)
		`, feedID, guid, guid, isRead, publishedAt, createdAt, readUpdatedAt)
		if iErr != nil {
			t.Fatal(iErr)
		}
		id, _ := res.LastInsertId()
		return id
	}
	assertRead := func(id int64, want int) {
		t.Helper()
		var got int
		if err := store.DB.QueryRowContext(ctx, `SELECT is_read FROM entries WHERE id = ?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("entry %d is_read = %d, want %d", id, got, want)
		}
	}

	eOldMatch := ins("old-match", now.Add(-10*24*time.Hour), now.Add(-2*time.Hour), 0, nil)
	eNewerPub := ins("newer-pub", now.Add(-7*24*time.Hour+time.Second), now.Add(-2*time.Hour), 0, nil)
	eNewerCreated := ins("newer-created", now.Add(-10*24*time.Hour), now.Add(-2*time.Minute), 0, nil)
	eAlreadyRead := ins("already-read", now.Add(-10*24*time.Hour), now.Add(-2*time.Hour), 1, nil)
	eReunread := ins("reunread", now.Add(-10*24*time.Hour), now.Add(-2*time.Hour), 0, now.Add(-2*time.Minute))

	// 2. Non-UTC RFC3339 published_before (+08:00) filters accurately and writes monotonic nowUTC (not published_before or stale before).
	plus8 := time.FixedZone("UTC+8", 8*3600)
	cutoffPlus8 := now.Add(-7 * 24 * time.Hour).In(plus8).Format(time.RFC3339)
	rMR, err := clientA.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"feed","target_id":%d,"published_before":%q,"before":%q}`, feedID, cutoffPlus8, before.Format(time.RFC3339)),
	))
	if err != nil || rMR.StatusCode != http.StatusOK {
		t.Fatalf("published_before mark-read failed: %v %v", err, rMR)
	}
	var mrResp struct {
		OK             bool    `json:"ok"`
		MarkedCount    int     `json:"marked_count"`
		Undoable       bool    `json:"undoable"`
		MarkedEntryIDs []int64 `json:"marked_entry_ids"`
		ServerTime     string  `json:"server_time"`
	}
	if err := json.NewDecoder(rMR.Body).Decode(&mrResp); err != nil {
		rMR.Body.Close()
		t.Fatal(err)
	}
	rMR.Body.Close()
	if !mrResp.OK || mrResp.MarkedCount != 1 || !mrResp.Undoable || len(mrResp.MarkedEntryIDs) != 1 || mrResp.MarkedEntryIDs[0] != eOldMatch {
		t.Fatalf("unexpected mark-read response: %+v", mrResp)
	}
	if mrResp.ServerTime == "" {
		t.Fatalf("expected server_time in mark-read response")
	}
	assertRead(eOldMatch, 1)
	assertRead(eNewerPub, 0)
	assertRead(eNewerCreated, 0)
	assertRead(eAlreadyRead, 1)
	assertRead(eReunread, 0)

	var writtenTS time.Time
	if err := store.DB.QueryRowContext(ctx, `SELECT read_updated_at FROM entries WHERE id = ?`, eOldMatch).Scan(&writtenTS); err != nil {
		t.Fatal(err)
	}
	if writtenTS.Before(now.Add(-2 * time.Second)) {
		t.Fatalf("expected online mark-read read_updated_at >= now, got %s (now=%s)", writtenTS, now)
	}

	// 3. Stale page offline LWW protection: older offline set_read(false) must be skipped as conflict.
	staleClientTS := now.Add(-1 * time.Hour).Format(time.RFC3339)
	rMut, err := clientA.Post(appSrv.URL+"/api/sync/mutations", "application/json", strings.NewReader(
		fmt.Sprintf(`{"mutations":[{"client_mutation_id":"old-unread","op":"set_read","entry_id":%d,"value":false,"client_ts":%q}]}`, eOldMatch, staleClientTS),
	))
	if err != nil || rMut.StatusCode != http.StatusOK {
		t.Fatalf("sync mutation failed: %v %v", err, rMut)
	}
	var mutResp struct {
		Results []struct {
			OK              bool `json:"ok"`
			ConflictSkipped bool `json:"conflict_skipped"`
		} `json:"results"`
	}
	_ = json.NewDecoder(rMut.Body).Decode(&mutResp)
	rMut.Body.Close()
	if len(mutResp.Results) != 1 || !mutResp.Results[0].ConflictSkipped {
		t.Fatalf("expected stale offline set_read(false) skipped, got %+v", mutResp)
	}
	assertRead(eOldMatch, 1)

	// 4. Mark-unread restores eOldMatch with monotonic read_updated_at even when prior timestamp is in slight future (+2m).
	futureTS := time.Now().UTC().Add(2 * time.Minute)
	if _, err := store.DB.ExecContext(ctx, `UPDATE entries SET read_updated_at = ? WHERE id = ?`, futureTS, eOldMatch); err != nil {
		t.Fatal(err)
	}
	rMU, err := clientA.Post(appSrv.URL+"/api/entries/mark-unread", "application/json", strings.NewReader(
		fmt.Sprintf(`{"entry_ids":[%d]}`, eOldMatch),
	))
	if err != nil || rMU.StatusCode != http.StatusOK {
		t.Fatalf("mark-unread failed: %v %v", err, rMU)
	}
	var muResp struct {
		OK            bool   `json:"ok"`
		RestoredCount int    `json:"restored_count"`
		ServerTime    string `json:"server_time"`
	}
	_ = json.NewDecoder(rMU.Body).Decode(&muResp)
	rMU.Body.Close()
	if !muResp.OK || muResp.RestoredCount != 1 {
		t.Fatalf("unexpected mark-unread response: %+v", muResp)
	}
	assertRead(eOldMatch, 0)
	var afterUndoTS time.Time
	if err := store.DB.QueryRowContext(ctx, `SELECT read_updated_at FROM entries WHERE id = ?`, eOldMatch).Scan(&afterUndoTS); err != nil {
		t.Fatal(err)
	}
	if !afterUndoTS.After(futureTS) {
		t.Fatalf("expected monotonic read_updated_at > %s after undo, got %s", futureTS, afterUndoTS)
	}

	// Using server_time from mark-unread allows immediate re-mark-read without same-second skipping.
	rMR2, err := clientA.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"feed","target_id":%d,"published_before":%q,"before":%q}`, feedID, cutoffPlus8, muResp.ServerTime),
	))
	if err != nil || rMR2.StatusCode != http.StatusOK {
		t.Fatalf("re-mark-read failed: %v %v", err, rMR2)
	}
	var mr2Resp struct {
		MarkedCount int `json:"marked_count"`
	}
	_ = json.NewDecoder(rMR2.Body).Decode(&mr2Resp)
	rMR2.Body.Close()
	// Advancing `before` to muResp.ServerTime (>= now) includes eOldMatch, eNewerCreated (created_at = now - 2m),
	// and eReunread (read_updated_at = now - 2m), while keeping eNewerPub (published_at = now - 7d + 1s) unread.
	if mr2Resp.MarkedCount != 3 {
		t.Fatalf("expected immediate re-mark-read to hit 3 entries using server_time, got %d", mr2Resp.MarkedCount)
	}
	assertRead(eOldMatch, 1)
	assertRead(eNewerCreated, 1)
	assertRead(eReunread, 1)
	assertRead(eNewerPub, 0)

	// 5. Partial restore after expired entry cleanup (protected entry preserved).
	eGone := ins("gone-id", now.Add(-20*24*time.Hour), now.Add(-2*time.Hour), 1, nil)
	_, _ = store.DB.ExecContext(ctx, `UPDATE entries SET is_read_later = 1 WHERE id = ?`, eOldMatch)
	_, _ = store.DB.ExecContext(ctx, `DELETE FROM entries WHERE id = ?`, eGone)
	rPart, err := clientA.Post(appSrv.URL+"/api/entries/mark-unread", "application/json", strings.NewReader(
		fmt.Sprintf(`{"entry_ids":[%d,%d]}`, eOldMatch, eGone),
	))
	if err != nil || rPart.StatusCode != http.StatusOK {
		t.Fatalf("partial mark-unread failed: %v %v", err, rPart)
	}
	var partResp struct {
		RestoredCount int `json:"restored_count"`
	}
	_ = json.NewDecoder(rPart.Body).Decode(&partResp)
	rPart.Body.Close()
	if partResp.RestoredCount != 1 {
		t.Fatalf("expected partial restored_count=1, got %d", partResp.RestoredCount)
	}

	// 6. Validation matrix on POST /api/entries/mark-read (all 400; empty scope without entry_ids remains 200).
	badBodies := []string{
		`{"scope":"all","published_before":"not-a-date"}`,
		fmt.Sprintf(`{"entry_ids":[%d],"published_before":%q}`, eOldMatch, cutoffPlus8),
		fmt.Sprintf(`{"scope":"today","published_before":%q}`, cutoffPlus8),
		fmt.Sprintf(`{"scope":"all","since":%q,"published_before":%q}`, now.Add(-24*time.Hour).Format(time.RFC3339), cutoffPlus8),
		fmt.Sprintf(`{"scope":"all","published_before":%q}`, now.Add(1*time.Hour).Format(time.RFC3339)),
		`{"scope":"unknown_scope"}`,
		`{"scope":"feed"}`,
		`{"scope":"folder","target_id":0}`,
		`{"scope":"tag","target_id":-1}`,
	}
	for _, b := range badBodies {
		rBad, bErr := clientA.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(b))
		if bErr != nil {
			t.Fatal(bErr)
		}
		rBad.Body.Close()
		if rBad.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for body %s, got %d", b, rBad.StatusCode)
		}
	}
	rEmptyScope, err := clientA.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(`{"scope":""}`))
	if err != nil || rEmptyScope.StatusCode != http.StatusOK {
		t.Fatalf("expected empty scope allowed (200), got %v %v", err, rEmptyScope)
	}
	rEmptyScope.Body.Close()

	// 7. mark-unread cross-user isolation, mcp/clipper 403, cross-origin CSRF 403, and 400 validation.
	seqBefore, err := store.GetLatestSyncSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rCross, err := clientB.Post(appSrv.URL+"/api/entries/mark-unread", "application/json", strings.NewReader(
		fmt.Sprintf(`{"entry_ids":[%d]}`, eAlreadyRead),
	))
	if err != nil || rCross.StatusCode != http.StatusOK {
		t.Fatalf("cross-user mark-unread failed: %v %v", err, rCross)
	}
	var crossResp struct {
		RestoredCount int `json:"restored_count"`
	}
	_ = json.NewDecoder(rCross.Body).Decode(&crossResp)
	rCross.Body.Close()
	if crossResp.RestoredCount != 0 {
		t.Fatalf("expected cross-user restored_count=0, got %d", crossResp.RestoredCount)
	}
	assertRead(eAlreadyRead, 1)
	seqAfter, err := store.GetLatestSyncSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if seqAfter != seqBefore {
		t.Fatalf("expected sync_seq unchanged on cross-user no-op, before=%d after=%d", seqBefore, seqAfter)
	}

	// Restricted MCP / Clipper tokens must be rejected with 403.
	for _, clientType := range []string{auth.ClientTypeMCP, auth.ClientTypeClipper} {
		_, tok, tErr := authSvc.CreateTokenForUser(ctx, 1, clientType, clientType+"-test")
		if tErr != nil {
			t.Fatal(tErr)
		}
		req, _ := http.NewRequest(http.MethodPost, appSrv.URL+"/api/entries/mark-unread", strings.NewReader(fmt.Sprintf(`{"entry_ids":[%d]}`, eAlreadyRead)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		rTok, tErr := http.DefaultClient.Do(req)
		if tErr != nil {
			t.Fatal(tErr)
		}
		rTok.Body.Close()
		if rTok.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for %s token, got %d", clientType, rTok.StatusCode)
		}
	}

	// Pure Cookie cross-origin POST must be blocked by CSRF check.
	reqCSRF, _ := http.NewRequest(http.MethodPost, appSrv.URL+"/api/entries/mark-unread", strings.NewReader(fmt.Sprintf(`{"entry_ids":[%d]}`, eAlreadyRead)))
	reqCSRF.Header.Set("Content-Type", "application/json")
	reqCSRF.Header.Set("Origin", "https://evil.example")
	rCSRF, err := clientA.Do(reqCSRF)
	if err != nil {
		t.Fatal(err)
	}
	rCSRF.Body.Close()
	if rCSRF.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin cookie request, got %d", rCSRF.StatusCode)
	}

	// Invalid entry_ids on mark-unread return 400.
	dupTooLong := make([]string, maxMarkReadUndoIDs+1)
	for i := range dupTooLong {
		dupTooLong[i] = "1"
	}
	for _, bad := range []string{
		`{"entry_ids":[]}`,
		`{"entry_ids":[0]}`,
		`{"entry_ids":[-5]}`,
		`{"entry_ids":[` + strings.Join(dupTooLong, ",") + `]}`,
	} {
		rBad, bErr := clientA.Post(appSrv.URL+"/api/entries/mark-unread", "application/json", strings.NewReader(bad))
		if bErr != nil {
			t.Fatal(bErr)
		}
		rBad.Body.Close()
		if rBad.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for mark-unread body %d bytes, got %d", len(bad), rBad.StatusCode)
		}
	}
}

func TestMarkReadUndoThresholdAndBatchPerf(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.Config{
		DataDir:           dataDir,
		AssetsDir:         store.AssetsDir,
		BackupsDir:        store.BackupsDir,
		ExportsDir:        store.ExportsDir,
		AllowPrivateFeeds: true,
	}
	authSvc := auth.NewService(store, false)
	apiSrv := NewServer(cfg, store, authSvc, fetcher.NewService(store, "", true), media.NewService(store), webui.Handler())
	defer apiSrv.Wait()
	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	resp, err := client.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %v %v", err, resp)
	}
	resp.Body.Close()

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'Bulk', 'https://bulk.example/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	insertBulk := func(prefix string, count int, pub time.Time) {
		tx, bErr := store.DB.BeginTx(ctx, nil)
		if bErr != nil {
			t.Fatal(bErr)
		}
		stmt, pErr := tx.PrepareContext(ctx, `INSERT INTO entries(user_id, feed_id, guid, title, summary, content_html, is_read, published_at, created_at) VALUES (1, ?, ?, 't', '', '', 0, ?, ?)`)
		if pErr != nil {
			_ = tx.Rollback()
			t.Fatal(pErr)
		}
		for i := 0; i < count; i++ {
			if _, eErr := stmt.ExecContext(ctx, feedID, fmt.Sprintf("%s-%d", prefix, i), pub, pub); eErr != nil {
				stmt.Close()
				_ = tx.Rollback()
				t.Fatal(eErr)
			}
		}
		stmt.Close()
		if cErr := tx.Commit(); cErr != nil {
			t.Fatal(cErr)
		}
	}

	// 0 matching
	r0, err := client.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"feed","target_id":%d,"published_before":%q}`, feedID, time.Now().UTC().Add(-24*time.Hour).Format(time.RFC3339)),
	))
	if err != nil || r0.StatusCode != http.StatusOK {
		t.Fatalf("0 mark-read failed: %v %v", err, r0)
	}
	var resp0 struct {
		MarkedCount    int     `json:"marked_count"`
		Undoable       bool    `json:"undoable"`
		MarkedEntryIDs []int64 `json:"marked_entry_ids"`
	}
	_ = json.NewDecoder(r0.Body).Decode(&resp0)
	r0.Body.Close()
	if resp0.MarkedCount != 0 || resp0.Undoable || len(resp0.MarkedEntryIDs) != 0 {
		t.Fatalf("expected 0/false/empty, got %+v", resp0)
	}

	// Exactly 2000 matching -> undoable with 2000 IDs, then undo all 2000.
	pubOld := time.Now().UTC().Add(-10 * 24 * time.Hour)
	insertBulk("k2000", 2000, pubOld)
	r2k, err := client.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"feed","target_id":%d,"published_before":%q}`, feedID, time.Now().UTC().Add(-24*time.Hour).Format(time.RFC3339)),
	))
	if err != nil || r2k.StatusCode != http.StatusOK {
		t.Fatalf("2000 mark-read failed: %v %v", err, r2k)
	}
	var resp2k struct {
		MarkedCount    int     `json:"marked_count"`
		Undoable       bool    `json:"undoable"`
		MarkedEntryIDs []int64 `json:"marked_entry_ids"`
	}
	_ = json.NewDecoder(r2k.Body).Decode(&resp2k)
	r2k.Body.Close()
	if resp2k.MarkedCount != 2000 || !resp2k.Undoable || len(resp2k.MarkedEntryIDs) != 2000 {
		t.Fatalf("expected 2000/true/len=2000, got count=%d undoable=%v ids=%d", resp2k.MarkedCount, resp2k.Undoable, len(resp2k.MarkedEntryIDs))
	}

	payloadIDs, _ := json.Marshal(map[string]any{"entry_ids": resp2k.MarkedEntryIDs})
	startUndo := time.Now()
	rUndo, err := client.Post(appSrv.URL+"/api/entries/mark-unread", "application/json", strings.NewReader(string(payloadIDs)))
	undoDur := time.Since(startUndo)
	if err != nil || rUndo.StatusCode != http.StatusOK {
		t.Fatalf("2000 mark-unread failed: %v %v", err, rUndo)
	}
	var undoResp struct {
		RestoredCount int `json:"restored_count"`
	}
	_ = json.NewDecoder(rUndo.Body).Decode(&undoResp)
	rUndo.Body.Close()
	if undoResp.RestoredCount != 2000 {
		t.Fatalf("expected restored_count=2000, got %d", undoResp.RestoredCount)
	}
	if undoDur >= 2*time.Second {
		t.Fatalf("2000 mark-unread took %s (>= 2s health timeout)", undoDur)
	}

	// 2001 matching -> all marked read, undoable=false, no truncated IDs.
	insertBulk("extra1", 1, pubOld)
	r2001, err := client.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"feed","target_id":%d,"published_before":%q}`, feedID, time.Now().UTC().Add(-24*time.Hour).Format(time.RFC3339)),
	))
	if err != nil || r2001.StatusCode != http.StatusOK {
		t.Fatalf("2001 mark-read failed: %v %v", err, r2001)
	}
	var resp2001 struct {
		MarkedCount    int     `json:"marked_count"`
		Undoable       bool    `json:"undoable"`
		MarkedEntryIDs []int64 `json:"marked_entry_ids"`
	}
	_ = json.NewDecoder(r2001.Body).Decode(&resp2001)
	r2001.Body.Close()
	if resp2001.MarkedCount != 2001 || resp2001.Undoable || len(resp2001.MarkedEntryIDs) != 0 {
		t.Fatalf("expected 2001/false/no ids, got count=%d undoable=%v ids=%d", resp2001.MarkedCount, resp2001.Undoable, len(resp2001.MarkedEntryIDs))
	}

	// 10,000 unread mark-read timing check (well under 2s health ping timeout).
	insertBulk("k10k", 10000, pubOld)
	start10k := time.Now()
	r10k, err := client.Post(appSrv.URL+"/api/entries/mark-read", "application/json", strings.NewReader(
		fmt.Sprintf(`{"scope":"feed","target_id":%d,"published_before":%q}`, feedID, time.Now().UTC().Add(-24*time.Hour).Format(time.RFC3339)),
	))
	dur10k := time.Since(start10k)
	if err != nil || r10k.StatusCode != http.StatusOK {
		t.Fatalf("10k mark-read failed: %v %v", err, r10k)
	}
	var resp10k struct {
		MarkedCount int  `json:"marked_count"`
		Undoable    bool `json:"undoable"`
	}
	_ = json.NewDecoder(r10k.Body).Decode(&resp10k)
	r10k.Body.Close()
	if resp10k.MarkedCount != 10000 || resp10k.Undoable {
		t.Fatalf("expected 10000/false, got %+v", resp10k)
	}
	if dur10k >= max10kMarkReadDuration {
		t.Fatalf("10k mark-read took %s (>= %s health timeout)", dur10k, max10kMarkReadDuration)
	}
	t.Logf("perf: 2000 mark-unread=%s, 10000 mark-read=%s", undoDur, dur10k)
}

func TestMarkdownExportEndpoints(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.Config{
		DataDir:           dataDir,
		AssetsDir:         store.AssetsDir,
		BackupsDir:        store.BackupsDir,
		ExportsDir:        store.ExportsDir,
		AllowPrivateFeeds: true,
		CORSOrigins:       []string{"https://app.example"},
	}
	authSvc := auth.NewService(store, false)
	apiSrv := NewServer(cfg, store, authSvc, fetcher.NewService(store, "", true), media.NewService(store), webui.Handler())
	defer apiSrv.Wait()
	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	var logBuf bytes.Buffer
	applog.Init("info", "json", &logBuf)
	t.Cleanup(func() {
		applog.Init("info", "text", os.Stderr)
	})

	newUserClient := func(urlPath, body string) *http.Client {
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		r, rErr := c.Post(appSrv.URL+urlPath, "application/json", strings.NewReader(body))
		if rErr != nil {
			t.Fatal(rErr)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusCreated && r.StatusCode != http.StatusOK {
			t.Fatalf("%s returned %d", urlPath, r.StatusCode)
		}
		return c
	}

	clientA := newUserClient("/api/auth/setup", `{"username":"alice","password":"password123"}`)
	rCreateB, err := clientA.Post(appSrv.URL+"/api/admin/users", "application/json", strings.NewReader(`{"username":"bob","password":"password123","role":"user"}`))
	if err != nil || rCreateB.StatusCode != http.StatusCreated {
		t.Fatalf("create bob failed: %v %v", err, rCreateB)
	}
	rCreateB.Body.Close()
	clientB := newUserClient("/api/auth/login", `{"username":"bob","password":"password123"}`)

	// 1. capabilities.markdown_export == true
	rBoot, err := clientA.Get(appSrv.URL + "/api/sync/bootstrap")
	if err != nil || rBoot.StatusCode != http.StatusOK {
		t.Fatalf("bootstrap failed: %v %v", err, rBoot)
	}
	var boot struct {
		Capabilities map[string]bool `json:"capabilities"`
	}
	_ = json.NewDecoder(rBoot.Body).Decode(&boot)
	rBoot.Body.Close()
	if !boot.Capabilities["markdown_export"] {
		t.Fatalf("expected capabilities.markdown_export=true, got %+v", boot.Capabilities)
	}

	// Seed feeds & entries for user 1 (alice) and user 2 (bob).
	fARes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'AliceFeed', 'https://alice.example/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	feedAID, _ := fARes.LastInsertId()
	fBRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (2, 'BobFeed', 'https://bob.example/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	feedBID, _ := fBRes.LastInsertId()

	eARes, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, url, content_html, published_at)
		VALUES (1, ?, 'a-1', 'Alice 中文文章', 'https://example.com/a1', '<p>Body <img src="/api/media/asset/%E4%B8%AD%E6%96%87/x.png" alt="配图"></p>', ?)
	`, feedAID, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	entryAID, _ := eARes.LastInsertId()
	eBRes, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, url, content_html, published_at)
		VALUES (2, ?, 'b-1', 'Bob Secret Entry', 'https://example.com/b1', '<p>Bob private body</p>', ?)
	`, feedBID, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	entryBID, _ := eBRes.LastInsertId()

	entryAPubID := store.EncodeEntryPublicID(ctx, 1, entryAID)
	feedAPubID := store.EncodeFeedPublicID(ctx, 1, feedAID)

	// Confirm Bob cannot export Alice's entry by numeric ID or public_id.
	for _, p := range []string{
		fmt.Sprintf("/api/entries/%d/markdown", entryAID),
		fmt.Sprintf("/api/entries/%s/markdown", entryAPubID),
	} {
		rB, bErr := clientB.Get(appSrv.URL + p)
		if bErr != nil {
			t.Fatal(bErr)
		}
		rB.Body.Close()
		if rB.StatusCode != http.StatusNotFound {
			t.Fatalf("bob GET %s expected 404, got %d", p, rB.StatusCode)
		}
	}

	// 2. Single-entry Markdown export: numeric id, public_id, download headers, 0-highlight highlights mode.
	for _, path := range []string{
		fmt.Sprintf("/api/entries/%d/markdown", entryAID),
		fmt.Sprintf("/api/entries/%s/markdown?download=1", entryAPubID),
	} {
		rMD, mErr := clientA.Get(appSrv.URL + path)
		if mErr != nil {
			t.Fatal(mErr)
		}
		body, _ := io.ReadAll(rMD.Body)
		rMD.Body.Close()
		if rMD.StatusCode != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d: %s", path, rMD.StatusCode, string(body))
		}
		if cc := rMD.Header.Get("Cache-Control"); cc != "private, no-store" {
			t.Fatalf("expected Cache-Control private, no-store, got %q", cc)
		}
		if xcto := rMD.Header.Get("X-Content-Type-Options"); xcto != "nosniff" {
			t.Fatalf("expected X-Content-Type-Options nosniff, got %q", xcto)
		}
		if strings.Contains(path, "download=1") {
			cd := rMD.Header.Get("Content-Disposition")
			if !strings.Contains(cd, "attachment;") || !strings.Contains(cd, "filename*=") {
				t.Fatalf("expected dual Content-Disposition, got %q", cd)
			}
		}
		if strings.Contains(string(body), "/api/media/asset/") || !strings.Contains(string(body), "[图片：配图]") {
			t.Fatalf("expected local image stripped to placeholder, got:\n%s", string(body))
		}
	}

	rHL, err := clientA.Get(appSrv.URL + fmt.Sprintf("/api/entries/%d/markdown?mode=highlights", entryAID))
	if err != nil {
		t.Fatal(err)
	}
	hlBody, _ := io.ReadAll(rHL.Body)
	rHL.Body.Close()
	if rHL.StatusCode != http.StatusOK || !strings.Contains(string(hlBody), "> 暂无划线或笔记") {
		t.Fatalf("expected 0-highlight 200 empty state, got %d: %s", rHL.StatusCode, string(hlBody))
	}

	// Cross-user, tampered public_id, cross-type feed public_id -> 404; invalid numeric / mode -> 400.
	lastChar := entryAPubID[len(entryAPubID)-1]
	replacement := byte('A')
	if lastChar == 'A' {
		replacement = 'B'
	}
	tampered := entryAPubID[:len(entryAPubID)-1] + string(replacement)
	for _, tc := range []struct {
		path string
		want int
	}{
		{fmt.Sprintf("/api/entries/%d/markdown", entryBID), http.StatusNotFound},
		{fmt.Sprintf("/api/entries/%s/markdown", tampered), http.StatusNotFound},
		{fmt.Sprintf("/api/entries/%s/markdown", feedAPubID), http.StatusNotFound},
		{"/api/entries/0/markdown", http.StatusBadRequest},
		{fmt.Sprintf("/api/entries/%d/markdown?mode=invalid", entryAID), http.StatusBadRequest},
		{"/api/annotations/export?format=pdf", http.StatusBadRequest},
	} {
		r, gErr := clientA.Get(appSrv.URL + tc.path)
		if gErr != nil {
			t.Fatal(gErr)
		}
		r.Body.Close()
		if r.StatusCode != tc.want {
			t.Fatalf("GET %s expected %d, got %d", tc.path, tc.want, r.StatusCode)
		}
	}

	// Restricted MCP / Clipper tokens -> 403 on both endpoints.
	for _, clientType := range []string{auth.ClientTypeMCP, auth.ClientTypeClipper} {
		_, tok, tErr := authSvc.CreateTokenForUser(ctx, 1, clientType, clientType+"-md-test")
		if tErr != nil {
			t.Fatal(tErr)
		}
		for _, p := range []string{
			fmt.Sprintf("/api/entries/%d/markdown", entryAID),
			"/api/annotations/export",
		} {
			req, _ := http.NewRequest(http.MethodGet, appSrv.URL+p, nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			r, dErr := http.DefaultClient.Do(req)
			if dErr != nil {
				t.Fatal(dErr)
			}
			r.Body.Close()
			if r.StatusCode != http.StatusForbidden {
				t.Fatalf("expected 403 for %s on %s, got %d", clientType, p, r.StatusCode)
			}
		}
	}

	// CORS preflight/response exposes X-Export-Truncated & Content-Disposition.
	reqCORS, _ := http.NewRequest(http.MethodOptions, appSrv.URL+"/api/annotations/export", nil)
	reqCORS.Header.Set("Origin", "https://app.example")
	rCORS, err := http.DefaultClient.Do(reqCORS)
	if err != nil {
		t.Fatal(err)
	}
	rCORS.Body.Close()
	expose := rCORS.Header.Get("Access-Control-Expose-Headers")
	if !strings.Contains(expose, "X-Export-Truncated") || !strings.Contains(expose, "Content-Disposition") {
		t.Fatalf("CORS Access-Control-Expose-Headers missing export headers: %q", expose)
	}

	// 3. Annotations export: user isolation, %/_ literal match, and 2000 / 2005 truncation boundary.
	_, err = store.CreateEntryAnnotation(ctx, 2, entryBID, db.EntryAnnotation{
		ViewMode:  "feed",
		QuoteText: "BOB_PRIVATE_QUOTE_TOKEN",
		Note:      "BOB_PRIVATE_NOTE",
	})
	if err != nil {
		t.Fatal(err)
	}

	insertAnnotations := func(count int, quotePrefix string) {
		tx, bErr := store.DB.BeginTx(ctx, nil)
		if bErr != nil {
			t.Fatal(bErr)
		}
		stmt, pErr := tx.PrepareContext(ctx, `
			INSERT INTO entry_annotations(user_id, entry_id, view_mode, quote_text, color, note, updated_at, created_at)
			VALUES (1, ?, 'feed', ?, 'yellow', ?, ?, ?)
		`)
		if pErr != nil {
			_ = tx.Rollback()
			t.Fatal(pErr)
		}
		base := time.Now().UTC().Add(-time.Duration(count) * time.Second)
		for i := 0; i < count; i++ {
			ts := base.Add(time.Duration(i) * time.Second)
			if _, eErr := stmt.ExecContext(ctx, entryAID, fmt.Sprintf("%s-%d", quotePrefix, i), "SECRET_NOTE_BODY", ts, ts); eErr != nil {
				stmt.Close()
				_ = tx.Rollback()
				t.Fatal(eErr)
			}
		}
		stmt.Close()
		if cErr := tx.Commit(); cErr != nil {
			t.Fatal(cErr)
		}
	}

	// Insert literal % and _ annotation to test literal LIKE escaping.
	insertAnnotations(1, "literal_100%_match")
	secretQuery := "literal_100%"
	rQ, err := clientA.Get(appSrv.URL + "/api/annotations/export?q=" + url.QueryEscape(secretQuery))
	if err != nil {
		t.Fatal(err)
	}
	qBody, _ := io.ReadAll(rQ.Body)
	rQ.Body.Close()
	if rQ.StatusCode != http.StatusOK || !strings.Contains(string(qBody), "literal_100%_match-0") || strings.Contains(string(qBody), "BOB_PRIVATE_QUOTE_TOKEN") {
		t.Fatalf("literal q export mismatch: status=%d body=%s", rQ.StatusCode, string(qBody))
	}

	// Test non-matching wildcard % should not match literal_100%_match.
	rNoWild, err := clientA.Get(appSrv.URL + "/api/annotations/export?q=" + url.QueryEscape("literalX100"))
	if err != nil {
		t.Fatal(err)
	}
	noWildBody, _ := io.ReadAll(rNoWild.Body)
	rNoWild.Body.Close()
	if strings.Contains(string(noWildBody), "literal_100%_match-0") {
		t.Fatalf("underscore wildcard was not escaped in annotations export")
	}

	// Fill Alice to exactly 2000 annotations -> no X-Export-Truncated header.
	insertAnnotations(1999, "bulk2k")
	r2k, err := clientA.Get(appSrv.URL + "/api/annotations/export")
	if err != nil {
		t.Fatal(err)
	}
	b2k, _ := io.ReadAll(r2k.Body)
	r2k.Body.Close()
	if r2k.StatusCode != http.StatusOK || r2k.Header.Get("X-Export-Truncated") != "" {
		t.Fatalf("expected 200 without X-Export-Truncated at 2000 rows, got status=%d hdr=%q", r2k.StatusCode, r2k.Header.Get("X-Export-Truncated"))
	}
	if !strings.Contains(string(b2k), "count: 2000") || strings.Contains(string(b2k), "BOB_PRIVATE_QUOTE_TOKEN") {
		t.Fatalf("expected count: 2000 and no bob leak at boundary")
	}

	// Add 5 more (total 2005) -> truncated to 2000 with X-Export-Truncated: true and no duplicate IDs.
	insertAnnotations(5, "extra5")
	rTrunc, err := clientA.Get(appSrv.URL + "/api/annotations/export")
	if err != nil {
		t.Fatal(err)
	}
	bTrunc, _ := io.ReadAll(rTrunc.Body)
	rTrunc.Body.Close()
	if rTrunc.StatusCode != http.StatusOK || rTrunc.Header.Get("X-Export-Truncated") != "true" {
		t.Fatalf("expected X-Export-Truncated: true at 2005 rows, got status=%d hdr=%q", rTrunc.StatusCode, rTrunc.Header.Get("X-Export-Truncated"))
	}
	truncStr := string(bTrunc)
	if !strings.Contains(truncStr, "count: 2000") || !strings.Contains(truncStr, "truncated: true") {
		t.Fatalf("expected count: 2000 and truncated: true in digest frontmatter")
	}
	if strings.Count(truncStr, "> extra5-4") != 1 || strings.Contains(truncStr, "> bulk2k-0") {
		t.Fatalf("expected latest entries kept without duplicates and oldest dropped")
	}

	// Confirm Bob's annotation export contains only Bob's annotation and none of Alice's.
	rBobExp, err := clientB.Get(appSrv.URL + "/api/annotations/export")
	if err != nil {
		t.Fatal(err)
	}
	bobBody, _ := io.ReadAll(rBobExp.Body)
	rBobExp.Body.Close()
	if rBobExp.StatusCode != http.StatusOK || !strings.Contains(string(bobBody), "BOB_PRIVATE_QUOTE_TOKEN") || strings.Contains(string(bobBody), "extra5-4") {
		t.Fatalf("bob annotation export isolation failed: status=%d", rBobExp.StatusCode)
	}

	// Assert logs never leak search query plaintext or annotation bodies.
	logs := logBuf.String()
	for _, leak := range []string{secretQuery, "SECRET_NOTE_BODY", "BOB_PRIVATE_QUOTE_TOKEN", "literal_100%_match"} {
		if strings.Contains(logs, leak) {
			t.Fatalf("applog leaked sensitive export content %q:\n%s", leak, logs)
		}
	}
}

func TestCrossFeedDedupCapabilityAndSetting(t *testing.T) {
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.Config{
		DataDir:           dataDir,
		AssetsDir:         store.AssetsDir,
		BackupsDir:        store.BackupsDir,
		ExportsDir:        store.ExportsDir,
		AllowPrivateFeeds: true,
	}
	authSvc := auth.NewService(store, false)
	apiSrv := NewServer(cfg, store, authSvc, fetcher.NewService(store, "", true), media.NewService(store), webui.Handler())
	defer apiSrv.Wait()
	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	rSetup, err := client.Post(appSrv.URL+"/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"password123"}`))
	if err != nil || rSetup.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %v %v", err, rSetup)
	}
	rSetup.Body.Close()

	rBoot, err := client.Get(appSrv.URL + "/api/sync/bootstrap")
	if err != nil || rBoot.StatusCode != http.StatusOK {
		t.Fatalf("bootstrap failed: %v %v", err, rBoot)
	}
	var boot struct {
		Capabilities map[string]bool   `json:"capabilities"`
		Settings     map[string]string `json:"settings"`
	}
	_ = json.NewDecoder(rBoot.Body).Decode(&boot)
	rBoot.Body.Close()
	if !boot.Capabilities["cross_feed_dedup"] {
		t.Fatalf("expected capabilities.cross_feed_dedup=true, got %+v", boot.Capabilities)
	}
	if boot.Settings["cross_feed_dedup_enabled"] != "false" {
		t.Fatalf("expected default cross_feed_dedup_enabled=false, got %q", boot.Settings["cross_feed_dedup_enabled"])
	}

	reqBad, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"cross_feed_dedup_enabled":"yes"}}`))
	reqBad.Header.Set("Content-Type", "application/json")
	rBad, err := client.Do(reqBad)
	if err != nil {
		t.Fatal(err)
	}
	rBad.Body.Close()
	if rBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid cross_feed_dedup_enabled, got %d", rBad.StatusCode)
	}

	reqOK, _ := http.NewRequest(http.MethodPut, appSrv.URL+"/api/settings", strings.NewReader(`{"settings":{"cross_feed_dedup_enabled":"true"}}`))
	reqOK.Header.Set("Content-Type", "application/json")
	rOK, err := client.Do(reqOK)
	if err != nil {
		t.Fatal(err)
	}
	var okResp struct {
		Settings map[string]string `json:"settings"`
	}
	_ = json.NewDecoder(rOK.Body).Decode(&okResp)
	rOK.Body.Close()
	if rOK.StatusCode != http.StatusOK || okResp.Settings["cross_feed_dedup_enabled"] != "true" {
		t.Fatalf("expected 200 and true persisted, got %d %+v", rOK.StatusCode, okResp.Settings)
	}
}

func TestSecurityHeadersCSPAndHealthVersion(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.Config{
		DataDir:    dir,
		AssetsDir:  filepath.Join(dir, "assets"),
		BackupsDir: filepath.Join(dir, "backups"),
		ExportsDir: filepath.Join(dir, "exports"),
	}
	srv := NewServer(cfg, store, auth.NewService(store, false), fetcher.NewService(store, "", true), media.NewService(store), webui.Handler())
	defer srv.Wait()
	h := srv.Handler()

	// 1. Web root gets strict CSP.
	recWeb := httptest.NewRecorder()
	reqWeb := httptest.NewRequest(http.MethodGet, "/", nil)
	h.ServeHTTP(recWeb, reqWeb)
	if recWeb.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", recWeb.Code)
	}
	csp := recWeb.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self'", "script-src 'self'", "object-src 'none'", "frame-ancestors 'self'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("Web CSP %q missing %q", csp, want)
		}
	}

	// 2. /api/health returns version field and does NOT carry Web CSP.
	recHealth := httptest.NewRecorder()
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	h.ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("GET /api/health status = %d, want 200", recHealth.Code)
	}
	if recHealth.Header().Get("Content-Security-Policy") != "" {
		t.Fatalf("expected /api/health not to carry Web CSP, got %q", recHealth.Header().Get("Content-Security-Policy"))
	}
	var healthBody map[string]string
	if err := json.NewDecoder(recHealth.Body).Decode(&healthBody); err != nil {
		t.Fatalf("decode health json: %v", err)
	}
	if healthBody["status"] != "ok" || healthBody["app"] != "feedweir" || strings.TrimSpace(healthBody["version"]) == "" {
		t.Fatalf("unexpected health payload: %+v", healthBody)
	}

	// 3. Authenticated /api/media/asset/* keeps strict sandbox CSP without Web CSP override.
	authSvc := auth.NewService(store, false)
	admin, err := authSvc.SetupUser(context.Background(), "mediaadmin", "secret123")
	if err != nil {
		t.Fatal(err)
	}
	_, tok, err := authSvc.Login(context.Background(), "mediaadmin", "secret123")
	if err != nil {
		t.Fatal(err)
	}
	resFeed, err := store.DB.ExecContext(context.Background(), `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'MediaFeed', 'https://media.example.com/rss')`, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := resFeed.LastInsertId()
	assetDir := filepath.Join(cfg.AssetsDir, fmt.Sprintf("feed-%d", feedID))
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pngName := strings.Repeat("a", 64) + ".png"
	png1x1 := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52}
	if err := os.WriteFile(filepath.Join(assetDir, pngName), png1x1, 0o644); err != nil {
		t.Fatal(err)
	}
	recMedia := httptest.NewRecorder()
	reqMedia := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/media/asset/feed-%d/%s", feedID, pngName), nil)
	reqMedia.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: tok})
	h.ServeHTTP(recMedia, reqMedia)
	if recMedia.Code != http.StatusOK {
		t.Fatalf("GET media asset status = %d, want 200", recMedia.Code)
	}
	if got := recMedia.Header().Get("Content-Security-Policy"); got != "default-src 'none'; sandbox" {
		t.Fatalf("media asset CSP = %q, want %q", got, "default-src 'none'; sandbox")
	}
}

func TestTrustedProxyClientIPAndAuthRateLimit(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	authSvc := auth.NewService(store, false)
	if _, err := authSvc.SetupUser(context.Background(), "admin", "secret123"); err != nil {
		t.Fatal(err)
	}

	newSrv := func(trusted []netip.Prefix) http.Handler {
		cfg := &config.Config{
			DataDir:        dir,
			AssetsDir:      filepath.Join(dir, "assets"),
			BackupsDir:     filepath.Join(dir, "backups"),
			ExportsDir:     filepath.Join(dir, "exports"),
			TrustedProxies: trusted,
		}
		srv := NewServer(cfg, store, authSvc, fetcher.NewService(store, "", true), media.NewService(store), nil)
		t.Cleanup(srv.Wait)
		return srv.Handler()
	}

	doLoginWithRealIP := func(h http.Handler, remoteAddr, xff, realIP string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = remoteAddr
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		if realIP != "" {
			req.Header.Set("X-Real-IP", realIP)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	doLogin := func(h http.Handler, remoteAddr, xff string) int {
		return doLoginWithRealIP(h, remoteAddr, xff, "")
	}

	// Untrusted peer spoofing X-Forwarded-For MUST share the same peer IP bucket.
	untrusted := newSrv(nil)
	for i := 0; i < 15; i++ {
		code := doLogin(untrusted, net.JoinHostPort("198.51.100.10", "12345"), fmt.Sprintf("203.0.113.%d", i+1))
		if code != http.StatusUnauthorized {
			t.Fatalf("attempt %d expected 401, got %d", i+1, code)
		}
	}
	if code := doLogin(untrusted, net.JoinHostPort("198.51.100.10", "12345"), "203.0.113.200"); code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 16th attempt from untrusted peer despite spoofed XFF, got %d", code)
	}

	// Trusted proxy: rightmost untrusted XFF hop is used, so spoofed left hop cannot evade limits,
	// while a different real client IP behind the same proxy gets its own bucket.
	trusted := newSrv([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	for i := 0; i < 15; i++ {
		code := doLogin(trusted, net.JoinHostPort("10.0.0.5", "43210"), fmt.Sprintf("192.0.2.%d, 203.0.113.7, 10.0.0.9", i+1))
		if code != http.StatusUnauthorized {
			t.Fatalf("trusted attempt %d expected 401, got %d", i+1, code)
		}
	}
	if code := doLogin(trusted, net.JoinHostPort("10.0.0.5", "43210"), "192.0.2.250, 203.0.113.7, 10.0.0.9"); code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 for same rightmost untrusted hop despite spoofed left hop, got %d", code)
	}
	if code := doLogin(trusted, net.JoinHostPort("10.0.0.5", "43210"), "203.0.113.8, 10.0.0.9"); code != http.StatusUnauthorized {
		t.Fatalf("expected independent bucket (401) for different real client behind trusted proxy, got %d", code)
	}

	// Malformed right-hand XFF hop must stop traversal and fall back to peerAddr
	// without trusting spoofed left-hand XFF or X-Real-IP.
	malformed := newSrv([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	for i := 0; i < 15; i++ {
		code := doLoginWithRealIP(malformed, net.JoinHostPort("10.0.0.5", "43210"), fmt.Sprintf("192.0.2.%d, not-an-ip, 10.0.0.9", i+1), fmt.Sprintf("198.51.100.%d", i+1))
		if code != http.StatusUnauthorized {
			t.Fatalf("malformed XFF attempt %d expected 401, got %d", i+1, code)
		}
	}
	if code := doLoginWithRealIP(malformed, net.JoinHostPort("10.0.0.5", "43210"), "192.0.2.250, not-an-ip, 10.0.0.9", "198.51.100.250"); code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 16th attempt falling back to peerAddr when XFF has malformed right hop, got %d", code)
	}
}
