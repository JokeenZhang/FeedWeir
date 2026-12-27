package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/readability"
)

const (
	// MaxArchiveRulesPerFeed caps per-feed archive rules to keep fetch-time evaluation fast and bounded.
	MaxArchiveRulesPerFeed = 30
	// maxArchiveRulePatternBytes bounds user-supplied keyword/regex pattern length.
	maxArchiveRulePatternBytes = 512
	// maxArchiveRuleContentChars bounds the optional short-content character threshold.
	maxArchiveRuleContentChars = 100000
)

var (
	ErrInvalidArchiveRule       = errors.New("invalid archive rule")
	ErrArchiveRuleLimitExceeded = errors.New("archive rule limit exceeded")
)

// FeedArchiveRule defines a per-feed rule that folds low-information articles into the feed's archived list.
type FeedArchiveRule struct {
	ID              int64     `json:"id"`
	UserID          int64     `json:"user_id"`
	FeedID          int64     `json:"feed_id"`
	Name            string    `json:"name"`
	MatchField      string    `json:"match_field"`       // title | title_summary | content | author | url
	MatchType       string    `json:"match_type"`        // keywords | regex
	Pattern         string    `json:"pattern"`
	MaxContentChars int       `json:"max_content_chars"` // 0 = disabled; >0 matches when plain text rune count < MaxContentChars
	MarkRead        bool      `json:"mark_read"`
	Enabled         bool      `json:"enabled"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// FeedArchiveRulePatch represents partial updates to an existing FeedArchiveRule.
type FeedArchiveRulePatch struct {
	Name            *string
	MatchField      *string
	MatchType       *string
	Pattern         *string
	MaxContentChars *int
	MarkRead        *bool
	Enabled         *bool
}

// ArchiveMatchInput holds the normalized fields evaluated by archive rules.
type ArchiveMatchInput struct {
	Title        string
	Summary      string
	PlainContent string
	Author       string
	URL          string
}

// ArchiveRulePreviewSample summarizes a single historical entry matched by a preview evaluation.
type ArchiveRulePreviewSample struct {
	ID          int64     `json:"id"`
	Title       string    `json:"title"`
	PublishedAt time.Time `json:"published_at"`
	IsRead      bool      `json:"is_read"`
}

// ArchiveRulePreviewResult reports dry-run match counts and sample titles for a feed.
type ArchiveRulePreviewResult struct {
	MatchedCount   int                        `json:"matched_count"`
	EvaluatedCount int                        `json:"evaluated_count"`
	Samples        []ArchiveRulePreviewSample `json:"samples"`
}

// CompiledArchiveRule holds a validated rule with pre-parsed keywords or compiled RE2 regex.
type CompiledArchiveRule struct {
	Rule     FeedArchiveRule
	keywords []string
	regex    *regexp.Regexp
}

func (s *Store) ensureFeedArchiveRulesTable(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS feed_archive_rules (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			feed_id INTEGER NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
			name TEXT NOT NULL DEFAULT '',
			match_field TEXT NOT NULL DEFAULT 'title' CHECK (match_field IN ('title', 'title_summary', 'content', 'author', 'url')),
			match_type TEXT NOT NULL DEFAULT 'keywords' CHECK (match_type IN ('keywords', 'regex')),
			pattern TEXT NOT NULL DEFAULT '',
			max_content_chars INTEGER NOT NULL DEFAULT 0,
			mark_read INTEGER NOT NULL DEFAULT 1,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_feed_archive_rules_user_feed ON feed_archive_rules(user_id, feed_id);
	`)
	return err
}

func splitArchiveKeywords(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == '，'
	})
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		out = append(out, lower)
	}
	return out
}

