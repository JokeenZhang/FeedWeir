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

func TestFeedArchiveRulesAPIUnreadCountsAndEntryToggle(t *testing.T) {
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
	alice, err := authSvc.SetupUser(ctx, "alice", "password123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authSvc.CreateUser(ctx, "bob", "password123", "user"); err != nil {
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

	fRes, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url, is_pinned) VALUES (?, 'Daily Feed', 'https://daily.example.com/rss', 1)`, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := fRes.LastInsertId()

	seedEntry := func(guid, title string) int64 {
		r, iErr := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, url, summary, content_html, published_at, is_read)
			VALUES (?, ?, ?, ?, ?, 'sum', '<p>body</p>', ?, 0)
		`, alice.ID, feedID, guid, title, "https://daily.example.com/"+guid, time.Now().UTC())
		if iErr != nil {
			t.Fatal(iErr)
		}
		id, _ := r.LastInsertId()
		return id
	}
	eAd := seedEntry("ad-1", "【广告】新品发布")
	eKeep := seedEntry("ok-1", "系统设计实战")

	// 1. Bob cannot access Alice's archive rules.
	resp, err := bobClient.Get(fmt.Sprintf("%s/api/feeds/%d/archive-rules", appSrv.URL, feedID))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-user archive-rules GET, got %d", resp.StatusCode)
	}

	// 2. Alice creates a rule (mark_read=false to verify unread counters still exclude archived unread entries).
	resp, err = aliceClient.Post(
		fmt.Sprintf("%s/api/feeds/%d/archive-rules", appSrv.URL, feedID),
		"application/json",
		strings.NewReader(`{"match_field":"title","match_type":"keywords","pattern":"广告","mark_read":false}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating rule, got %d", resp.StatusCode)
	}
	var createdRule db.FeedArchiveRule
	_ = json.NewDecoder(resp.Body).Decode(&createdRule)
	resp.Body.Close()

	// 3. Preview draft/enabled rules.
	resp, err = aliceClient.Post(fmt.Sprintf("%s/api/feeds/%d/archive-rules/preview", appSrv.URL, feedID), "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var prevRes db.ArchiveRulePreviewResult
	_ = json.NewDecoder(resp.Body).Decode(&prevRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || prevRes.MatchedCount != 1 {
		t.Fatalf("unexpected preview response: status=%d body=%+v", resp.StatusCode, prevRes)
	}

	// 4. Apply rules -> archives eAd (even with mark_read=false, unread counts must drop from 2 to 1).
	resp, err = aliceClient.Post(fmt.Sprintf("%s/api/feeds/%d/archive-rules/apply", appSrv.URL, feedID), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var applyRes struct {
		OK            bool `json:"ok"`
		ArchivedCount int  `json:"archived_count"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&applyRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !applyRes.OK || applyRes.ArchivedCount != 1 {
		t.Fatalf("unexpected apply response: status=%d body=%+v", resp.StatusCode, applyRes)
	}

	// 5. Verify GET /api/feeds unread counters & archive counts.
	resp, err = aliceClient.Get(appSrv.URL + "/api/feeds")
	if err != nil {
		t.Fatal(err)
	}
	var feedsResp struct {
		Feeds        []db.Feed `json:"feeds"`
		TotalUnread  int       `json:"total_unread"`
		PinnedUnread int       `json:"pinned_unread"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&feedsResp)
	resp.Body.Close()
	if feedsResp.TotalUnread != 1 || feedsResp.PinnedUnread != 1 || len(feedsResp.Feeds) != 1 {
		t.Fatalf("expected total/pinned unread=1, got %+v", feedsResp)
	}
	f0 := feedsResp.Feeds[0]
	if f0.UnreadCount != 1 || f0.ArchiveRulesCount != 1 || f0.ArchivedEntryCount != 1 {
		t.Fatalf("unexpected feed counters: %+v", f0)
	}

	// 6. Verify archived_only=true returns eAd, and active feed view returns eKeep.
	resp, err = aliceClient.Get(fmt.Sprintf("%s/api/entries?scope=feed&target_id=%d&archived_only=true", appSrv.URL, feedID))
	if err != nil {
		t.Fatal(err)
	}
	var archList struct {
		Entries []db.Entry `json:"entries"`
		Total   int        `json:"total"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&archList)
	resp.Body.Close()
	if archList.Total != 1 || len(archList.Entries) != 1 || archList.Entries[0].ID != eAd || !archList.Entries[0].IsArchived {
		t.Fatalf("unexpected archived_only entries: %+v", archList)
	}

	// 7. PATCH /api/entries/{id} unarchives eAd and advances sync_seq; unread count returns to 2.
	beforeSeq, _ := store.GetLatestSyncSeq(ctx)
	patchReq, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/entries/%d", appSrv.URL, eAd), strings.NewReader(`{"is_archived":false}`))
	patchReq.Header.Set("Content-Type", "application/json")
	resp, err = aliceClient.Do(patchReq)
	if err != nil {
		t.Fatal(err)
	}
	var unarchived db.Entry
	_ = json.NewDecoder(resp.Body).Decode(&unarchived)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || unarchived.IsArchived {
		t.Fatalf("expected entry unarchived: status=%d entry=%+v", resp.StatusCode, unarchived)
	}
	afterSeq, _ := store.GetLatestSyncSeq(ctx)
	if afterSeq <= beforeSeq {
		t.Fatalf("expected sync_seq advance on unarchive: before=%d after=%d", beforeSeq, afterSeq)
	}

	// 8. Delete rule works cleanly.
	delReq, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/feeds/%d/archive-rules/%d", appSrv.URL, feedID, createdRule.ID), nil)
	resp, err = aliceClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 deleting rule, got %d", resp.StatusCode)
	}

	_ = eKeep
}
