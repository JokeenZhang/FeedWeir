package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/readability"
)

const (
	// MaxIngestRulesPerUser caps per-user ingest rules to keep fetch-time evaluation fast and bounded.
	MaxIngestRulesPerUser = 100
	// maxIngestRulePatternBytes bounds keyword/regex pattern length.
	maxIngestRulePatternBytes = 512
	// maxIngestRuleTags bounds auto-tags per rule.
	maxIngestRuleTags = 10
	// maxIngestRuleTagRunes bounds rune length per auto-tag name.
	maxIngestRuleTagRunes = 40
	// maxIngestRuleNameRunes bounds display name length.
	maxIngestRuleNameRunes = 80
	// ingestRulePreviewScanLimit bounds historical entries inspected during dry-run previews.
	ingestRulePreviewScanLimit = 200
	// ingestRulePreviewSampleCap bounds sample entries returned by dry-run previews.
	ingestRulePreviewSampleCap = 20
)

var (
	// ErrInvalidIngestRule indicates a rule failed validation.
	ErrInvalidIngestRule = errors.New("invalid ingest rule")
	// ErrIngestRuleLimitExceeded indicates a user has reached MaxIngestRulesPerUser.
	ErrIngestRuleLimitExceeded = errors.New("ingest rule limit exceeded")
)