// ValidateAndNormalizeArchiveRule validates and normalizes rule fields in place.
func ValidateAndNormalizeArchiveRule(r *FeedArchiveRule) error {
	if r == nil {
		return fmt.Errorf("%w: rule is nil", ErrInvalidArchiveRule)
	}
	r.MatchField = strings.ToLower(strings.TrimSpace(r.MatchField))
	if r.MatchField == "" {
		r.MatchField = "title"
	}
	switch r.MatchField {
	case "title", "title_summary", "content", "author", "url":
	default:
		return fmt.Errorf("%w: 无效的匹配范围 %q", ErrInvalidArchiveRule, r.MatchField)
	}

	r.MatchType = strings.ToLower(strings.TrimSpace(r.MatchType))
	if r.MatchType == "" {
		r.MatchType = "keywords"
	}
	switch r.MatchType {
	case "keywords", "regex":
	default:
		return fmt.Errorf("%w: 无效的匹配方式 %q", ErrInvalidArchiveRule, r.MatchType)
	}

	r.Pattern = strings.TrimSpace(r.Pattern)
	if len(r.Pattern) > maxArchiveRulePatternBytes {
		return fmt.Errorf("%w: 匹配表达式过长（最多 %d 字节）", ErrInvalidArchiveRule, maxArchiveRulePatternBytes)
	}
	if r.MaxContentChars < 0 || r.MaxContentChars > maxArchiveRuleContentChars {
		return fmt.Errorf("%w: 字数上限须在 0~%d 之间", ErrInvalidArchiveRule, maxArchiveRuleContentChars)
	}
	if r.Pattern == "" && r.MaxContentChars == 0 {
		return fmt.Errorf("%w: 请至少填写关键词/正则或短文字数条件", ErrInvalidArchiveRule)
	}
	if r.Pattern != "" {
		if r.MatchType == "keywords" {
			if len(splitArchiveKeywords(r.Pattern)) == 0 {
				return fmt.Errorf("%w: 关键词不能为空", ErrInvalidArchiveRule)
			}
		} else {
			if _, err := regexp.Compile(r.Pattern); err != nil {
				return fmt.Errorf("%w: 正则表达式语法错误: %v", ErrInvalidArchiveRule, err)
			}
		}
	}

	r.Name = strings.TrimSpace(r.Name)
	if len([]rune(r.Name)) > 100 {
		return fmt.Errorf("%w: 规则名称最多 100 个字符", ErrInvalidArchiveRule)
	}
	if r.Name == "" {
		r.Name = deriveArchiveRuleName(*r)
	}
	return nil
}

func deriveArchiveRuleName(r FeedArchiveRule) string {
	if r.Pattern != "" {
		if r.MatchType == "keywords" {
			kws := splitArchiveKeywords(r.Pattern)
			if len(kws) > 0 {
				label := strings.Join(kws[:min(len(kws), 3)], " / ")
				if len(kws) > 3 {
					label += "…"
				}
				runes := []rune(label)
				if len(runes) > 48 {
					return string(runes[:48]) + "…"
				}
				return label
			}
		}
		runes := []rune(r.Pattern)
		if len(runes) > 48 {
			return "正则: " + string(runes[:48]) + "…"
		}
		return "正则: " + r.Pattern
	}
	if r.MaxContentChars > 0 {
		return fmt.Sprintf("短文（少于 %d 字）", r.MaxContentChars)
	}
	return "归档规则"
}

// CompileArchiveRule pre-parses keywords or compiles the RE2 regex for fast repeated evaluation.
func CompileArchiveRule(r FeedArchiveRule) (CompiledArchiveRule, error) {
	if err := ValidateAndNormalizeArchiveRule(&r); err != nil {
		return CompiledArchiveRule{}, err
	}
	cr := CompiledArchiveRule{Rule: r}
	if r.Pattern != "" {
		if r.MatchType == "keywords" {
			cr.keywords = splitArchiveKeywords(r.Pattern)
		} else {
			re, err := regexp.Compile(r.Pattern)
			if err != nil {
				return CompiledArchiveRule{}, fmt.Errorf("%w: %v", ErrInvalidArchiveRule, err)
			}
			cr.regex = re
		}
	}
	return cr, nil
}

// CompileArchiveRules compiles all valid rules in order, skipping any malformed legacy rows safely.
func CompileArchiveRules(rules []FeedArchiveRule) []CompiledArchiveRule {
	out := make([]CompiledArchiveRule, 0, len(rules))
	for _, r := range rules {
		cr, err := CompileArchiveRule(r)
		if err != nil {
			continue
		}
		out = append(out, cr)
	}
	return out
}

