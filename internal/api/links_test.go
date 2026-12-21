package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/feedweir/feedweir/internal/webui"
)

func TestEntryLinksAPIAndMultiUserIsolation(t *testing.T) {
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
	apiSrv := NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler())
	defer apiSrv.Wait()

	appSrv := httptest.NewServer(apiSrv.Handler())
	defer appSrv.Close()

	ctx := context.Background()
	admin, err := authSvc.SetupUser(ctx, "alice", "password123")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := authSvc.CreateUser(ctx, "bob", "password123", "user")
	if err != nil {
		t.Fatal(err)
	}

	login := func(username string) *http.Client {
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		resp, postErr := c.Post(appSrv.URL+"/api/auth/login", "application/json", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":"password123"}`, username)))
		if postErr != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("login %s failed: %v %v", username, postErr, resp)
		}
		resp.Body.Close()
		return c
	}
	aliceClient := login("alice")
	bobClient := login("bob")

	seedEntry := func(userID int64, guid, title string) int64 {
		var feedID int64
		_ = store.DB.QueryRowContext(ctx, `SELECT id FROM feeds WHERE user_id = ? LIMIT 1`, userID).Scan(&feedID)
		if feedID == 0 {
			res, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'SeedFeed', ?)`, userID, fmt.Sprintf("https://u%d.example.com/rss", userID))
			feedID, _ = res.LastInsertId()
		}
		res, insErr := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at)
			VALUES (?, ?, 'SeedFeed', ?, ?, ?, 'sum', '<p>hello world</p>', ?)
		`, userID, feedID, guid, title, "https://example.com/"+guid, time.Now().UTC())
		if insErr != nil {
			t.Fatalf("seed entry: %v", insErr)
		}
		id, _ := res.LastInsertId()
		return id
	}

	e1 := seedEntry(admin.ID, "e1", "第一篇：架构设计")
	e2 := seedEntry(admin.ID, "e2", "第二篇：性能优化")
	eBob := seedEntry(bob.ID, "b1", "Bob 私有文章")

	// 1. Alice creates manual link e1 -> e2.
	resp, err := aliceClient.Post(
		fmt.Sprintf("%s/api/entries/%d/links", appSrv.URL, e1),
		"application/json",
		strings.NewReader(fmt.Sprintf(`{"target_entry_id":%d,"note":"前置背景"}`, e2)),
	)
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST manual link failed: %v %v", err, resp)
	}
	var created db.EntryLink
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if created.PeerEntryID != e2 || created.RelationType != "manual" || created.Note != "前置背景" {
		t.Fatalf("unexpected created link: %+v", created)
	}

	// 2. Self-link returns 400.
	respSelf, _ := aliceClient.Post(
		fmt.Sprintf("%s/api/entries/%d/links", appSrv.URL, e1),
		"application/json",
		strings.NewReader(fmt.Sprintf(`{"target_entry_id":%d}`, e1)),
	)
	if respSelf.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on self-link, got %d", respSelf.StatusCode)
	}
	respSelf.Body.Close()

	// 3. Cross-user link creation and listing return 404.
	respCross, _ := aliceClient.Post(
		fmt.Sprintf("%s/api/entries/%d/links", appSrv.URL, e1),
		"application/json",
		strings.NewReader(fmt.Sprintf(`{"target_entry_id":%d}`, eBob)),
	)
	if respCross.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-user target, got %d", respCross.StatusCode)
	}
	respCross.Body.Close()

	respBobRead, _ := bobClient.Get(fmt.Sprintf("%s/api/entries/%d/links", appSrv.URL, e1))
	if respBobRead.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when Bob reads Alice's entry links, got %d", respBobRead.StatusCode)
	}
	respBobRead.Body.Close()

	// 4. Annotation @ mention on e2 referencing e1 creates incoming backlink on e1.
	annResp, err := aliceClient.Post(
		fmt.Sprintf("%s/api/entries/%d/annotations", appSrv.URL, e2),
		"application/json",
		strings.NewReader(fmt.Sprintf(`{"view_mode":"feed","quote_text":"hello","note":"呼应 [[entry:%d|第一篇：架构设计]]"}`, e1)),
	)
	if err != nil || annResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST annotation with mention failed: %v %v", err, annResp)
	}
	annResp.Body.Close()

	listResp, err := aliceClient.Get(fmt.Sprintf("%s/api/entries/%d/links", appSrv.URL, e1))
	if err != nil || listResp.StatusCode != http.StatusOK {
		t.Fatalf("GET links e1 failed: %v %v", err, listResp)
	}
	var linksRes db.EntryLinksResult
	_ = json.NewDecoder(listResp.Body).Decode(&linksRes)
	listResp.Body.Close()
	if len(linksRes.Outgoing) != 1 || len(linksRes.Incoming) != 1 {
		t.Fatalf("expected 1 outgoing + 1 incoming on e1, got %+v", linksRes)
	}
	if linksRes.Incoming[0].RelationType != "mention" || linksRes.Incoming[0].PeerEntryID != e2 {
		t.Fatalf("unexpected incoming mention link: %+v", linksRes.Incoming[0])
	}

	// 5. Delete manual link succeeds for Alice, returns 404 for Bob.
	reqBobDel, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/entries/%d/links/%d", appSrv.URL, e1, created.ID), nil)
	respBobDel, _ := bobClient.Do(reqBobDel)
	if respBobDel.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when Bob deletes Alice's link, got %d", respBobDel.StatusCode)
	}
	respBobDel.Body.Close()

	reqDel, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/entries/%d/links/%d", appSrv.URL, e1, created.ID), nil)
	respDel, err := aliceClient.Do(reqDel)
	if err != nil || respDel.StatusCode != http.StatusOK {
		t.Fatalf("DELETE manual link failed: %v %v", err, respDel)
	}
	respDel.Body.Close()

	// 6. Archived feed entries are hidden from scope=all by default, but returned when include_archived=true (used by @ mentions & manual link picker).
	archFeedRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url, archived_at) VALUES (?, 'ArchivedFeed', 'https://arch.example.com/rss', CURRENT_TIMESTAMP)`, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	archFeedID, _ := archFeedRes.LastInsertId()
	if _, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at)
		VALUES (?, ?, 'ArchivedFeed', 'arch-g1', 'ArchivedSpecialToken999', 'https://arch.example.com/1', 'sum', '<p>body</p>', ?)
	`, admin.ID, archFeedID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	respNoArch, err := aliceClient.Get(appSrv.URL + "/api/entries?scope=all&q=ArchivedSpecialToken999")
	if err != nil || respNoArch.StatusCode != http.StatusOK {
		t.Fatalf("GET entries without include_archived failed: %v %v", err, respNoArch)
	}
	var outNoArch struct {
		Total int `json:"total"`
	}
	_ = json.NewDecoder(respNoArch.Body).Decode(&outNoArch)
	respNoArch.Body.Close()
	if outNoArch.Total != 0 {
		t.Fatalf("expected archived feed entry excluded by default, got total=%d", outNoArch.Total)
	}

	respWithArch, err := aliceClient.Get(appSrv.URL + "/api/entries?scope=all&include_archived=true&q=ArchivedSpecialToken999")
	if err != nil || respWithArch.StatusCode != http.StatusOK {
		t.Fatalf("GET entries with include_archived=true failed: %v %v", err, respWithArch)
	}
	var outWithArch struct {
		Total int `json:"total"`
	}
	_ = json.NewDecoder(respWithArch.Body).Decode(&outWithArch)
	respWithArch.Body.Close()
	if outWithArch.Total != 1 {
		t.Fatalf("expected archived feed entry included with include_archived=true, got total=%d", outWithArch.Total)
	}
}
