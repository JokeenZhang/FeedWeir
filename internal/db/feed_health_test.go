package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestFeedHealthReportMetricsAndMigration(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Verify opened_at column exists and open_tracking_started_at is initialized.
	hasOpenedAt := false
	rows, err := store.DB.QueryContext(ctx, `PRAGMA table_info(entries)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil && name == "opened_at" {
			hasOpenedAt = true
		}
	}
	rows.Close()
	if !hasOpenedAt {
		t.Fatal("expected entries.opened_at column to exist after migration")
	}
	var trackingStart string
	if err := store.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'open_tracking_started_at'`).Scan(&trackingStart); err != nil {
		t.Fatalf("expected open_tracking_started_at setting to be initialized: %v", err)
	}

	// Pin open_tracking_started_at to 30 days ago so we can test both legacy and tracked entries.
	now := time.Now().UTC()
	rollout := now.AddDate(0, 0, -30).Format(time.RFC3339)
	if err := store.SetInternalSetting(ctx, openTrackingStartedAtSettingKey, rollout); err != nil {
		t.Fatal(err)
	}

	// Create two users for isolation check.
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'hash', 'admin'), ('bob', 'hash', 'user')`); err != nil {
		t.Fatal(err)
	}
	var aliceID, bobID int64
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'alice'`).Scan(&aliceID)
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'bob'`).Scan(&bobID)

	insertFeed := func(userID int64, title, feedURL string, errCount int, lastErr string, createdAt time.Time, archived, unsubscribed bool) int64 {
		var archivedAt, unsubAt any
		if archived {
			archivedAt = now
		}
		if unsubscribed {
			unsubAt = now
		}
		res, iErr := store.DB.ExecContext(ctx, `
			INSERT INTO feeds(user_id, title, feed_url, error_count, last_error, created_at, archived_at, unsubscribed_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, userID, title, feedURL, errCount, lastErr, createdAt, archivedAt, unsubAt)
		if iErr != nil {
			t.Fatal(iErr)
		}
		id, _ := res.LastInsertId()
		return id
	}

	insertEntry := func(userID, feedID int64, guid string, publishedAt, createdAt time.Time, isRead, isReadLater bool, openedAt *time.Time) int64 {
		var opened any
		if openedAt != nil {
			opened = *openedAt
		}
		res, iErr := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, published_at, created_at, is_read, is_read_later, opened_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, userID, feedID, guid, guid, publishedAt, createdAt, boolInt(isRead), boolInt(isReadLater), opened)
		if iErr != nil {
			t.Fatal(iErr)
		}
		id, _ := res.LastInsertId()
		return id
	}

	// Alice feeds covering all health states.
	errFeedID := insertFeed(aliceID, "Broken Feed", "https://broken.example.com/rss", 3, "timeout", now.AddDate(0, 0, -2), false, false)
	staleOldID := insertFeed(aliceID, "Zombie Feed", "https://zombie.example.com/rss", 0, "", now.AddDate(0, 0, -300), false, false)
	staleEmptyID := insertFeed(aliceID, "Empty Old Feed", "https://empty.example.com/rss", 0, "", now.AddDate(0, 0, -20), false, false)
	lowReadID := insertFeed(aliceID, "Noisy Unread", "https://noisy.example.com/rss", 0, "", now.AddDate(0, 0, -60), false, false)
	lowOpenID := insertFeed(aliceID, "Bulk Read Feed", "https://bulk.example.com/rss", 0, "", now.AddDate(0, 0, -60), false, false)
	legacyReadID := insertFeed(aliceID, "Legacy Read Feed", "https://legacy.example.com/rss", 0, "", now.AddDate(0, 0, -90), false, false)
	protectedID := insertFeed(aliceID, "Saved Low Read", "https://saved.example.com/rss", 0, "", now.AddDate(0, 0, -60), false, false)
	healthyID := insertFeed(aliceID, "Healthy Feed", "https://healthy.example.com/rss", 0, "", now.AddDate(0, 0, -60), false, false)
	archivedID := insertFeed(aliceID, "Archived Feed", "https://archived.example.com/rss", 0, "", now.AddDate(0, 0, -300), true, false)
	unsubID := insertFeed(aliceID, "Unsubscribed Feed", "https://unsub.example.com/rss", 5, "dead", now.AddDate(0, 0, -300), false, true)
	_ = unsubID

	// Bob feed (must never leak into Alice's report).
	insertFeed(bobID, "Bob Secret Feed", "https://bob.example.com/rss", 2, "secret", now.AddDate(0, 0, -2), false, false)

	// Stale old feed: last article 200 days ago.
	insertEntry(aliceID, staleOldID, "z-1", now.AddDate(0, 0, -200), now.AddDate(0, 0, -200), true, false, nil)
	// Archived feed: last article 200 days ago (should only appear when include_archived=true, never flagged stale).
	insertEntry(aliceID, archivedID, "a-1", now.AddDate(0, 0, -200), now.AddDate(0, 0, -200), false, false, nil)

	// Low read feed: 12 recent entries, 0 read.
	for i := 0; i < 12; i++ {
		ts := now.AddDate(0, 0, -5)
		insertEntry(aliceID, lowReadID, fmt.Sprintf("nr-%d", i), ts, ts, false, false, nil)
	}

	// Bulk-read feed: 12 tracked entries all marked read, 0 opened -> flagged low_signal via open_rate.
	for i := 0; i < 12; i++ {
		ts := now.AddDate(0, 0, -5)
		insertEntry(aliceID, lowOpenID, fmt.Sprintf("br-%d", i), ts, ts, true, false, nil)
	}

	// Legacy read feed: 12 entries created BEFORE rollout, all marked read, opened_at IS NULL -> must NOT false-positive.
	for i := 0; i < 12; i++ {
		pub := now.AddDate(0, 0, -45)
		created := now.AddDate(0, 0, -45)
		insertEntry(aliceID, legacyReadID, fmt.Sprintf("lg-%d", i), pub, created, true, false, nil)
	}

	// Protected feed: 12 recent entries, 0 read, 1 saved for read-later -> exempt from low_signal.
	for i := 0; i < 12; i++ {
		ts := now.AddDate(0, 0, -5)
		insertEntry(aliceID, protectedID, fmt.Sprintf("pr-%d", i), ts, ts, false, i == 0, nil)
	}

	// Healthy feed: 5 recent entries, all read & opened.
	for i := 0; i < 5; i++ {
		ts := now.AddDate(0, 0, -3)
		opened := ts
		insertEntry(aliceID, healthyID, fmt.Sprintf("ok-%d", i), ts, ts, true, false, &opened)
	}

	// Broken feed: fresh entry so only error flag is set.
	insertEntry(aliceID, errFeedID, "e-1", now.AddDate(0, 0, -1), now.AddDate(0, 0, -1), false, false, nil)

	report, err := store.GetFeedHealthReport(ctx, aliceID, FeedHealthQuery{
		WindowDays:      90,
		StaleDays:       180,
		IncludeArchived: false,
	})
	if err != nil {
		t.Fatal(err)
	}

	if report.Summary.TotalFeeds != 8 {
		t.Fatalf("expected 8 active feeds for alice, got %d", report.Summary.TotalFeeds)
	}
	byID := make(map[int64]FeedHealthItem, len(report.Items))
	for _, it := range report.Items {
		byID[it.FeedID] = it
		if it.Title == "Bob Secret Feed" || it.Title == "Unsubscribed Feed" || it.Title == "Archived Feed" {
			t.Fatalf("unexpected feed leaked into report: %s", it.Title)
		}
	}

	hasFlag := func(item FeedHealthItem, want string) bool {
		for _, f := range item.StatusFlags {
			if f == want {
				return true
			}
		}
		return false
	}

	if !hasFlag(byID[errFeedID], "error") {
		t.Fatalf("expected broken feed to have error flag, got %v", byID[errFeedID].StatusFlags)
	}
	if !hasFlag(byID[staleOldID], "stale") {
		t.Fatalf("expected zombie feed to have stale flag, got %v", byID[staleOldID].StatusFlags)
	}
	if !hasFlag(byID[staleEmptyID], "stale") {
		t.Fatalf("expected old empty feed to have stale flag, got %v", byID[staleEmptyID].StatusFlags)
	}
	if !hasFlag(byID[lowReadID], "low_signal") {
		t.Fatalf("expected noisy unread feed to have low_signal flag, got %v", byID[lowReadID].StatusFlags)
	}
	if !hasFlag(byID[lowOpenID], "low_signal") || byID[lowOpenID].OpenRate == nil || *byID[lowOpenID].OpenRate != 0 {
		t.Fatalf("expected bulk-read feed to have low_signal flag with 0 open rate, got %+v", byID[lowOpenID])
	}
	if len(byID[legacyReadID].StatusFlags) != 0 || byID[legacyReadID].TrackedEntries != 0 || byID[legacyReadID].OpenRate != nil {
		t.Fatalf("expected legacy feed not to false-positive, got flags=%v tracked=%d openRate=%v",
			byID[legacyReadID].StatusFlags, byID[legacyReadID].TrackedEntries, byID[legacyReadID].OpenRate)
	}
	if len(byID[protectedID].StatusFlags) != 0 || byID[protectedID].WindowProtectedEntries != 1 {
		t.Fatalf("expected protected feed to be exempt from low_signal, got flags=%v protected=%d",
			byID[protectedID].StatusFlags, byID[protectedID].WindowProtectedEntries)
	}
	if len(byID[healthyID].StatusFlags) != 0 || byID[healthyID].ReadRate != 1 || byID[healthyID].OpenRate == nil || *byID[healthyID].OpenRate != 1 {
		t.Fatalf("expected healthy feed with 100%% read & open rate, got %+v", byID[healthyID])
	}

	// Verify include_archived=true returns archived feed without flagging it stale.
	withArch, err := store.GetFeedHealthReport(ctx, aliceID, FeedHealthQuery{
		WindowDays:      90,
		StaleDays:       180,
		IncludeArchived: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if withArch.Summary.TotalFeeds != 9 {
		t.Fatalf("expected 9 feeds when include_archived=true, got %d", withArch.Summary.TotalFeeds)
	}
	foundArchived := false
	for _, it := range withArch.Items {
		if it.FeedID == archivedID {
			foundArchived = true
			if !it.IsArchived || len(it.StatusFlags) != 0 {
				t.Fatalf("expected archived feed to be marked archived with no stale/low_signal flags, got %+v", it)
			}
		}
	}
	if !foundArchived {
		t.Fatal("expected archived feed in report when include_archived=true")
	}

	// Verify RFC3339 offset timestamps convert to UTC rather than truncating the offset.
	parsedOffset, ok := parseFlexibleTimestamp("2026-12-22T22:00:00+08:00")
	if !ok || parsedOffset.Hour() != 14 {
		t.Fatalf("expected +08:00 RFC3339 timestamp to convert to 14:00Z, got ok=%v time=%v", ok, parsedOffset)
	}

	// Verify rule-archived read entries do not inflate read_rate in window stats.
	for i := 0; i < 10; i++ {
		ts := now.AddDate(0, 0, -2)
		if _, err := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, published_at, created_at, is_read, archived_at)
			VALUES (?, ?, ?, ?, ?, ?, 1, ?)
		`, aliceID, lowReadID, fmt.Sprintf("rule-arch-%d", i), "noise", ts, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	recheck, err := store.GetFeedHealthReport(ctx, aliceID, FeedHealthQuery{WindowDays: 90, StaleDays: 180})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range recheck.Items {
		if it.FeedID == lowReadID {
			if it.WindowEntries != 12 || it.ReadRate != 0 || !hasFlag(it, "low_signal") {
				t.Fatalf("expected rule-archived entries excluded from window read_rate, got %+v", it)
			}
		}
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