// MatchCompiledArchiveRule evaluates a single compiled rule against candidate fields.
func MatchCompiledArchiveRule(cr CompiledArchiveRule, in ArchiveMatchInput) bool {
	if cr.Rule.Pattern == "" && cr.Rule.MaxContentChars <= 0 {
		return false
	}
	if cr.Rule.Pattern != "" {
		var target string
		switch cr.Rule.MatchField {
		case "title":
			target = in.Title
		case "title_summary":
			if in.Summary != "" {
				target = in.Title + "\n" + in.Summary
			} else {
				target = in.Title
			}
		case "content":
			target = in.PlainContent
			if strings.TrimSpace(target) == "" {
				target = in.Summary
			}
		case "author":
			target = in.Author
		case "url":
			target = in.URL
		default:
			target = in.Title
		}
		if cr.Rule.MatchType == "regex" {
			if cr.regex == nil || !cr.regex.MatchString(target) {
				return false
			}
		} else {
			low := strings.ToLower(target)
			matchedKw := false
			for _, kw := range cr.keywords {
				if strings.Contains(low, kw) {
					matchedKw = true
					break
				}
			}
			if !matchedKw {
				return false
			}
		}
	}
	if cr.Rule.MaxContentChars > 0 {
		bodyText := strings.TrimSpace(in.PlainContent)
		if bodyText == "" {
			bodyText = strings.TrimSpace(in.Summary)
		}
		compact := strings.Join(strings.Fields(bodyText), " ")
		if len([]rune(compact)) >= cr.Rule.MaxContentChars {
			return false
		}
	}
	return true
}

// MatchArchiveRule compiles and evaluates a single archive rule against in.
func MatchArchiveRule(rule FeedArchiveRule, in ArchiveMatchInput) bool {
	cr, err := CompileArchiveRule(rule)
	if err != nil {
		return false
	}
	return MatchCompiledArchiveRule(cr, in)
}

// MatchCompiledArchiveRules checks a list of enabled rules and returns whether any rule matched,
// whether any matching rule requests mark_read, and the first matched rule ID.
func MatchCompiledArchiveRules(rules []CompiledArchiveRule, in ArchiveMatchInput) (matched bool, markRead bool, ruleID int64) {
	for _, cr := range rules {
		if !cr.Rule.Enabled {
			continue
		}
		if MatchCompiledArchiveRule(cr, in) {
			if !matched {
				matched = true
				ruleID = cr.Rule.ID
			}
			if cr.Rule.MarkRead {
				markRead = true
				return true, true, ruleID
			}
		}
	}
	return matched, markRead, ruleID
}

func (s *Store) ensureFeedOwnedByUser(ctx context.Context, userID, feedID int64) error {
	if userID <= 0 || feedID <= 0 {
		return sql.ErrNoRows
	}
	var exists int
	if err := s.DB.QueryRowContext(ctx, `SELECT 1 FROM feeds WHERE id = ? AND user_id = ?`, feedID, userID).Scan(&exists); err != nil {
		return err
	}
	return nil
}

func scanFeedArchiveRule(scanner interface{ Scan(dest ...any) error }) (FeedArchiveRule, error) {
	var r FeedArchiveRule
	var markRead, enabled int
	if err := scanner.Scan(
		&r.ID, &r.UserID, &r.FeedID, &r.Name, &r.MatchField, &r.MatchType,
		&r.Pattern, &r.MaxContentChars, &markRead, &enabled, &r.CreatedAt, &r.UpdatedAt,
	); err != nil {
		return FeedArchiveRule{}, err
	}
	r.MarkRead = markRead != 0
	r.Enabled = enabled != 0
	return r, nil
}

