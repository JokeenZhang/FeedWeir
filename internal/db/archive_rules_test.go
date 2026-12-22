package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestArchiveRuleValidationAndMatching(t *testing.T) {
	// Invalid regex must be rejected.
	badRegex := FeedArchiveRule{
		MatchField: "title",
		MatchType:  "regex",
		Pattern:    "[unclosed",
	}
	if err := ValidateAndNormalizeArchiveRule(&badRegex); !errors.Is(err, ErrInvalidArchiveRule) {
		t.Fatalf("expected ErrInvalidArchiveRule for bad regex, got %v", err)
	}

	// Empty pattern AND zero max_content_chars must be rejected.
	emptyRule := FeedArchiveRule{
		MatchField: "title",
		MatchType:  "keywords",
		Pattern:    "   ",
	}
	if err := ValidateAndNormalizeArchiveRule(&emptyRule); !errors.Is(err, ErrInvalidArchiveRule) {
		t.Fatalf("expected ErrInvalidArchiveRule for empty rule, got %v", err)
	}

	// Keyword matching (case-insensitive, Chinese/English comma + newline split).
	kwRule := FeedArchiveRule{
		MatchField: "title",
		MatchType:  "keywords",
		Pattern:    "广告，推广\nDaily Check-in",
		Enabled:    true,
		MarkRead:   true,
	}
	if !MatchArchiveRule(kwRule, ArchiveMatchInput{Title: "今天发一条推广消息"}) {
		t.Fatal("expected Chinese keyword match")
	}
	if !MatchArchiveRule(kwRule, ArchiveMatchInput{Title: "Morning daily check-in #12"}) {
		t.Fatal("expected case-insensitive English keyword match")
	}
	if MatchArchiveRule(kwRule, ArchiveMatchInput{Title: "深度技术分析：SQLite WAL 内部原理"}) {
		t.Fatal("did not expect match on normal technical article")
	}

	// Short-content-only rule.
	shortRule := FeedArchiveRule{
		MatchField:      "content",
		MatchType:       "keywords",
		MaxContentChars: 30,
		Enabled:         true,
	}
	if !MatchArchiveRule(shortRule, ArchiveMatchInput{Title: "打卡", PlainContent: "今日打卡完成！"}) {
		t.Fatal("expected short content match")
	}
	if MatchArchiveRule(shortRule, ArchiveMatchInput{Title: "长文", PlainContent: "这是一篇超过三十个字的正常正文内容，包含足够的信息量供读者仔细阅读和思考。"}) {
		t.Fatal("did not expect short content match on longer text")
	}

	// Combined pattern + max_content_chars uses AND semantics.
	comboRule := FeedArchiveRule{
		MatchField:      "title",
		MatchType:       "regex",
		Pattern:         `^每日简讯`,
		MaxContentChars: 20,
		Enabled:         true,
	}
	if !MatchArchiveRule(comboRule, ArchiveMatchInput{Title: "每日简讯 12/22", PlainContent: "只有十个字"}) {
		t.Fatal("expected combo match when both regex and short content match")
	}
	if MatchArchiveRule(comboRule, ArchiveMatchInput{Title: "每日简讯 12/22", PlainContent: "这一期每日简讯内容非常详细，远远超过二十个字的限制，不应该被自动归档。"}) {
		t.Fatal("did not expect combo match when content exceeds max_content_chars")
	}
}

