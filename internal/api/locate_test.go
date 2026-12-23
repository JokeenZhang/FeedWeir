package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestLocateMultiUserIsolationAndCanonicalMatching(t *testing.T) {
	_, srv, store := newTestSyncServer(t, nil)
	ctx := context.Background()

	// Setup Alice (admin) and login.
	resp := doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/setup", "", map[string]string{
		"username": "alice", "password": "password123",
	})
	resp.Body.Close()
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username": "alice", "password": "password123", "client_type": "desktop",
	})
	var aliceLogin struct {
		Token string `json:"token"`
		User  struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&aliceLogin)
	resp.Body.Close()

	// Create Bob, Carol, Dave.
	createUserAndLogin := func(name string) (int64, string) {
		r := doBearerJSON(t, http.MethodPost, srv.URL+"/api/admin/users", aliceLogin.Token, map[string]string{
			"username": name, "password": "password123", "role": "user",
		})
		if r.StatusCode != http.StatusCreated {
			t.Fatalf("create user %s failed: %d", name, r.StatusCode)
		}
		r.Body.Close()
		r = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
			"username": name, "password": "password123", "client_type": "desktop",
		})
		var res struct {
			Token string `json:"token"`
			User  struct {
				ID int64 `json:"id"`
			} `json:"user"`
		}
		_ = json.NewDecoder(r.Body).Decode(&res)
		r.Body.Close()
		return res.User.ID, res.Token
	}
	bobID, bobToken := createUserAndLogin("bob")
	carolID, carolToken := createUserAndLogin("carol")
	_, daveToken := createUserAndLogin("dave")

	// Seed Alice: feed + entry (with tracking query on shared URL).
	seedFeed := func(uid int64, title, feedURL, siteURL string) int64 {
		res, err := store.DB.ExecContext(ctx,
			`INSERT INTO feeds(user_id, title, feed_url, site_url) VALUES (?, ?, ?, ?)`,
			uid, title, feedURL, siteURL,
		)
		if err != nil {
			t.Fatal(err)
		}
		fid, _ := res.LastInsertId()
		return fid
	}
	seedEntry := func(uid, fid int64, guid, title, entryURL string) int64 {
		res, err := store.DB.ExecContext(ctx,
			`INSERT INTO entries(user_id, feed_id, guid, title, url, published_at, sync_seq) VALUES (?, ?, ?, ?, ?, ?, 1)`,
			uid, fid, guid, title, entryURL, time.Now().UTC(),
		)
		if err != nil {
			t.Fatal(err)
		}
		eid, _ := res.LastInsertId()
		return eid
	}

	aliceFeedID := seedFeed(aliceLogin.User.ID, "Alice Tech", "https://EXAMPLE.COM/rss.xml/", "https://example.com/")
	aliceEntryID := seedEntry(aliceLogin.User.ID, aliceFeedID, "g-alice-1", "Shared Deep Dive", "https://example.com/posts/deep-dive?utm_source=alice&a=1&b=2")

	// Bob subscribes to the same canonical feed & article (different scheme, trailing slash, param order, different IDs).
	bobFeedID := seedFeed(bobID, "Bob Tech", "http://example.com/rss.xml", "https://example.com")
	bobEntryID := seedEntry(bobID, bobFeedID, "g-bob-1", "Shared Deep Dive", "https://example.com/posts/deep-dive/?b=2&a=1&utm_medium=rss")

	// Carol subscribes to the feed only (article not yet fetched).
	carolFeedID := seedFeed(carolID, "Carol Tech", "https://example.com/rss.xml", "https://example.com")

	// 1. Same user (Alice) matches by entry_id.
	resp = doBearerJSON(t, http.MethodGet, fmt.Sprintf("%s/api/locate?type=entry&entry_id=%d", srv.URL, aliceEntryID), aliceLogin.Token, nil)
	var lr locateResponse
	_ = json.NewDecoder(resp.Body).Decode(&lr)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || lr.Status != "matched_entry" || lr.MatchBy != "entry_id" || lr.Entry == nil || lr.Entry.ID != aliceEntryID {
		t.Fatalf("alice expected matched_entry by entry_id, got code=%d %+v", resp.StatusCode, lr)
	}

	// 2. Cross user (Bob) passing Alice's entry_id + tracked URL -> MUST return Bob's entry via canonical_url, never Alice's!
	q := url.Values{}
	q.Set("type", "entry")
	q.Set("entry_id", fmt.Sprintf("%d", aliceEntryID))
	q.Set("u", "https://example.com/posts/deep-dive?utm_source=share&a=1&b=2")
	q.Set("f", "https://example.com/rss.xml")
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?"+q.Encode(), bobToken, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(resp.Body).Decode(&lr)
	resp.Body.Close()
	if lr.Status != "matched_entry" || lr.MatchBy != "canonical_url" || lr.Entry == nil || lr.Entry.ID != bobEntryID || lr.Entry.UserID != bobID {
		t.Fatalf("bob expected own entry via canonical_url, got %+v", lr)
	}

	// 3. Carol subscribed to feed only -> matched_feed_only with Carol's feed.
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?"+q.Encode(), carolToken, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(resp.Body).Decode(&lr)
	resp.Body.Close()
	if lr.Status != "matched_feed_only" || lr.Feed == nil || lr.Feed.ID != carolFeedID || lr.Entry != nil {
		t.Fatalf("carol expected matched_feed_only with own feed, got %+v", lr)
	}

	// 4. Dave subscribed to nothing -> not_found with normalized URLs and NO cross-user leakage.
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?"+q.Encode(), daveToken, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(resp.Body).Decode(&lr)
	resp.Body.Close()
	if lr.Status != "not_found" || lr.Entry != nil || lr.Feed != nil || lr.ArticleURL == "" || lr.FeedURL == "" {
		t.Fatalf("dave expected not_found with normalized URLs, got %+v", lr)
	}

	// 5. type=feed cross-user canonical match (upper host & trailing slash).
	fq := url.Values{}
	fq.Set("type", "feed")
	fq.Set("feed_id", fmt.Sprintf("%d", aliceFeedID))
	fq.Set("f", "https://EXAMPLE.COM/rss.xml/")
	resp = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?"+fq.Encode(), bobToken, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(resp.Body).Decode(&lr)
	resp.Body.Close()
	if lr.Status != "matched_feed" || lr.MatchBy != "canonical_feed_url" || lr.Feed == nil || lr.Feed.ID != bobFeedID {
		t.Fatalf("bob expected matched_feed via canonical_feed_url, got %+v", lr)
	}

	// 6. Validate extended last_workspace_state fields.
	validWS := `{"scope":"feed","target_id":1,"entry_id":2,"updated_at":123456,"scroll_ratio":0.42,"read_mode":"fulltext","device_id":"dev-abc","device_label":"Web","entry_title":"Hello World"}`
	resp = doBearerJSON(t, http.MethodPut, srv.URL+"/api/settings", aliceLogin.Token, map[string]any{
		"settings": map[string]string{
			"last_workspace_state": validWS,
		},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected valid extended last_workspace_state accepted, got %d", resp.StatusCode)
	}
	for _, bad := range []string{
		`{"scope":"all","target_id":0,"entry_id":1,"scroll_ratio":1.5}`,
		`{"scope":"all","target_id":0,"entry_id":1,"scroll_ratio":-0.1}`,
		`{"scope":"all","target_id":0,"entry_id":1,"read_mode":"pdf"}`,
	} {
		r := doBearerJSON(t, http.MethodPut, srv.URL+"/api/settings", aliceLogin.Token, map[string]any{
			"settings": map[string]string{
				"last_workspace_state": bad,
			},
		})
		r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid last_workspace_state %s, got %d", bad, r.StatusCode)
		}
	}
}

