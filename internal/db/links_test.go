package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestParseAndRemapEntryMentions(t *testing.T) {
	text := "对比 [[entry:12|文章A]] 与 [[entry:45|文章B]]，缺失 [[entry:99|已删文章]]，重复 [[entry:12|文章A]] 和无效 [[entry:0|零]]"
	ids := ParseEntryMentionIDs(text)
	if len(ids) != 3 || ids[0] != 12 || ids[1] != 45 || ids[2] != 99 {
		t.Fatalf("unexpected parsed mention IDs: %+v", ids)
	}

	remapped := RemapEntryMentions(text, map[int64]int64{12: 102, 45: 205})
	want := "对比 [[entry:102|文章A]] 与 [[entry:205|文章B]]，缺失 @已删文章，重复 [[entry:102|文章A]] 和无效 @零"
	if remapped != want {
		t.Fatalf("unexpected remapped mentions:\n got: %q\nwant: %q", remapped, want)
	}

	// Token-safe excerpt truncation must not leave a half-cut [[entry:... token.
	longText := "前缀内容" + string(make([]rune, 0)) + " " + "这是一段用于测试截断边界的批注正文，长度刚好接近一百六十个字符。" +
		"为了确保在截断边界处恰好切到文章引用标记内部，我们再补充一段说明文字直到接近截断位置，然后再放一个引用标记：[[entry:45|一篇标题非常长可能会被截断的文章]]"
	excerpt := formatMentionExcerpt(longText, 95)
	if strings.Contains(excerpt, "[[entry:") && !strings.Contains(excerpt, "]]") {
		t.Fatalf("excerpt must not contain an unclosed mention token: %q", excerpt)
	}
}