func TestArchiveRulesPreviewApplyAndProtectionRedline(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (1, 'alice', 'h', 'admin')`)
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role) VALUES (2, 'bob', 'h', 'user')`)
	res, err := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'Tech Blog', 'https://example.com/rss')`)
	if err != nil {
		t.Fatal(err)
	}
	feedID, _ := res.LastInsertId()

	insertEntry := func(guid, title, body string, readLater, mediaPinned int) int64 {
		r, iErr := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, guid, title, url, summary, content_html, published_at, is_read, is_read_later, is_media_pinned)
			VALUES (1, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)
		`, feedID, guid, title, "https://example.com/"+guid, body, "<p>"+body+"</p>", time.Now().UTC(), readLater, mediaPinned)
		if iErr != nil {
			t.Fatal(iErr)
		}
		id, _ := r.LastInsertId()
		return id
	}

	eNoise := insertEntry("g1", "【推广】限时优惠券", "短文案", 0, 0)
	eReadLater := insertEntry("g2", "【推广】但是我收藏了", "短文案", 1, 0)
	eMediaPinned := insertEntry("g3", "【推广】永久离线归档", "短文案", 0, 1)
	eTagged := insertEntry("g4", "【推广】打了标签", "短文案", 0, 0)
	eAnnotated := insertEntry("g5", "【推广】有划线批注", "短文案", 0, 0)
	eLinked := insertEntry("g6", "【推广】有文章双链", "短文案", 0, 0)
	eNormal := insertEntry("g7", "深入理解 Go 调度器", "这是一篇正常长文", 0, 0)

	// Protect eTagged, eAnnotated, eLinked.
	tagRes, _ := store.DB.ExecContext(ctx, `INSERT INTO tags(user_id, name, color) VALUES (1, 'keep', '#0ea5e9')`)
	tagID, _ := tagRes.LastInsertId()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, eTagged, tagID)
	_, _ = store.DB.ExecContext(ctx, `
		INSERT INTO entry_annotations(user_id, entry_id, view_mode, quote_text, color, note)
		VALUES (1, ?, 'feed', '短文案', 'yellow', 'note')
	`, eAnnotated)
	if _, lErr := store.CreateManualEntryLink(ctx, 1, eNormal, eLinked, "ref"); lErr != nil {
		t.Fatal(lErr)
	}

	// Cross-user isolation check on CRUD.
	if _, err := store.ListFeedArchiveRules(ctx, 2, feedID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected ErrNoRows for cross-user list, got %v", err)
	}
	if _, err := store.CreateFeedArchiveRule(ctx, 2, feedID, FeedArchiveRule{
		MatchField: "title", MatchType: "keywords", Pattern: "推广", Enabled: true,
	}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected ErrNoRows for cross-user create, got %v", err)
	}

	// Create rule for Alice.
	rule, err := store.CreateFeedArchiveRule(ctx, 1, feedID, FeedArchiveRule{
		MatchField: "title",
		MatchType:  "keywords",
		Pattern:    "推广",
		MarkRead:   true,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("create rule failed: %v", err)
	}
	if rule.Name == "" {
		t.Fatal("expected auto-derived rule name")
	}

	// Preview should ONLY match eNoise (1 unprotected entry out of 2 unprotected entries).
	preview, err := store.PreviewFeedArchiveRules(ctx, 1, feedID, nil)
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if preview.MatchedCount != 1 || len(preview.Samples) != 1 || preview.Samples[0].ID != eNoise {
		t.Fatalf("expected only eNoise matched in preview, got %+v", preview)
	}

	// Apply rules: must archive ONLY eNoise, mark it read, advance sync_seq, and keep all protected entries unarchived.
	beforeSeq, _ := store.GetLatestSyncSeq(ctx)
	archivedCount, err := store.ApplyFeedArchiveRules(ctx, 1, feedID)
	if err != nil {
		t.Fatalf("apply failed: %v", err)
	}
	if archivedCount != 1 {
		t.Fatalf("expected archivedCount=1, got %d", archivedCount)
	}
	afterSeq, _ := store.GetLatestSyncSeq(ctx)
	if afterSeq <= beforeSeq {
		t.Fatalf("expected sync_seq to advance: before=%d after=%d", beforeSeq, afterSeq)
	}

	// Verify active feed list hides eNoise, archived_only returns only eNoise, include_archived includes all.
	activeEntries, activeTotal, err := store.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "feed", TargetID: feedID})
	if err != nil || activeTotal != 6 || len(activeEntries) != 6 {
		t.Fatalf("expected 6 active entries, got total=%d len=%d err=%v", activeTotal, len(activeEntries), err)
	}
	for _, e := range activeEntries {
		if e.ID == eNoise {
			t.Fatal("archived entry eNoise must not appear in active feed list")
		}
	}

	archivedEntries, archivedTotal, err := store.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "feed", TargetID: feedID, ArchivedOnly: true})
	if err != nil || archivedTotal != 1 || len(archivedEntries) != 1 || archivedEntries[0].ID != eNoise || !archivedEntries[0].IsArchived || !archivedEntries[0].IsRead {
		t.Fatalf("unexpected archived_only result: total=%d entries=%+v err=%v", archivedTotal, archivedEntries, err)
	}

	// Verify all 5 protected entries remained unarchived.
	for _, pid := range []int64{eReadLater, eMediaPinned, eTagged, eAnnotated, eLinked} {
		got, gErr := store.GetEntryForUser(ctx, 1, pid)
		if gErr != nil || got == nil || got.IsArchived {
			t.Fatalf("protected entry %d should not be archived: got=%+v err=%v", pid, got, gErr)
		}
	}

	// Verify scope=all excludes eNoise by default, and include_archived=true returns it (for F2 global search).
	_, allActiveTotal, _ := store.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all"})
	if allActiveTotal != 6 {
		t.Fatalf("expected scope=all active total=6, got %d", allActiveTotal)
	}
	_, allWithArchivedTotal, _ := store.ListEntries(ctx, EntryFilter{UserID: 1, Scope: "all", IncludeArchived: true})
	if allWithArchivedTotal != 7 {
		t.Fatalf("expected scope=all include_archived total=7, got %d", allWithArchivedTotal)
	}

	// Verify vector embedding count and stats skip archived entry eNoise (even if previously indexed).
	if err := store.UpsertEntryEmbedding(ctx, 1, eNoise, "test-model", "h-noise", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertEntryEmbedding(ctx, 1, eNormal, "test-model", "h-normal", []float32{0, 1}); err != nil {
		t.Fatal(err)
	}
	vecNeed, err := store.CountEntriesNeedingEmbedding(ctx, 1, "test-model", 0, false)
	if err != nil || vecNeed != 5 {
		t.Fatalf("expected vector queue count=5 (6 active - 1 indexed), got %d err=%v", vecNeed, err)
	}
	vecStats, err := store.GetVectorStatsForUser(ctx, 1, "test-model", 0)
	if err != nil || vecStats.TotalEntries != 6 || vecStats.IndexedEntries != 1 {
		t.Fatalf("expected vector stats total=6 indexed=1 (excluding archived eNoise), got %+v err=%v", vecStats, err)
	}
}