// IngestRule defines an automated ingest pipeline rule across global, folder, or single-feed scope.
type IngestRule struct {
	ID              int64      `json:"id"`
	UserID          int64      `json:"user_id"`
	Name            string     `json:"name"`
	ScopeType       string     `json:"scope_type"`
	ScopeID         int64      `json:"scope_id"`
	Priority        int        `json:"priority"`
	MatchField      string     `json:"match_field"`
	MatchType       string     `json:"match_type"`
	Pattern         string     `json:"pattern"`
	ActionDrop      bool       `json:"action_drop"`
	ActionMarkRead  bool       `json:"action_mark_read"`
	ActionArchive   bool       `json:"action_archive"`
	ActionReadLater bool       `json:"action_read_later"`
	ActionPinMedia  bool       `json:"action_pin_media"`
	ActionTags      []string   `json:"action_tags"`
	WebhookURL      string     `json:"-"`
	WebhookFormat   string     `json:"webhook_format"`
	StopOnMatch     bool       `json:"stop_on_match"`
	Enabled         bool       `json:"enabled"`
	HitCount        int64      `json:"hit_count"`
	LastHitAt       *time.Time `json:"last_hit_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// IngestRuleView is the API-safe representation of IngestRule without plaintext webhook URLs.
type IngestRuleView struct {
	ID              int64      `json:"id"`
	UserID          int64      `json:"user_id"`
	Name            string     `json:"name"`
	ScopeType       string     `json:"scope_type"`
	ScopeID         int64      `json:"scope_id"`
	Priority        int        `json:"priority"`
	MatchField      string     `json:"match_field"`
	MatchType       string     `json:"match_type"`
	Pattern         string     `json:"pattern"`
	ActionDrop      bool       `json:"action_drop"`
	ActionMarkRead  bool       `json:"action_mark_read"`
	ActionArchive   bool       `json:"action_archive"`
	ActionReadLater bool       `json:"action_read_later"`
	ActionPinMedia  bool       `json:"action_pin_media"`
	ActionTags      []string   `json:"action_tags"`
	HasWebhook      bool       `json:"has_webhook"`
	WebhookHost     string     `json:"webhook_host"`
	WebhookFormat   string     `json:"webhook_format"`
	StopOnMatch     bool       `json:"stop_on_match"`
	Enabled         bool       `json:"enabled"`
	HitCount        int64      `json:"hit_count"`
	LastHitAt       *time.Time `json:"last_hit_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// IngestRulePatch represents partial updates to an existing IngestRule.
type IngestRulePatch struct {
	Name            *string
	ScopeType       *string
	ScopeID         *int64
	Priority        *int
	MatchField      *string
	MatchType       *string
	Pattern         *string
	ActionDrop      *bool
	ActionMarkRead  *bool
	ActionArchive   *bool
	ActionReadLater *bool
	ActionPinMedia  *bool
	ActionTags      *[]string
	WebhookURL      *string
	ClearWebhook    bool
	WebhookFormat   *string
	StopOnMatch     *bool
	Enabled         *bool
}

// IngestWebhookTarget describes a matched rule's webhook destination to dispatch asynchronously.
type IngestWebhookTarget struct {
	RuleID   int64
	RuleName string
	URL      string
	Format   string
}

// IngestRuleEvalResult aggregates combined actions from all matching ingest rules.
type IngestRuleEvalResult struct {
	MatchedRuleIDs []int64
	Drop           bool
	MarkRead       bool
	Archive        bool
	ReadLater      bool
	PinMedia       bool
	Tags           []string
	Webhooks       []IngestWebhookTarget
}

// CompiledIngestRule holds a validated rule with pre-parsed keywords or compiled RE2 regex.
type CompiledIngestRule struct {
	Rule     IngestRule
	keywords []string
	regex    *regexp.Regexp
}

// IngestRulePreviewSample summarizes a single historical entry matched during a dry-run preview.
type IngestRulePreviewSample struct {
	ID          int64     `json:"id"`
	FeedTitle   string    `json:"feed_title"`
	Title       string    `json:"title"`
	PublishedAt time.Time `json:"published_at"`
	IsRead      bool      `json:"is_read"`
}

// IngestRulePreviewResult reports dry-run match counts and sample titles across a rule's scope.
type IngestRulePreviewResult struct {
	MatchedCount   int                       `json:"matched_count"`
	EvaluatedCount int                       `json:"evaluated_count"`
	Samples        []IngestRulePreviewSample `json:"samples"`
}

// ToView returns an API-safe copy with plaintext webhook_url stripped.
func (r IngestRule) ToView() IngestRuleView {
	tags := r.ActionTags
	if tags == nil {
		tags = []string{}
	}
	host := ""
	hasWebhook := strings.TrimSpace(r.WebhookURL) != ""
	if hasWebhook {
		if u, err := url.Parse(strings.TrimSpace(r.WebhookURL)); err == nil && u.Scheme != "" && u.Host != "" {
			// Expose only scheme + host so secret bot tokens in path/query never leak back to the UI.
			host = strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
		}
	}
	return IngestRuleView{
		ID:              r.ID,
		UserID:          r.UserID,
		Name:            r.Name,
		ScopeType:       r.ScopeType,
		ScopeID:         r.ScopeID,
		Priority:        r.Priority,
		MatchField:      r.MatchField,
		MatchType:       r.MatchType,
		Pattern:         r.Pattern,
		ActionDrop:      r.ActionDrop,
		ActionMarkRead:  r.ActionMarkRead,
		ActionArchive:   r.ActionArchive,
		ActionReadLater: r.ActionReadLater,
		ActionPinMedia:  r.ActionPinMedia,
		ActionTags:      tags,
		HasWebhook:      hasWebhook,
		WebhookHost:     host,
		WebhookFormat:   r.WebhookFormat,
		StopOnMatch:     r.StopOnMatch,
		Enabled:         r.Enabled,
		HitCount:        r.HitCount,
		LastHitAt:       r.LastHitAt,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}

func (s *Store) ensureIngestRulesTable(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS ingest_rules (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL DEFAULT '',
			scope_type TEXT NOT NULL DEFAULT 'global' CHECK (scope_type IN ('global', 'folder', 'feed')),
			scope_id INTEGER NOT NULL DEFAULT 0,
			priority INTEGER NOT NULL DEFAULT 0,
			match_field TEXT NOT NULL DEFAULT 'title' CHECK (match_field IN ('title', 'title_summary', 'content', 'author', 'url')),
			match_type TEXT NOT NULL DEFAULT 'contains' CHECK (match_type IN ('contains', 'exclude', 'regex')),
			pattern TEXT NOT NULL DEFAULT '',
			action_drop INTEGER NOT NULL DEFAULT 0,
			action_mark_read INTEGER NOT NULL DEFAULT 0,
			action_archive INTEGER NOT NULL DEFAULT 0,
			action_read_later INTEGER NOT NULL DEFAULT 0,
			action_pin_media INTEGER NOT NULL DEFAULT 0,
			action_tags TEXT NOT NULL DEFAULT '[]',
			webhook_url TEXT NOT NULL DEFAULT '',
			webhook_format TEXT NOT NULL DEFAULT 'json' CHECK (webhook_format IN ('json', 'feishu', 'bark', 'telegram')),
			stop_on_match INTEGER NOT NULL DEFAULT 0,
			enabled INTEGER NOT NULL DEFAULT 1,
			hit_count INTEGER NOT NULL DEFAULT 0,
			last_hit_at DATETIME,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_ingest_rules_user ON ingest_rules(user_id, enabled, priority, id);
	`)
	return err
}

func normalizeIngestRuleTags(raw []string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		name := strings.TrimSpace(t)
		if name == "" {
			continue
		}
		if utf8.RuneCountInString(name) > maxIngestRuleTagRunes {
			name = string([]rune(name)[:maxIngestRuleTagRunes])
		}
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, name)
		if len(out) >= maxIngestRuleTags {
			break
		}
	}
	return out
}

func compileIngestRegex(pattern string) (*regexp.Regexp, error) {
	p := pattern
	if !strings.HasPrefix(p, "(?") {
		p = "(?i)" + p
	}
	return regexp.Compile(p)
}

// ValidateAndNormalizeIngestRule validates and normalizes rule fields in place.
func ValidateAndNormalizeIngestRule(r *IngestRule) error {
	if r == nil {
		return fmt.Errorf("%w: rule is nil", ErrInvalidIngestRule)
	}
	r.Name = strings.TrimSpace(r.Name)
	if utf8.RuneCountInString(r.Name) > maxIngestRuleNameRunes {
		r.Name = string([]rune(r.Name)[:maxIngestRuleNameRunes])
	}

	r.ScopeType = strings.ToLower(strings.TrimSpace(r.ScopeType))
	if r.ScopeType == "" {
		r.ScopeType = "global"
	}
	switch r.ScopeType {
	case "global":
		r.ScopeID = 0
	case "folder", "feed":
		if r.ScopeID <= 0 {
			return fmt.Errorf("%w: 必须选择有效的目标文件夹或订阅源", ErrInvalidIngestRule)
		}
	default:
		return fmt.Errorf("%w: 无效的作用域 %q", ErrInvalidIngestRule, r.ScopeType)
	}

	r.MatchField = strings.ToLower(strings.TrimSpace(r.MatchField))
	if r.MatchField == "" {
		r.MatchField = "title"
	}
	switch r.MatchField {
	case "title", "title_summary", "content", "author", "url":
	default:
		return fmt.Errorf("%w: 无效的匹配范围 %q", ErrInvalidIngestRule, r.MatchField)
	}

	r.MatchType = strings.ToLower(strings.TrimSpace(r.MatchType))
	if r.MatchType == "" {
		r.MatchType = "contains"
	}
	switch r.MatchType {
	case "contains", "exclude", "regex":
	default:
		return fmt.Errorf("%w: 无效的匹配方式 %q", ErrInvalidIngestRule, r.MatchType)
	}

	r.Pattern = strings.TrimSpace(r.Pattern)
	if r.Pattern == "" {
		return fmt.Errorf("%w: 匹配内容不能为空", ErrInvalidIngestRule)
	}
	if len(r.Pattern) > maxIngestRulePatternBytes {
		return fmt.Errorf("%w: 匹配表达式过长（最多 %d 字节）", ErrInvalidIngestRule, maxIngestRulePatternBytes)
	}
	if r.MatchType == "regex" {
		if _, err := compileIngestRegex(r.Pattern); err != nil {
			return fmt.Errorf("%w: 正则表达式非法: %v", ErrInvalidIngestRule, err)
		}
	} else {
		if len(splitArchiveKeywords(r.Pattern)) == 0 {
			return fmt.Errorf("%w: 至少需要一个有效关键词", ErrInvalidIngestRule)
		}
	}

	r.ActionTags = normalizeIngestRuleTags(r.ActionTags)

	r.WebhookFormat = strings.ToLower(strings.TrimSpace(r.WebhookFormat))
	if r.WebhookFormat == "" {
		r.WebhookFormat = "json"
	}
	switch r.WebhookFormat {
	case "json", "feishu", "bark", "telegram":
	default:
		return fmt.Errorf("%w: 无效的 Webhook 格式 %q", ErrInvalidIngestRule, r.WebhookFormat)
	}

	r.WebhookURL = strings.TrimSpace(r.WebhookURL)
	if r.WebhookURL != "" {
		if strings.ContainsAny(r.WebhookURL, "\r\n") {
			return fmt.Errorf("%w: Webhook 地址非法", ErrInvalidIngestRule)
		}
		u, err := url.Parse(r.WebhookURL)
		if err != nil || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") || strings.TrimSpace(u.Host) == "" || u.User != nil {
			return fmt.Errorf("%w: Webhook 地址必须是有效的 http/https URL（禁止内嵌账号密码）", ErrInvalidIngestRule)
		}
	}

	if r.ActionDrop && r.WebhookURL != "" {
		return fmt.Errorf("%w: 「直接丢弃」规则不支持同时触发 Webhook 推送", ErrInvalidIngestRule)
	}

	// Protected actions (read_later / pin_media) always supersede archive folding.
	if r.ActionReadLater || r.ActionPinMedia {
		r.ActionArchive = false
	}

	if !r.ActionDrop && !r.ActionMarkRead && !r.ActionArchive && !r.ActionReadLater &&
		!r.ActionPinMedia && len(r.ActionTags) == 0 && r.WebhookURL == "" {
		return fmt.Errorf("%w: 请至少启用一个执行动作", ErrInvalidIngestRule)
	}
	return nil
}

func (s *Store) verifyIngestRuleScopeOwner(ctx context.Context, userID int64, scopeType string, scopeID int64) error {
	switch scopeType {
	case "global":
		return nil
	case "folder":
		var count int
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM folders WHERE id = ? AND user_id = ?`, scopeID, userID).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return sql.ErrNoRows
		}
		return nil
	case "feed":
		var count int
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE id = ? AND user_id = ? AND unsubscribed_at IS NULL`, scopeID, userID).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return sql.ErrNoRows
		}
		return nil
	default:
		return fmt.Errorf("%w: 无效的作用域 %q", ErrInvalidIngestRule, scopeType)
	}
}

const ingestRuleSelectColumns = `
	id, user_id, name, scope_type, scope_id, priority,
	match_field, match_type, pattern,
	action_drop, action_mark_read, action_archive, action_read_later, action_pin_media,
	action_tags, webhook_url, webhook_format, stop_on_match, enabled,
	hit_count, last_hit_at, created_at, updated_at
`

func scanIngestRule(scanner interface{ Scan(dest ...any) error }) (IngestRule, error) {
	var r IngestRule
	var tagsJSON string
	var dropInt, markReadInt, archiveInt, readLaterInt, pinMediaInt, stopInt, enabledInt int
	var lastHitAt sql.NullTime
	err := scanner.Scan(
		&r.ID, &r.UserID, &r.Name, &r.ScopeType, &r.ScopeID, &r.Priority,
		&r.MatchField, &r.MatchType, &r.Pattern,
		&dropInt, &markReadInt, &archiveInt, &readLaterInt, &pinMediaInt,
		&tagsJSON, &r.WebhookURL, &r.WebhookFormat, &stopInt, &enabledInt,
		&r.HitCount, &lastHitAt, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return r, err
	}
	r.ActionDrop = dropInt != 0
	r.ActionMarkRead = markReadInt != 0
	r.ActionArchive = archiveInt != 0
	r.ActionReadLater = readLaterInt != 0
	r.ActionPinMedia = pinMediaInt != 0
	r.StopOnMatch = stopInt != 0
	r.Enabled = enabledInt != 0
	if lastHitAt.Valid {
		t := lastHitAt.Time.UTC()
		r.LastHitAt = &t
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	if strings.TrimSpace(tagsJSON) != "" {
		if uErr := json.Unmarshal([]byte(tagsJSON), &r.ActionTags); uErr != nil {
			applog.L("db").Warn("failed to unmarshal ingest rule tags", "rule_id", r.ID, "error", applog.RedactError(uErr))
		}
	}
	if r.ActionTags == nil {
		r.ActionTags = []string{}
	}
	return r, nil
}

// ListIngestRules returns all ingest rules owned by userID ordered by priority ascending, then id ascending.
func (s *Store) ListIngestRules(ctx context.Context, userID int64) ([]IngestRule, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT `+ingestRuleSelectColumns+`
		FROM ingest_rules
		WHERE user_id = ?
		ORDER BY priority ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []IngestRule{}
	for rows.Next() {
		r, sErr := scanIngestRule(rows)
		if sErr != nil {
			return nil, sErr
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// GetIngestRule fetches a single ingest rule owned by userID.
func (s *Store) GetIngestRule(ctx context.Context, userID, ruleID int64) (*IngestRule, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT `+ingestRuleSelectColumns+`
		FROM ingest_rules
		WHERE id = ? AND user_id = ?
	`, ruleID, userID)
	r, err := scanIngestRule(row)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// CreateIngestRule validates and inserts a new ingest rule scoped to userID.
func (s *Store) CreateIngestRule(ctx context.Context, userID int64, r IngestRule) (*IngestRule, error) {
	if err := ValidateAndNormalizeIngestRule(&r); err != nil {
		return nil, err
	}
	if err := s.verifyIngestRuleScopeOwner(ctx, userID, r.ScopeType, r.ScopeID); err != nil {
		return nil, err
	}
	var count int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingest_rules WHERE user_id = ?`, userID).Scan(&count); err != nil {
		return nil, err
	}
	if count >= MaxIngestRulesPerUser {
		return nil, fmt.Errorf("%w: 每个用户最多创建 %d 条入库规则", ErrIngestRuleLimitExceeded, MaxIngestRulesPerUser)
	}
	tagsBytes, _ := json.Marshal(r.ActionTags)
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO ingest_rules(
			user_id, name, scope_type, scope_id, priority,
			match_field, match_type, pattern,
			action_drop, action_mark_read, action_archive, action_read_later, action_pin_media,
			action_tags, webhook_url, webhook_format, stop_on_match, enabled
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, userID, r.Name, r.ScopeType, r.ScopeID, r.Priority,
		r.MatchField, r.MatchType, r.Pattern,
		boolToIntDB(r.ActionDrop), boolToIntDB(r.ActionMarkRead), boolToIntDB(r.ActionArchive),
		boolToIntDB(r.ActionReadLater), boolToIntDB(r.ActionPinMedia),
		string(tagsBytes), r.WebhookURL, r.WebhookFormat, boolToIntDB(r.StopOnMatch), boolToIntDB(r.Enabled))
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetIngestRule(ctx, userID, id)
}

// UpdateIngestRule applies partial updates to an existing ingest rule owned by userID.
func (s *Store) UpdateIngestRule(ctx context.Context, userID, ruleID int64, patch IngestRulePatch) (*IngestRule, error) {
	cur, err := s.GetIngestRule(ctx, userID, ruleID)
	if err != nil {
		return nil, err
	}
	next := *cur
	if patch.Name != nil {
		next.Name = *patch.Name
	}
	if patch.ScopeType != nil {
		next.ScopeType = *patch.ScopeType
	}
	if patch.ScopeID != nil {
		next.ScopeID = *patch.ScopeID
	}
	if patch.Priority != nil {
		next.Priority = *patch.Priority
	}
	if patch.MatchField != nil {
		next.MatchField = *patch.MatchField
	}
	if patch.MatchType != nil {
		next.MatchType = *patch.MatchType
	}
	if patch.Pattern != nil {
		next.Pattern = *patch.Pattern
	}
	if patch.ActionDrop != nil {
		next.ActionDrop = *patch.ActionDrop
	}
	if patch.ActionMarkRead != nil {
		next.ActionMarkRead = *patch.ActionMarkRead
	}
	if patch.ActionArchive != nil {
		next.ActionArchive = *patch.ActionArchive
	}
	if patch.ActionReadLater != nil {
		next.ActionReadLater = *patch.ActionReadLater
	}
	if patch.ActionPinMedia != nil {
		next.ActionPinMedia = *patch.ActionPinMedia
	}
	if patch.ActionTags != nil {
		next.ActionTags = *patch.ActionTags
	}
	if patch.ClearWebhook {
		next.WebhookURL = ""
	} else if patch.WebhookURL != nil && strings.TrimSpace(*patch.WebhookURL) != "" {
		next.WebhookURL = *patch.WebhookURL
	}
	if patch.WebhookFormat != nil {
		next.WebhookFormat = *patch.WebhookFormat
	}
	if patch.StopOnMatch != nil {
		next.StopOnMatch = *patch.StopOnMatch
	}
	if patch.Enabled != nil {
		next.Enabled = *patch.Enabled
	}

	if err := ValidateAndNormalizeIngestRule(&next); err != nil {
		return nil, err
	}
	if err := s.verifyIngestRuleScopeOwner(ctx, userID, next.ScopeType, next.ScopeID); err != nil {
		return nil, err
	}
	tagsBytes, _ := json.Marshal(next.ActionTags)
	if _, err := s.DB.ExecContext(ctx, `
		UPDATE ingest_rules
		SET name = ?, scope_type = ?, scope_id = ?, priority = ?,
		    match_field = ?, match_type = ?, pattern = ?,
		    action_drop = ?, action_mark_read = ?, action_archive = ?, action_read_later = ?, action_pin_media = ?,
		    action_tags = ?, webhook_url = ?, webhook_format = ?, stop_on_match = ?, enabled = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ?
	`, next.Name, next.ScopeType, next.ScopeID, next.Priority,
		next.MatchField, next.MatchType, next.Pattern,
		boolToIntDB(next.ActionDrop), boolToIntDB(next.ActionMarkRead), boolToIntDB(next.ActionArchive),
		boolToIntDB(next.ActionReadLater), boolToIntDB(next.ActionPinMedia),
		string(tagsBytes), next.WebhookURL, next.WebhookFormat, boolToIntDB(next.StopOnMatch), boolToIntDB(next.Enabled),
		ruleID, userID); err != nil {
		return nil, err
	}
	return s.GetIngestRule(ctx, userID, ruleID)
}

// DeleteIngestRule removes a single ingest rule owned by userID.
func (s *Store) DeleteIngestRule(ctx context.Context, userID, ruleID int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ingest_rules WHERE id = ? AND user_id = ?`, ruleID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ListApplicableIngestRules returns enabled rules matching global, folderID, or feedID for userID.
func (s *Store) ListApplicableIngestRules(ctx context.Context, userID int64, folderID *int64, feedID int64) ([]IngestRule, error) {
	var fID int64
	if folderID != nil {
		fID = *folderID
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT `+ingestRuleSelectColumns+`
		FROM ingest_rules
		WHERE user_id = ? AND enabled = 1
		  AND (
			scope_type = 'global'
			OR (scope_type = 'folder' AND ? > 0 AND scope_id = ?)
			OR (scope_type = 'feed' AND scope_id = ?)
		  )
		ORDER BY priority ASC, id ASC
	`, userID, fID, fID, feedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []IngestRule{}
	for rows.Next() {
		r, sErr := scanIngestRule(rows)
		if sErr != nil {
			return nil, sErr
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// IncrementIngestRuleHits atomically bumps hit counters for matched rules owned by userID.
func (s *Store) IncrementIngestRuleHits(ctx context.Context, userID int64, counts map[int64]int64) error {
	if len(counts) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `
		UPDATE ingest_rules
		SET hit_count = hit_count + ?, last_hit_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ?
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for ruleID, delta := range counts {
		if delta <= 0 {
			continue
		}
		if _, err := stmt.ExecContext(ctx, delta, ruleID, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CompileIngestRules pre-compiles keywords and regexes for fast per-entry evaluation.
func CompileIngestRules(rules []IngestRule) []CompiledIngestRule {
	out := make([]CompiledIngestRule, 0, len(rules))
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		cr := CompiledIngestRule{Rule: r}
		if r.MatchType == "regex" {
			re, err := compileIngestRegex(r.Pattern)
			if err != nil {
				continue
			}
			cr.regex = re
		} else {
			cr.keywords = splitArchiveKeywords(r.Pattern)
			if len(cr.keywords) == 0 {
				continue
			}
		}
		out = append(out, cr)
	}
	return out
}

func ingestTargetText(field string, in ArchiveMatchInput) string {
	switch field {
	case "title_summary":
		return strings.TrimSpace(in.Title + "\n" + in.Summary)
	case "content":
		if strings.TrimSpace(in.PlainContent) != "" {
			return in.PlainContent
		}
		return in.Summary
	case "author":
		return in.Author
	case "url":
		return in.URL
	default:
		return in.Title
	}
}

func matchCompiledIngestRule(cr CompiledIngestRule, in ArchiveMatchInput) bool {
	target := ingestTargetText(cr.Rule.MatchField, in)
	switch cr.Rule.MatchType {
	case "regex":
		return cr.regex != nil && cr.regex.MatchString(target)
	case "exclude":
		lower := strings.ToLower(target)
		for _, kw := range cr.keywords {
			if strings.Contains(lower, kw) {
				return false
			}
		}
		return true
	default:
		lower := strings.ToLower(target)
		for _, kw := range cr.keywords {
			if strings.Contains(lower, kw) {
				return true
			}
		}
		return false
	}
}

// EvaluateIngestRules evaluates all compiled rules in priority order and merges their actions.
func EvaluateIngestRules(compiled []CompiledIngestRule, in ArchiveMatchInput) IngestRuleEvalResult {
	var res IngestRuleEvalResult
	tagSeen := make(map[string]struct{})
	for _, cr := range compiled {
		if !matchCompiledIngestRule(cr, in) {
			continue
		}
		r := cr.Rule
		res.MatchedRuleIDs = append(res.MatchedRuleIDs, r.ID)
		if r.ActionDrop {
			res.Drop = true
			return res
		}
		if r.ActionMarkRead {
			res.MarkRead = true
		}
		if r.ActionArchive {
			res.Archive = true
		}
		if r.ActionReadLater {
			res.ReadLater = true
		}
		if r.ActionPinMedia {
			res.PinMedia = true
		}
		for _, tag := range r.ActionTags {
			key := strings.ToLower(tag)
			if _, ok := tagSeen[key]; !ok {
				tagSeen[key] = struct{}{}
				res.Tags = append(res.Tags, tag)
			}
		}
		if strings.TrimSpace(r.WebhookURL) != "" {
			res.Webhooks = append(res.Webhooks, IngestWebhookTarget{
				RuleID:   r.ID,
				RuleName: r.Name,
				URL:      r.WebhookURL,
				Format:   r.WebhookFormat,
			})
		}
		if r.StopOnMatch {
			break
		}
	}
	// Protected articles must never be auto-folded into the archived list.
	if res.ReadLater || res.PinMedia {
		res.Archive = false
	}
	return res
}

// PreviewIngestRule evaluates a draft rule against recent entries in its scope without mutating DB state.
func (s *Store) PreviewIngestRule(ctx context.Context, userID int64, r IngestRule) (*IngestRulePreviewResult, error) {
	// Allow previewing drafts even before picking actions by defaulting a temporary dummy action flag only for validation.
	draft := r
	draft.Enabled = true
	if !draft.ActionDrop && !draft.ActionMarkRead && !draft.ActionArchive && !draft.ActionReadLater &&
		!draft.ActionPinMedia && len(draft.ActionTags) == 0 && strings.TrimSpace(draft.WebhookURL) == "" {
		draft.ActionMarkRead = true
	}
	if err := ValidateAndNormalizeIngestRule(&draft); err != nil {
		return nil, err
	}
	if err := s.verifyIngestRuleScopeOwner(ctx, userID, draft.ScopeType, draft.ScopeID); err != nil {
		return nil, err
	}
	compiled := CompileIngestRules([]IngestRule{draft})
	if len(compiled) == 0 {
		return &IngestRulePreviewResult{Samples: []IngestRulePreviewSample{}}, nil
	}

	var query string
	var args []any
	switch draft.ScopeType {
	case "folder":
		query = `
			SELECT e.id, COALESCE(f.title, e.feed_title_snapshot), e.title, e.summary, e.content_html, e.author, e.url, e.published_at, e.is_read
			FROM entries e
			JOIN feeds f ON f.id = e.feed_id AND f.user_id = e.user_id
			WHERE e.user_id = ? AND f.folder_id = ? AND f.unsubscribed_at IS NULL
			ORDER BY e.published_at DESC, e.id DESC
			LIMIT ?
		`
		args = []any{userID, draft.ScopeID, ingestRulePreviewScanLimit}
	case "feed":
		query = `
			SELECT e.id, COALESCE(f.title, e.feed_title_snapshot), e.title, e.summary, e.content_html, e.author, e.url, e.published_at, e.is_read
			FROM entries e
			LEFT JOIN feeds f ON f.id = e.feed_id AND f.user_id = e.user_id
			WHERE e.user_id = ? AND e.feed_id = ?
			ORDER BY e.published_at DESC, e.id DESC
			LIMIT ?
		`
		args = []any{userID, draft.ScopeID, ingestRulePreviewScanLimit}
	default:
		query = `
			SELECT e.id, COALESCE(f.title, e.feed_title_snapshot), e.title, e.summary, e.content_html, e.author, e.url, e.published_at, e.is_read
			FROM entries e
			LEFT JOIN feeds f ON f.id = e.feed_id AND f.user_id = e.user_id
			WHERE e.user_id = ?
			ORDER BY e.published_at DESC, e.id DESC
			LIMIT ?
		`
		args = []any{userID, ingestRulePreviewScanLimit}
	}

	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := &IngestRulePreviewResult{Samples: []IngestRulePreviewSample{}}
	for rows.Next() {
		var id int64
		var feedTitle, title, summary, contentHTML, author, entryURL string
		var pubAt time.Time
		var isRead int
		if sErr := rows.Scan(&id, &feedTitle, &title, &summary, &contentHTML, &author, &entryURL, &pubAt, &isRead); sErr != nil {
			return nil, sErr
		}
		out.EvaluatedCount++
		plain := ""
		if draft.MatchField == "content" {
			plain = readability.ExtractPlainText(contentHTML)
		}
		if matchCompiledIngestRule(compiled[0], ArchiveMatchInput{
			Title:        title,
			Summary:      summary,
			PlainContent: plain,
			Author:       author,
			URL:          entryURL,
		}) {
			out.MatchedCount++
			if len(out.Samples) < ingestRulePreviewSampleCap {
				out.Samples = append(out.Samples, IngestRulePreviewSample{
					ID:          id,
					FeedTitle:   feedTitle,
					Title:       title,
					PublishedAt: pubAt.UTC(),
					IsRead:      isRead != 0,
				})
			}
		}
	}
	return out, rows.Err()
}

func boolToIntDB(b bool) int {
	if b {
		return 1
	}
	return 0
}