func TestShareLinksShortCodeAndMultiUserIsolation(t *testing.T) {
	_, srv, store := newTestSyncServer(t, nil)
	ctx := context.Background()

	resp := doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/setup", "", map[string]string{
		"username": "alice", "password": "password123",
	})
	resp.Body.Close()
	resp = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
		"username": "alice", "password": "password123", "client_type": "desktop",
	})
	var aliceLogin struct {
		Token string `json:"token"`
		User  struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&aliceLogin)
	resp.Body.Close()

	createUserAndLogin := func(name string) (int64, string) {
		r := doBearerJSON(t, http.MethodPost, srv.URL+"/api/admin/users", aliceLogin.Token, map[string]string{
			"username": name, "password": "password123", "role": "user",
		})
		if r.StatusCode != http.StatusCreated {
			t.Fatalf("create user %s failed: %d", name, r.StatusCode)
		}
		r.Body.Close()
		r = doBearerJSON(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]string{
			"username": name, "password": "password123", "client_type": "desktop",
		})
		var res struct {
			Token string `json:"token"`
			User  struct {
				ID int64 `json:"id"`
			} `json:"user"`
		}
		_ = json.NewDecoder(r.Body).Decode(&res)
		r.Body.Close()
		return res.User.ID, res.Token
	}
	bobID, bobToken := createUserAndLogin("bob")
	carolID, carolToken := createUserAndLogin("carol")
	_, daveToken := createUserAndLogin("dave")

	seedFeed := func(uid int64, title, feedURL, siteURL string) int64 {
		res, err := store.DB.ExecContext(ctx,
			`INSERT INTO feeds(user_id, title, feed_url, site_url) VALUES (?, ?, ?, ?)`,
			uid, title, feedURL, siteURL,
		)
		if err != nil {
			t.Fatal(err)
		}
		fid, _ := res.LastInsertId()
		return fid
	}
	seedEntry := func(uid, fid int64, guid, title, entryURL string) int64 {
		res, err := store.DB.ExecContext(ctx,
			`INSERT INTO entries(user_id, feed_id, guid, title, url, published_at, sync_seq) VALUES (?, ?, ?, ?, ?, ?, 1)`,
			uid, fid, guid, title, entryURL, time.Now().UTC(),
		)
		if err != nil {
			t.Fatal(err)
		}
		eid, _ := res.LastInsertId()
		return eid
	}

	aliceFeedID := seedFeed(aliceLogin.User.ID, "Alice Blog", "https://example.org/feed.xml", "https://example.org")
	aliceEntryID := seedEntry(aliceLogin.User.ID, aliceFeedID, "a-1", "Short Link Post", "https://example.org/blog/short-link?utm_source=a")

	bobFeedID := seedFeed(bobID, "Bob Blog", "https://example.org/feed.xml", "https://example.org")
	bobEntryID := seedEntry(bobID, bobFeedID, "b-1", "Short Link Post", "https://example.org/blog/short-link/")

	carolFeedID := seedFeed(carolID, "Carol Blog", "https://example.org/feed.xml", "https://example.org")

	// Bob cannot mint a share link for Alice's entry.
	r := doBearerJSON(t, http.MethodPost, srv.URL+"/api/share-links", bobToken, map[string]any{
		"type": "entry", "entry_id": aliceEntryID,
	})
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when creating share link for foreign entry, got %d", r.StatusCode)
	}

	// Alice creates entry share link; repeating same payload reuses the same code.
	r = doBearerJSON(t, http.MethodPost, srv.URL+"/api/share-links", aliceLogin.Token, map[string]any{
		"type": "entry", "entry_id": aliceEntryID, "pos": 42, "quote": "key sentence",
	})
	var created createShareLinkResponse
	_ = json.NewDecoder(r.Body).Decode(&created)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || len(created.Code) != 8 || created.HTTPPath != "/s/"+created.Code || created.DeepLink != "feedweir://s/"+created.Code {
		t.Fatalf("unexpected share link response: code=%d %+v", r.StatusCode, created)
	}

	r = doBearerJSON(t, http.MethodPost, srv.URL+"/api/share-links", aliceLogin.Token, map[string]any{
		"type": "entry", "entry_id": aliceEntryID, "pos": 42, "quote": "key sentence",
	})
	var reused createShareLinkResponse
	_ = json.NewDecoder(r.Body).Decode(&reused)
	r.Body.Close()
	if reused.Code != created.Code {
		t.Fatalf("expected deduplicated share code %s, got %s", created.Code, reused.Code)
	}

	// Creator resolves by entry_id with pos & quote.
	r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?code="+created.Code, aliceLogin.Token, nil)
	var lr locateResponse
	_ = json.NewDecoder(r.Body).Decode(&lr)
	r.Body.Close()
	if lr.Status != "matched_entry" || lr.MatchBy != "entry_id" || lr.Entry == nil || lr.Entry.ID != aliceEntryID || lr.Pos != 42 || lr.Quote != "key sentence" {
		t.Fatalf("alice expected matched_entry by entry_id with pos/quote, got %+v", lr)
	}

	// Bob resolves via canonical_url into Bob's own entry, preserving pos/quote.
	r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?code="+created.Code, bobToken, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(r.Body).Decode(&lr)
	r.Body.Close()
	if lr.Status != "matched_entry" || lr.MatchBy != "canonical_url" || lr.Entry == nil || lr.Entry.ID != bobEntryID || lr.Entry.UserID != bobID || lr.Pos != 42 || lr.Quote != "key sentence" {
		t.Fatalf("bob expected own entry via canonical_url, got %+v", lr)
	}

	// Carol has feed only -> matched_feed_only with article_url and title.
	r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?code="+created.Code, carolToken, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(r.Body).Decode(&lr)
	r.Body.Close()
	if lr.Status != "matched_feed_only" || lr.Feed == nil || lr.Feed.ID != carolFeedID || lr.Entry != nil || lr.ArticleURL == "" || lr.Title != "Short Link Post" {
		t.Fatalf("carol expected matched_feed_only with article_url and title, got %+v", lr)
	}

	// Dave has nothing -> not_found with article_url, feed_url, and title.
	r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?code="+created.Code, daveToken, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(r.Body).Decode(&lr)
	r.Body.Close()
	if lr.Status != "not_found" || lr.Entry != nil || lr.Feed != nil || lr.ArticleURL == "" || lr.FeedURL == "" || lr.Title != "Short Link Post" {
		t.Fatalf("dave expected not_found with normalized URLs and title, got %+v", lr)
	}

	// Unknown or malformed code -> not_found.
	for _, bad := range []string{"nonexist", "bad!"} {
		r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?code="+url.QueryEscape(bad), daveToken, nil)
		lr = locateResponse{}
		_ = json.NewDecoder(r.Body).Decode(&lr)
		r.Body.Close()
		if r.StatusCode != http.StatusOK || lr.Status != "not_found" {
			t.Fatalf("expected 200 not_found for code=%s, got %d %+v", bad, r.StatusCode, lr)
		}
	}

	// Public ID (Scheme 1): opaque, user-bound, works on /api/entries/{public_id} and /api/locate.
	alicePubEntry := store.EncodeEntryPublicID(ctx, aliceLogin.User.ID, aliceEntryID)
	alicePubFeed := store.EncodeFeedPublicID(ctx, aliceLogin.User.ID, aliceFeedID)

	r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/entries/"+alicePubEntry, aliceLogin.Token, nil)
	var gotEntry struct {
		ID       int64  `json:"id"`
		PublicID string `json:"public_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&gotEntry)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || gotEntry.ID != aliceEntryID || gotEntry.PublicID != alicePubEntry {
		t.Fatalf("alice GET /api/entries/{public_id} failed: code=%d %+v", r.StatusCode, gotEntry)
	}

	r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/entries/"+alicePubEntry, bobToken, nil)
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("bob expected 404 for alice public_id, got %d", r.StatusCode)
	}

	r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?type=entry&entry="+alicePubEntry, aliceLogin.Token, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(r.Body).Decode(&lr)
	r.Body.Close()
	if lr.Status != "matched_entry" || lr.Entry == nil || lr.Entry.ID != aliceEntryID {
		t.Fatalf("alice expected matched_entry via public_id, got %+v", lr)
	}

	r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?type=entry&entry="+alicePubEntry, bobToken, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(r.Body).Decode(&lr)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || lr.Status != "not_found" || lr.Entry != nil {
		t.Fatalf("bob expected 200 not_found for alice entry public_id, got code=%d %+v", r.StatusCode, lr)
	}

	r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?type=feed&feed="+alicePubFeed, aliceLogin.Token, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(r.Body).Decode(&lr)
	r.Body.Close()
	if lr.Status != "matched_feed" || lr.Feed == nil || lr.Feed.ID != aliceFeedID {
		t.Fatalf("alice expected matched_feed via public_id, got %+v", lr)
	}

	r = doBearerJSON(t, http.MethodGet, srv.URL+"/api/locate?type=feed&feed="+alicePubFeed, bobToken, nil)
	lr = locateResponse{}
	_ = json.NewDecoder(r.Body).Decode(&lr)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || lr.Status != "not_found" || lr.Feed != nil {
		t.Fatalf("bob expected 200 not_found for alice feed public_id, got code=%d %+v", r.StatusCode, lr)
	}
}