// ListFeedArchiveRules lists all archive rules belonging to feedID owned by userID.
func (s *Store) ListFeedArchiveRules(ctx context.Context, userID, feedID int64) ([]FeedArchiveRule, error) {
	if err := s.ensureFeedOwnedByUser(ctx, userID, feedID); err != nil {
		return nil, err
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id, user_id, feed_id, name, match_field, match_type, pattern, max_content_chars, mark_read, enabled, created_at, updated_at
		FROM feed_archive_rules
		WHERE user_id = ? AND feed_id = ?
		ORDER BY id ASC
	`, userID, feedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := []FeedArchiveRule{}
	for rows.Next() {
		r, err := scanFeedArchiveRule(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	return rules, rows.Err()
}

// ListEnabledFeedArchiveRules returns only enabled archive rules for feedID (used at fetch time).
func (s *Store) ListEnabledFeedArchiveRules(ctx context.Context, userID, feedID int64) ([]FeedArchiveRule, error) {
	if userID <= 0 || feedID <= 0 {
		return []FeedArchiveRule{}, nil
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id, user_id, feed_id, name, match_field, match_type, pattern, max_content_chars, mark_read, enabled, created_at, updated_at
		FROM feed_archive_rules
		WHERE user_id = ? AND feed_id = ? AND enabled = 1
		ORDER BY id ASC
	`, userID, feedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := []FeedArchiveRule{}
	for rows.Next() {
		r, err := scanFeedArchiveRule(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	return rules, rows.Err()
}

// CreateFeedArchiveRule validates and creates a new per-feed archive rule scoped to userID.
func (s *Store) CreateFeedArchiveRule(ctx context.Context, userID, feedID int64, input FeedArchiveRule) (*FeedArchiveRule, error) {
	if err := s.ensureFeedOwnedByUser(ctx, userID, feedID); err != nil {
		return nil, err
	}
	if err := ValidateAndNormalizeArchiveRule(&input); err != nil {
		return nil, err
	}

	var count int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM feed_archive_rules WHERE user_id = ? AND feed_id = ?`, userID, feedID).Scan(&count); err != nil {
		return nil, err
	}
	if count >= MaxArchiveRulesPerFeed {
		return nil, fmt.Errorf("%w: 单个订阅源最多配置 %d 条归档规则", ErrArchiveRuleLimitExceeded, MaxArchiveRulesPerFeed)
	}

	markReadInt := 0
	if input.MarkRead {
		markReadInt = 1
	}
	enabledInt := 0
	if input.Enabled {
		enabledInt = 1
	}

	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO feed_archive_rules(user_id, feed_id, name, match_field, match_type, pattern, max_content_chars, mark_read, enabled)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, userID, feedID, input.Name, input.MatchField, input.MatchType, input.Pattern, input.MaxContentChars, markReadInt, enabledInt)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	created, err := scanFeedArchiveRule(s.DB.QueryRowContext(ctx, `
		SELECT id, user_id, feed_id, name, match_field, match_type, pattern, max_content_chars, mark_read, enabled, created_at, updated_at
		FROM feed_archive_rules
		WHERE id = ? AND user_id = ? AND feed_id = ?
	`, id, userID, feedID))
	if err != nil {
		return nil, err
	}
	return &created, nil
}

// UpdateFeedArchiveRule applies a partial update to an existing archive rule owned by userID.
func (s *Store) UpdateFeedArchiveRule(ctx context.Context, userID, feedID, ruleID int64, patch FeedArchiveRulePatch) (*FeedArchiveRule, error) {
	cur, err := scanFeedArchiveRule(s.DB.QueryRowContext(ctx, `
		SELECT id, user_id, feed_id, name, match_field, match_type, pattern, max_content_chars, mark_read, enabled, created_at, updated_at
		FROM feed_archive_rules
		WHERE id = ? AND user_id = ? AND feed_id = ?
	`, ruleID, userID, feedID))
	if err != nil {
		return nil, err
	}
	if patch.Name != nil {
		cur.Name = *patch.Name
	}
	if patch.MatchField != nil {
		cur.MatchField = *patch.MatchField
	}
	if patch.MatchType != nil {
		cur.MatchType = *patch.MatchType
	}
	if patch.Pattern != nil {
		cur.Pattern = *patch.Pattern
	}
	if patch.MaxContentChars != nil {
		cur.MaxContentChars = *patch.MaxContentChars
	}
	if patch.MarkRead != nil {
		cur.MarkRead = *patch.MarkRead
	}
	if patch.Enabled != nil {
		cur.Enabled = *patch.Enabled
	}
	if err := ValidateAndNormalizeArchiveRule(&cur); err != nil {
		return nil, err
	}

	markReadInt := 0
	if cur.MarkRead {
		markReadInt = 1
	}
	enabledInt := 0
	if cur.Enabled {
		enabledInt = 1
	}

	if _, err := s.DB.ExecContext(ctx, `
		UPDATE feed_archive_rules
		SET name = ?, match_field = ?, match_type = ?, pattern = ?, max_content_chars = ?, mark_read = ?, enabled = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ? AND feed_id = ?
	`, cur.Name, cur.MatchField, cur.MatchType, cur.Pattern, cur.MaxContentChars, markReadInt, enabledInt, ruleID, userID, feedID); err != nil {
		return nil, err
	}
	updated, err := scanFeedArchiveRule(s.DB.QueryRowContext(ctx, `
		SELECT id, user_id, feed_id, name, match_field, match_type, pattern, max_content_chars, mark_read, enabled, created_at, updated_at
		FROM feed_archive_rules
		WHERE id = ? AND user_id = ? AND feed_id = ?
	`, ruleID, userID, feedID))
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// DeleteFeedArchiveRule deletes a rule strictly scoped by userID and feedID.
func (s *Store) DeleteFeedArchiveRule(ctx context.Context, userID, feedID, ruleID int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM feed_archive_rules WHERE id = ? AND user_id = ? AND feed_id = ?`, ruleID, userID, feedID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func rulesNeedPlainBody(rules []CompiledArchiveRule) bool {
	for _, cr := range rules {
		if cr.Rule.MatchField == "content" || cr.Rule.MaxContentChars > 0 {
			return true
		}
	}
	return false
}

// PreviewFeedArchiveRules evaluates either a single draft rule (when draft != nil) or all enabled rules of feedID
// against existing unprotected, non-archived entries without mutating any data.
func (s *Store) PreviewFeedArchiveRules(ctx context.Context, userID, feedID int64, draft *FeedArchiveRule) (*ArchiveRulePreviewResult, error) {
	if err := s.ensureFeedOwnedByUser(ctx, userID, feedID); err != nil {
		return nil, err
	}

	var compiled []CompiledArchiveRule
	if draft != nil {
		ruleCopy := *draft
		ruleCopy.Enabled = true
		cr, err := CompileArchiveRule(ruleCopy)
		if err != nil {
			return nil, err
		}
		compiled = []CompiledArchiveRule{cr}
	} else {
		rules, err := s.ListEnabledFeedArchiveRules(ctx, userID, feedID)
		if err != nil {
			return nil, err
		}
		compiled = CompileArchiveRules(rules)
	}

	res := &ArchiveRulePreviewResult{
		Samples: []ArchiveRulePreviewSample{},
	}
	if len(compiled) == 0 {
		return res, nil
	}

	needBody := rulesNeedPlainBody(compiled)
	query := `
		SELECT e.id, e.title, e.summary, e.author, e.url, e.published_at, e.is_read,
		       CASE WHEN ? = 1 THEN e.content_html ELSE '' END,
		       CASE WHEN ? = 1 THEN e.fulltext_html ELSE '' END
		FROM entries e
		WHERE e.user_id = ?
		  AND e.feed_id = ?
		  AND e.archived_at IS NULL
		  AND e.is_read_later = 0
		  AND e.is_media_pinned = 0
		  AND e.id NOT IN (SELECT entry_id FROM entry_tags)
		  AND e.id NOT IN (SELECT entry_id FROM entry_annotations)
		  AND e.id NOT IN (SELECT source_entry_id FROM entry_links)
		  AND e.id NOT IN (SELECT target_entry_id FROM entry_links)
		ORDER BY e.published_at DESC, e.id DESC
	`
	needBodyInt := 0
	if needBody {
		needBodyInt = 1
	}
	rows, err := s.readDB().QueryContext(ctx, query, needBodyInt, needBodyInt, userID, feedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var title, summary, author, rawURL, contentHTML, fulltextHTML string
		var publishedAt time.Time
		var isRead int
		if err := rows.Scan(&id, &title, &summary, &author, &rawURL, &publishedAt, &isRead, &contentHTML, &fulltextHTML); err != nil {
			return nil, err
		}
		res.EvaluatedCount++
		plain := ""
		if needBody {
			if strings.TrimSpace(fulltextHTML) != "" {
				plain = readability.ExtractPlainText(fulltextHTML)
			}
			if strings.TrimSpace(plain) == "" && strings.TrimSpace(contentHTML) != "" {
				plain = readability.ExtractPlainText(contentHTML)
			}
		}
		matched, _, _ := MatchCompiledArchiveRules(compiled, ArchiveMatchInput{
			Title:        title,
			Summary:      summary,
			PlainContent: plain,
			Author:       author,
			URL:          rawURL,
		})
		if matched {
			res.MatchedCount++
			if len(res.Samples) < 10 {
				res.Samples = append(res.Samples, ArchiveRulePreviewSample{
					ID:          id,
					Title:       title,
					PublishedAt: publishedAt,
					IsRead:      isRead != 0,
				})
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

// ApplyFeedArchiveRules archives all existing unprotected, non-archived entries of feedID that match enabled rules,
// advancing sync_seq atomically inside a single transaction.
func (s *Store) ApplyFeedArchiveRules(ctx context.Context, userID, feedID int64) (int, error) {
	if err := s.ensureFeedOwnedByUser(ctx, userID, feedID); err != nil {
		return 0, err
	}
	rules, err := s.ListEnabledFeedArchiveRules(ctx, userID, feedID)
	if err != nil {
		return 0, err
	}
	compiled := CompileArchiveRules(rules)
	if len(compiled) == 0 {
		return 0, nil
	}

	needBody := rulesNeedPlainBody(compiled)
	needBodyInt := 0
	if needBody {
		needBodyInt = 1
	}

	rows, err := s.DB.QueryContext(ctx, `
		SELECT e.id, e.title, e.summary, e.author, e.url,
		       CASE WHEN ? = 1 THEN e.content_html ELSE '' END,
		       CASE WHEN ? = 1 THEN e.fulltext_html ELSE '' END
		FROM entries e
		WHERE e.user_id = ?
		  AND e.feed_id = ?
		  AND e.archived_at IS NULL
		  AND e.is_read_later = 0
		  AND e.is_media_pinned = 0
		  AND e.id NOT IN (SELECT entry_id FROM entry_tags)
		  AND e.id NOT IN (SELECT entry_id FROM entry_annotations)
		  AND e.id NOT IN (SELECT source_entry_id FROM entry_links)
		  AND e.id NOT IN (SELECT target_entry_id FROM entry_links)
		ORDER BY e.id ASC
	`, needBodyInt, needBodyInt, userID, feedID)
	if err != nil {
		return 0, err
	}
	type applyTarget struct {
		entryID  int64
		markRead bool
	}
	var targets []applyTarget
	for rows.Next() {
		var id int64
		var title, summary, author, rawURL, contentHTML, fulltextHTML string
		if scanErr := rows.Scan(&id, &title, &summary, &author, &rawURL, &contentHTML, &fulltextHTML); scanErr != nil {
			rows.Close()
			return 0, scanErr
		}
		plain := ""
		if needBody {
			if strings.TrimSpace(fulltextHTML) != "" {
				plain = readability.ExtractPlainText(fulltextHTML)
			}
			if strings.TrimSpace(plain) == "" && strings.TrimSpace(contentHTML) != "" {
				plain = readability.ExtractPlainText(contentHTML)
			}
		}
		matched, markRead, _ := MatchCompiledArchiveRules(compiled, ArchiveMatchInput{
			Title:        title,
			Summary:      summary,
			PlainContent: plain,
			Author:       author,
			URL:          rawURL,
		})
		if matched {
			targets = append(targets, applyTarget{entryID: id, markRead: markRead})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(targets) == 0 {
		return 0, nil
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC()
	var archivedIDs []int64
	markReadStmt, err := tx.PrepareContext(ctx, `
		UPDATE entries
		SET archived_at = CURRENT_TIMESTAMP,
		    is_read = 1,
		    read_updated_at = COALESCE(read_updated_at, ?)
		WHERE id = ?
		  AND user_id = ?
		  AND feed_id = ?
		  AND archived_at IS NULL
		  AND is_read_later = 0
		  AND is_media_pinned = 0
		  AND id NOT IN (SELECT entry_id FROM entry_tags)
		  AND id NOT IN (SELECT entry_id FROM entry_annotations)
		  AND id NOT IN (SELECT source_entry_id FROM entry_links)
		  AND id NOT IN (SELECT target_entry_id FROM entry_links)
	`)
	if err != nil {
		return 0, err
	}
	defer markReadStmt.Close()

	keepUnreadStmt, err := tx.PrepareContext(ctx, `
		UPDATE entries
		SET archived_at = CURRENT_TIMESTAMP
		WHERE id = ?
		  AND user_id = ?
		  AND feed_id = ?
		  AND archived_at IS NULL
		  AND is_read_later = 0
		  AND is_media_pinned = 0
		  AND id NOT IN (SELECT entry_id FROM entry_tags)
		  AND id NOT IN (SELECT entry_id FROM entry_annotations)
		  AND id NOT IN (SELECT source_entry_id FROM entry_links)
		  AND id NOT IN (SELECT target_entry_id FROM entry_links)
	`)
	if err != nil {
		return 0, err
	}
	defer keepUnreadStmt.Close()

	for _, t := range targets {
		var res sql.Result
		if t.markRead {
			res, err = markReadStmt.ExecContext(ctx, now, t.entryID, userID, feedID)
		} else {
			res, err = keepUnreadStmt.ExecContext(ctx, t.entryID, userID, feedID)
		}
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			archivedIDs = append(archivedIDs, t.entryID)
		}
	}
	if len(archivedIDs) > 0 {
		if _, err := TouchEntriesSyncSeqTx(ctx, tx, archivedIDs); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(archivedIDs), nil
}
