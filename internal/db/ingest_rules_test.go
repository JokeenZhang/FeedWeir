package db

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestIngestRulesCRUDValidationAndEvaluation(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'h', 'admin'), ('bob', 'h', 'user')`); err != nil {
		t.Fatal(err)
	}
	var aliceID, bobID int64
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'alice'`).Scan(&aliceID)
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'bob'`).Scan(&bobID)

	fRes, _ := store.DB.ExecContext(ctx, `INSERT INTO folders(user_id, name) VALUES (?, 'Tech')`, aliceID)
	folderID, _ := fRes.LastInsertId()
	fdRes, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, folder_id, title, feed_url) VALUES (?, ?, 'GoBlog', 'https://go.example.com/rss')`, aliceID, folderID)
	feedID, _ := fdRes.LastInsertId()
	bobFolderRes, _ := store.DB.ExecContext(ctx, `INSERT INTO folders(user_id, name) VALUES (?, 'Bob')`, bobID)
	bobFolderID, _ := bobFolderRes.LastInsertId()

	// Validation: empty pattern and no actions must fail.
	if _, err := store.CreateIngestRule(ctx, aliceID, IngestRule{ScopeType: "global", MatchField: "title", MatchType: "contains"}); !errors.Is(err, ErrInvalidIngestRule) {
		t.Fatalf("expected ErrInvalidIngestRule for empty rule, got %v", err)
	}
	if _, err := store.CreateIngestRule(ctx, aliceID, IngestRule{ScopeType: "global", MatchField: "title", MatchType: "regex", Pattern: "[bad", ActionMarkRead: true}); !errors.Is(err, ErrInvalidIngestRule) {
		t.Fatalf("expected ErrInvalidIngestRule for invalid regex, got %v", err)
	}
	if _, err := store.CreateIngestRule(ctx, aliceID, IngestRule{ScopeType: "global", MatchField: "title", MatchType: "contains", Pattern: "foo", ActionMarkRead: true, WebhookURL: "https://user:pass@hooks.example.com/h"}); !errors.Is(err, ErrInvalidIngestRule) {
		t.Fatalf("expected ErrInvalidIngestRule for webhook url with embedded credentials, got %v", err)
	}
	if _, err := store.CreateIngestRule(ctx, aliceID, IngestRule{ScopeType: "global", MatchField: "title", MatchType: "contains", Pattern: "foo", ActionDrop: true, WebhookURL: "https://hooks.example.com/h"}); !errors.Is(err, ErrInvalidIngestRule) {
		t.Fatalf("expected ErrInvalidIngestRule for combining drop with webhook, got %v", err)
	}
	// Cross-user folder scope must fail.
	if _, err := store.CreateIngestRule(ctx, aliceID, IngestRule{ScopeType: "folder", ScopeID: bobFolderID, MatchField: "title", MatchType: "contains", Pattern: "foo", ActionMarkRead: true}); err == nil {
		t.Fatal("expected error creating rule against another user's folder")
	}
	// Scoping a single-feed ingest rule to the virtual clipper feed must fail.
	clipFeedID, err := store.EnsureClipperFeed(ctx, aliceID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateIngestRule(ctx, aliceID, IngestRule{ScopeType: "feed", ScopeID: clipFeedID, MatchField: "title", MatchType: "contains", Pattern: "foo", ActionMarkRead: true}); err == nil {
		t.Fatal("expected error creating ingest rule scoped to virtual clipper feed")
	}

	// Create drop rule (priority 10), protect+tag rule (priority 20), and folder exclude rule (priority 30).
	dropRule, err := store.CreateIngestRule(ctx, aliceID, IngestRule{
		Name:       "Drop ads",
		ScopeType:  "global",
		Priority:   10,
		MatchField: "title",
		MatchType:  "contains",
		Pattern:    "广告, sponsored",
		ActionDrop: true,
		Enabled:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tagRule, err := store.CreateIngestRule(ctx, aliceID, IngestRule{
		Name:            "Save SQLite",
		ScopeType:       "feed",
		ScopeID:         feedID,
		Priority:        20,
		MatchField:      "title_summary",
		MatchType:       "regex",
		Pattern:         `sqlite|wal`,
		ActionReadLater: true,
		ActionArchive:   true,
		ActionPinMedia:  true,
		ActionTags:      []string{"数据库", "必读"},
		WebhookURL:      "https://hooks.example.com/bot/secret-token?key=123",
		WebhookFormat:   "feishu",
		Enabled:         true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Protected action must clear ActionArchive.
	if tagRule.ActionArchive {
		t.Fatal("expected ActionArchive forced false when read_later/pin_media is enabled")
	}
	view := tagRule.ToView()
	if !view.HasWebhook || view.WebhookHost != "https://hooks.example.com" || strings.Contains(view.WebhookHost, "secret") {
		t.Fatalf("unexpected redacted webhook view: %+v", view)
	}

	// Update preserving webhook when WebhookURL is omitted.
	newName := "Save SQLite v2"
	updated, err := store.UpdateIngestRule(ctx, aliceID, tagRule.ID, IngestRulePatch{Name: &newName})
	if err != nil {
		t.Fatal(err)
	}
	if updated.WebhookURL != tagRule.WebhookURL {
		t.Fatal("expected webhook_url preserved on partial update without clear_webhook")
	}

	// Clear webhook explicitly.
	cleared, err := store.UpdateIngestRule(ctx, aliceID, tagRule.ID, IngestRulePatch{ClearWebhook: true})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.WebhookURL != "" {
		t.Fatal("expected webhook_url cleared")
	}

	// Applicable rules for Alice's feed should include both global and feed rules ordered by priority.
	appRules, err := store.ListApplicableIngestRules(ctx, aliceID, &folderID, feedID)
	if err != nil {
		t.Fatal(err)
	}
	if len(appRules) != 2 || appRules[0].ID != dropRule.ID || appRules[1].ID != tagRule.ID {
		t.Fatalf("unexpected applicable rules: %+v", appRules)
	}
	// Bob sees zero rules.
	bobRules, err := store.ListIngestRules(ctx, bobID)
	if err != nil || len(bobRules) != 0 {
		t.Fatalf("expected 0 rules for bob, got %+v err=%v", bobRules, err)
	}

	// Test evaluator: drop short-circuits.
	compiled := CompileIngestRules(appRules)
	evalDrop := EvaluateIngestRules(compiled, ArchiveMatchInput{Title: "Sponsored SQLite guide"})
	if !evalDrop.Drop {
		t.Fatalf("expected drop short-circuit, got %+v", evalDrop)
	}
	evalTag := EvaluateIngestRules(compiled, ArchiveMatchInput{Title: "Deep dive into SQLite WAL"})
	if evalTag.Drop || !evalTag.ReadLater || !evalTag.PinMedia || evalTag.Archive || len(evalTag.Tags) != 2 {
		t.Fatalf("unexpected evalTag result: %+v", evalTag)
	}

	// Test exclude match type.
	exRule := CompileIngestRules([]IngestRule{{
		ID:             99,
		MatchField:     "title",
		MatchType:      "exclude",
		Pattern:        "release, 周刊",
		ActionMarkRead: true,
		Enabled:        true,
	}})
	if !EvaluateIngestRules(exRule, ArchiveMatchInput{Title: "Random update"}).MarkRead {
		t.Fatal("expected exclude rule to match when keywords absent")
	}
	if EvaluateIngestRules(exRule, ArchiveMatchInput{Title: "Go 周刊 #100"}).MarkRead {
		t.Fatal("expected exclude rule not to match when keyword present")
	}

	// Preview against seeded entry.
	if _, err := store.DB.ExecContext(ctx, `
		INSERT INTO entries(user_id, feed_id, guid, title, published_at) VALUES (?, ?, 'g1', 'SQLite 调优指南', ?)
	`, aliceID, feedID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	preview, err := store.PreviewIngestRule(ctx, aliceID, IngestRule{
		ScopeType:  "feed",
		ScopeID:    feedID,
		MatchField: "title",
		MatchType:  "contains",
		Pattern:    "sqlite",
	})
	if err != nil {
		t.Fatal(err)
	}
	if preview.EvaluatedCount != 1 || preview.MatchedCount != 1 || len(preview.Samples) != 1 {
		t.Fatalf("unexpected preview result: %+v", preview)
	}

	// Hit counter increment.
	if err := store.IncrementIngestRuleHits(ctx, aliceID, map[int64]int64{dropRule.ID: 2}); err != nil {
		t.Fatal(err)
	}
	gotDrop, _ := store.GetIngestRule(ctx, aliceID, dropRule.ID)
	if gotDrop.HitCount != 2 || gotDrop.LastHitAt == nil {
		t.Fatalf("expected hit_count=2 with last_hit_at set, got %+v", gotDrop)
	}
}