func TestEntryLinksMentionSyncManualCRUDAndProtection(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	insertUser := func(name string) int64 {
		res, execErr := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES (?, 'hash', 'user')`, name)
		if execErr != nil {
			t.Fatalf("insert user %s: %v", name, execErr)
		}
		id, _ := res.LastInsertId()
		return id
	}
	insertFeed := func(userID int64, url, title string) int64 {
		res, execErr := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, ?, ?)`, userID, title, url)
		if execErr != nil {
			t.Fatalf("insert feed: %v", execErr)
		}
		id, _ := res.LastInsertId()
		return id
	}
	insertEntry := func(userID, feedID int64, guid, title string, publishedAt time.Time) int64 {
		res, execErr := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at, created_at)
			VALUES (?, ?, 'TestFeed', ?, ?, ?, 'sum', '<p>body</p>', ?, ?)
		`, userID, feedID, guid, title, "https://example.com/"+guid, publishedAt, publishedAt)
		if execErr != nil {
			t.Fatalf("insert entry: %v", execErr)
		}
		id, _ := res.LastInsertId()
		return id
	}

	u1 := insertUser("alice")
	u2 := insertUser("bob")
	f1 := insertFeed(u1, "https://alice.example.com/rss", "Alice Feed")
	f2 := insertFeed(u2, "https://bob.example.com/rss", "Bob Feed")

	oldTime := time.Now().UTC().AddDate(0, 0, -90)
	eA := insertEntry(u1, f1, "a", "Article A", oldTime)
	eB := insertEntry(u1, f1, "b", "Article B", oldTime)
	eC := insertEntry(u1, f1, "c", "Article C (unlinked)", oldTime)
	eBob := insertEntry(u2, f2, "bob-1", "Bob Secret", oldTime)

	// Self-link must be rejected.
	if _, err := store.CreateManualEntryLink(ctx, u1, eA, eA, "self"); !errors.Is(err, ErrInvalidEntryLink) {
		t.Fatalf("expected ErrInvalidEntryLink for self-link, got %v", err)
	}
	// Cross-user target must return sql.ErrNoRows.
	if _, err := store.CreateManualEntryLink(ctx, u1, eA, eBob, "cross"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for cross-user target, got %v", err)
	}

	// Create manual link A -> B and update its note via upsert.
	manualLink, err := store.CreateManualEntryLink(ctx, u1, eA, eB, "first note")
	if err != nil {
		t.Fatalf("CreateManualEntryLink: %v", err)
	}
	if manualLink.PeerEntryID != eB || manualLink.PeerTitle != "Article B" || manualLink.Note != "first note" {
		t.Fatalf("unexpected manualLink: %+v", manualLink)
	}
	updatedLink, err := store.CreateManualEntryLink(ctx, u1, eA, eB, "updated note")
	if err != nil {
		t.Fatalf("upsert manual link: %v", err)
	}
	if updatedLink.ID != manualLink.ID || updatedLink.Note != "updated note" {
		t.Fatalf("expected manual link upsert in-place, got %+v vs %+v", updatedLink, manualLink)
	}

	// Create annotation on A with @ mention to B (plus cross-user mention to Bob that must be ignored).
	ann, err := store.CreateEntryAnnotation(ctx, u1, eA, EntryAnnotation{
		ViewMode:  "feed",
		QuoteText: "important quote",
		Note:      fmt.Sprintf("参考 [[entry:%d|Article B]] 以及越权 [[entry:%d|Bob Secret]]", eB, eBob),
	})
	if err != nil {
		t.Fatalf("CreateEntryAnnotation: %v", err)
	}

	linksA, err := store.ListEntryLinks(ctx, u1, eA)
	if err != nil {
		t.Fatalf("ListEntryLinks A: %v", err)
	}
	if len(linksA.Outgoing) != 2 || len(linksA.Incoming) != 0 {
		t.Fatalf("expected 2 outgoing (1 manual + 1 mention) for A, got %+v", linksA)
	}
	linksB, err := store.ListEntryLinks(ctx, u1, eB)
	if err != nil {
		t.Fatalf("ListEntryLinks B: %v", err)
	}
	if len(linksB.Incoming) != 2 || len(linksB.Outgoing) != 0 {
		t.Fatalf("expected 2 incoming backlinks for B, got %+v", linksB)
	}

	// Deleting the manual link leaves the mention link intact; cannot delete mention link via DeleteManualEntryLink.
	var mentionLinkID int64
	for _, l := range linksA.Outgoing {
		if l.RelationType == "mention" {
			mentionLinkID = l.ID
		}
	}
	if err := store.DeleteManualEntryLink(ctx, u1, eA, mentionLinkID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected DeleteManualEntryLink to refuse mention link, got %v", err)
	}
	if err := store.DeleteManualEntryLink(ctx, u1, eA, manualLink.ID); err != nil {
		t.Fatalf("DeleteManualEntryLink manual: %v", err)
	}

	// Verify pruning protects BOTH eA (annotation + source link) and eB (target of mention link), while pruning eC.
	pruned, _, err := store.PruneOldEntriesForUser(ctx, u1, 30, 30)
	if err != nil {
		t.Fatalf("PruneOldEntriesForUser: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("expected only unlinked eC to be pruned (1), got %d", pruned)
	}
	var cnt, cExists int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE id IN (?, ?)`, eA, eB).Scan(&cnt)
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE id = ?`, eC).Scan(&cExists)
	if cnt != 2 || cExists != 0 {
		t.Fatalf("expected both linked entries eA and eB to survive pruning and eC pruned, cnt=%d cExists=%d", cnt, cExists)
	}

	// Verify DeleteFeedPreservingProtected also keeps eA and eB while soft-deleting feed.
	if err := store.DeleteFeedPreservingProtected(ctx, u1, f1); err != nil {
		t.Fatalf("DeleteFeedPreservingProtected: %v", err)
	}
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE id IN (?, ?) AND feed_id IS NULL`, eA, eB).Scan(&cnt)
	if cnt != 2 {
		t.Fatalf("expected 2 preserved linked entries with feed_id IS NULL on feed delete, got %d", cnt)
	}

	// Editing the comment to remove @ mention removes the mention link.
	if len(ann.Comments) != 1 {
		t.Fatalf("expected 1 comment on annotation, got %d", len(ann.Comments))
	}
	if _, err := store.UpdateAnnotationComment(ctx, u1, ann.ID, ann.Comments[0].ID, "plain note without mention"); err != nil {
		t.Fatalf("UpdateAnnotationComment: %v", err)
	}
	linksBAfter, err := store.ListEntryLinks(ctx, u1, eB)
	if err != nil {
		t.Fatalf("ListEntryLinks B after edit: %v", err)
	}
	if len(linksBAfter.Incoming) != 0 {
		t.Fatalf("expected 0 incoming backlinks after mention removed, got %+v", linksBAfter.Incoming)
	}
}
