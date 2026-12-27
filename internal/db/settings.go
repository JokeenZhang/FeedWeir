package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/httputil"
)

var (
	ErrForbiddenSetting = errors.New("only admin can modify global system settings")
	ErrInvalidSetting   = errors.New("invalid setting value")
	ErrProtectedAdmin   = errors.New("cannot delete admin user")
)

// hasASCIIControlChars reports whether s contains ASCII control characters (0x00..0x1f or 0x7f).
func hasASCIIControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// CanonicalFeedURLKey normalizes a feed URL for deduplication across case, default ports, fragments, and trailing slashes.
// IsValidFeedDefaultView reports whether v is a valid per-feed reading mode option.
func IsValidFeedDefaultView(v string) bool {
	switch v {
	case "global", "feed", "fulltext", "embed":
		return true
	default:
		return false
	}
}

// IsValidFeedMarginNotesMode reports whether v is a valid per-feed margin notes override option.
func IsValidFeedMarginNotesMode(v string) bool {
	switch v {
	case "global", "on", "off":
		return true
	default:
		return false
	}
}

// IsValidDefaultReadMode reports whether v is a valid user-level default reading mode.
func IsValidDefaultReadMode(v string) bool {
	switch v {
	case "feed", "fulltext", "embed":
		return true
	default:
		return false
	}
}

func isValidTheme(v string) bool {
	switch v {
	case "auto", "light", "sepia", "dark":
		return true
	default:
		return false
	}
}

func isValidThemeMode(v string) bool {
	switch v {
	case "auto", "light", "dark":
		return true
	default:
		return false
	}
}

func isValidLightTheme(v string) bool {
	switch v {
	case "pure-white", "rose-paper", "warm-sand", "cream-blue",
		"blush-paper", "soft-amber", "parchment", "vintage-gold",
		"cool-mint", "slate-mist", "olive-paper", "sage-light",
		"warm-gray", "aqua-tint", "ice-blue", "blue-gray":
		return true
	default:
		return false
	}
}

func isValidDarkTheme(v string) bool {
	switch v {
	case "zinc-dark", "oled-black", "rose-dark", "espresso-dark",
		"midnight-orange", "charcoal-pink", "obsidian-mint", "deep-jade",
		"slate-mint", "teal-dark", "slate-blue", "olive-dark",
		"forest-oled", "purple-night", "magenta-oled", "navy-gold":
		return true
	default:
		return false
	}
}

func isValidFontFamily(v string) bool {
	switch v {
	case "sans", "serif", "mono":
		return true
	default:
		return false
	}
}

func isValidStartPage(v string) bool {
	if v == "all" || v == "last" || v == "read_later" || v == "pinned" || v == "today" || v == "history" {
		return true
	}
	for _, prefix := range []string{"feed:", "folder:", "tag:"} {
		if strings.HasPrefix(v, prefix) {
			id, err := strconv.ParseInt(strings.TrimPrefix(v, prefix), 10, 64)
			return err == nil && id > 0
		}
	}
	return false
}

func globalSettingDefaults() map[string]string {
	return map[string]string{
		"proxy_url":                 "",
		"renderer_url":              "",
		"renderer_token":            "",
		"default_refresh_min":       "30",
		"initial_fetch_max_entries": "0",
		"retention_days":            "180",
		"unread_retention_days":     "180",
		"max_user_retention_days":   "0",
		"archive_all_media":         "true",
		"archive_media_on_save":     "true",
		"backup_enabled":            "true",
		"backup_hour":               "3",
		"backup_keep_count":         "14",
		"embedding_enabled":         "false",
		"embedding_base_url":        "",
		"embedding_model":           "",
		"embedding_api_key":         "",
		"embedding_dimensions":      "",
	}
}

func userSettingDefaults() map[string]string {
	defaultViewDesktop, _ := json.Marshal(map[string]any{
		"layout":              "magazine",
		"sort_asc":            false,
		"mark_read_on_scroll": false,
		"show_thumbnail":      true,
		"summary_lines":       2,
		"open_in_new_tab":     false,
		"only_unread":         false,
	})
	defaultViewMobile, _ := json.Marshal(map[string]any{
		"layout":              "magazine",
		"sort_asc":            false,
		"mark_read_on_scroll": false,
		"show_thumbnail":      true,
		"summary_lines":       2,
		"open_in_new_tab":     false,
		"only_unread":         false,
	})
	return map[string]string{
		"theme":                      "auto",
		"theme_mode":                 "auto",
		"light_theme":                "pure-white",
		"dark_theme":                 "zinc-dark",
		"eink_mode":                  "false",
		"font_size":                  "17",
		"font_family":                "sans",
		"line_height":                "1.78",
		"content_width":              "720",
		"start_page":                 "all",
		"lazy_load_images":           "true",
		"hide_toolbar_on_scroll":     "false",
		"click_to_page":              "false",
		"wrap_code_blocks":           "true",
		"show_feed_icons":            "true",
		"show_failed_feed_badge":     "true",
		"show_reading_progress":      "false",
		"user_retention_days":        "",
		"user_unread_retention_days": "",
		"webdav_enabled":             "false",
		"webdav_url":                 "",
		"webdav_username":            "",
		"webdav_path":                "/FeedWeir",
		"webdav_mode":                "profile",
		"webdav_asset_scope":         "protected",
		"webdav_keep_count":          "10",
		"custom_css":                 "",
		"default_read_mode":          "feed",
		"view_desktop_global":        string(defaultViewDesktop),
		"view_mobile_global":         string(defaultViewMobile),
		"view_feed_overrides":        "{}",
		"annotation_margin_notes":    "false",
		"annotation_mark_style":      "underline",
		"annotation_display_mode":    "popup",
		"reader_toc_enabled":         "true",
		"reader_side_panel_tab":      "",
		"annotations_panel_pinned":   "false",
		"annotations_panel_width":    "320",
		"collapsed_folder_ids":       "[]",
		"last_workspace_state":       "",
		"mcp_write_enabled":          "false",
		"reader_paper_theme":         "",
		"reader_toolbar_pins":        "",
		"list_infinite_scroll":       "true",
		"onboarding_dismissed":       "false",
		"cross_feed_dedup_enabled":   "false",
	}
}

func defaultSettingsMap() map[string]string {
	res := make(map[string]string)
	for k, v := range globalSettingDefaults() {
		res[k] = v
	}
	for k, v := range userSettingDefaults() {
		res[k] = v
	}
	return res
}

var (
	globalSettingKeySet = func() map[string]struct{} {
		m := make(map[string]struct{})
		for k := range globalSettingDefaults() {
			m[k] = struct{}{}
		}
		return m
	}()
	userSettingKeySet = func() map[string]struct{} {
		m := make(map[string]struct{})
		for k := range userSettingDefaults() {
			m[k] = struct{}{}
		}
		return m
	}()
)

// IsGlobalSettingKey reports whether key belongs to system-wide settings.
func IsGlobalSettingKey(key string) bool {
	_, ok := globalSettingKeySet[key]
	return ok
}

// IsUserSettingKey reports whether key belongs to per-user preference settings.
func IsUserSettingKey(key string) bool {
	_, ok := userSettingKeySet[key]
	return ok
}

func (s *Store) ensureDefaultSettings(ctx context.Context) error {
	for k, v := range globalSettingDefaults() {
		if _, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO settings(key, value) VALUES (?, ?)`, k, v); err != nil {
			return err
		}
	}
	// Record when entry open tracking started so legacy entries with opened_at IS NULL
	// do not trigger day-one false positives in feed health low-signal checks.
	if _, err := s.DB.ExecContext(ctx,
		`INSERT OR IGNORE INTO settings(key, value) VALUES ('open_tracking_started_at', ?)`,
		time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		return err
	}
	return nil
}

// GetGlobalSettings returns global system settings merged with defaults.
func (s *Store) GetGlobalSettings(ctx context.Context) (map[string]string, error) {
	res := globalSettingDefaults()
	rows, err := s.readDB().QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if IsGlobalSettingKey(k) {
			res[k] = v
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Never return plaintext embedding_api_key via settings read APIs; expose boolean presence flag instead.
	if strings.TrimSpace(res["embedding_api_key"]) != "" {
		res["embedding_has_api_key"] = "true"
	} else {
		res["embedding_has_api_key"] = "false"
	}
	res["embedding_api_key"] = ""
	return res, nil
}

// GetUserSettings returns per-user preferences merged with defaults.
func (s *Store) GetUserSettings(ctx context.Context, userID int64) (map[string]string, error) {
	res := userSettingDefaults()
	seen := make(map[string]bool)
	rows, err := s.readDB().QueryContext(ctx, `SELECT key, value FROM user_settings WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if IsUserSettingKey(k) {
			res[k] = v
			seen[k] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Smoothly derive theme_mode/light_theme for legacy records that only persisted "theme".
	if !seen["theme_mode"] && seen["theme"] {
		switch res["theme"] {
		case "dark":
			res["theme_mode"] = "dark"
		case "light":
			res["theme_mode"] = "light"
		case "sepia":
			res["theme_mode"] = "light"
			if !seen["light_theme"] {
				res["light_theme"] = "warm-sand"
			}
		case "auto":
			res["theme_mode"] = "auto"
		}
	}
	// Keep annotation_display_mode and legacy annotation_margin_notes consistent when only one key was persisted.
	if seen["annotation_display_mode"] && !seen["annotation_margin_notes"] {
		if res["annotation_display_mode"] == "sidebar" {
			res["annotation_margin_notes"] = "true"
		} else {
			res["annotation_margin_notes"] = "false"
		}
	} else if !seen["annotation_display_mode"] && seen["annotation_margin_notes"] {
		if res["annotation_margin_notes"] == "true" {
			res["annotation_display_mode"] = "sidebar"
		} else {
			res["annotation_display_mode"] = "popup"
		}
	}
	return res, nil
}

// GetEffectiveSettings returns user preferences plus global settings when isAdmin is true.
func (s *Store) GetEffectiveSettings(ctx context.Context, userID int64, isAdmin bool) (map[string]string, error) {
	userMap, err := s.GetUserSettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	globalMap, err := s.GetGlobalSettings(ctx)
	if err != nil {
		return nil, err
	}
	vecAvail := globalMap["embedding_enabled"] == "true" &&
		strings.TrimSpace(globalMap["embedding_base_url"]) != "" &&
		strings.TrimSpace(globalMap["embedding_model"]) != ""
	if vecAvail {
		userMap["vector_available"] = "true"
	} else {
		userMap["vector_available"] = "false"
	}
	if !isAdmin {
		return userMap, nil
	}
	for k, v := range globalMap {
		userMap[k] = v
	}
	return userMap, nil
}

// GetSetting returns a single global setting value or default.
func (s *Store) GetSetting(ctx context.Context, key string) string {
	var v string
	err := s.readDB().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == nil {
		return v
	}
	return defaultSettingsMap()[key]
}

// GetUserSetting returns a single user-scoped setting value from user_settings or its default.
func (s *Store) GetUserSetting(ctx context.Context, userID int64, key string) string {
	var v string
	err := s.readDB().QueryRowContext(ctx, `SELECT value FROM user_settings WHERE user_id = ? AND key = ?`, userID, key).Scan(&v)
	if err == nil {
		return v
	}
	if !errors.Is(err, sql.ErrNoRows) {
		applog.L("db").Warn("failed to load user setting, falling back to default", "user_id", userID, "key", key, "error", applog.RedactError(err))
	}
	return userSettingDefaults()[key]
}

// SetInternalSetting persists an internal/admin-only global key without exposing it via public settings APIs.
func (s *Store) SetInternalSetting(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO settings(key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
		key, value,
	)
	return err
}

// SetInternalSettings persists multiple internal/admin-only keys atomically within one transaction.
func (s *Store) SetInternalSettings(ctx context.Context, updates map[string]string) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO settings(key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
	)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, v := range updates {
		if _, err := stmt.ExecContext(ctx, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateSettingsForUser persists user keys to user_settings and global keys (admin only) to settings.
func (s *Store) UpdateSettingsForUser(ctx context.Context, userID int64, isAdmin bool, updates map[string]string) error {
	for k, v := range updates {
		if IsGlobalSettingKey(k) && !isAdmin {
			return ErrForbiddenSetting
		}
		if k == "default_read_mode" && !IsValidDefaultReadMode(v) {
			return fmt.Errorf("%w: invalid default_read_mode %q", ErrInvalidSetting, v)
		}
		if k == "theme" && !isValidTheme(v) {
			return fmt.Errorf("%w: invalid theme %q", ErrInvalidSetting, v)
		}
		if k == "theme_mode" && !isValidThemeMode(v) {
			return fmt.Errorf("%w: invalid theme_mode %q", ErrInvalidSetting, v)
		}
		if k == "light_theme" && !isValidLightTheme(v) {
			return fmt.Errorf("%w: invalid light_theme %q", ErrInvalidSetting, v)
		}
		if k == "dark_theme" && !isValidDarkTheme(v) {
			return fmt.Errorf("%w: invalid dark_theme %q", ErrInvalidSetting, v)
		}
		if k == "font_family" && !isValidFontFamily(v) {
			return fmt.Errorf("%w: invalid font_family %q", ErrInvalidSetting, v)
		}
		if k == "line_height" {
			lh, err := strconv.ParseFloat(v, 64)
			if err != nil || math.IsNaN(lh) || math.IsInf(lh, 0) || lh < 1.3 || lh > 2.4 {
				return fmt.Errorf("%w: invalid line_height %q", ErrInvalidSetting, v)
			}
		}
		if k == "content_width" {
			cw, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || (cw != 0 && (cw < 560 || cw > 1200)) {
				return fmt.Errorf("%w: invalid content_width %q", ErrInvalidSetting, v)
			}
		}
		if k == "start_page" && !isValidStartPage(v) {
			return fmt.Errorf("%w: invalid start_page %q", ErrInvalidSetting, v)
		}
		if k == "retention_days" || k == "unread_retention_days" || k == "max_user_retention_days" {
			days, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || days < 0 || (days > 0 && days < 3) || days > 3650 {
				return fmt.Errorf("%w: %s 须为 0（不清理/不限）或 3~3650 之间的天数", ErrInvalidSetting, k)
			}
		}
		if k == "backup_hour" {
			h, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || h < 0 || h > 23 {
				return fmt.Errorf("%w: backup_hour 须为 0~23 之间的整数", ErrInvalidSetting)
			}
		}
		if k == "backup_keep_count" {
			cnt, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || cnt < 1 || cnt > 100 {
				return fmt.Errorf("%w: backup_keep_count 须为 1~100 之间的整数", ErrInvalidSetting)
			}
		}
		if k == "user_retention_days" || k == "user_unread_retention_days" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				days, err := strconv.Atoi(trimmed)
				if err != nil || days < 0 || (days > 0 && days < 3) || days > 3650 {
					return fmt.Errorf("%w: %s 须留空（跟随全局）、0（不清理）或 3~3650 之间的天数", ErrInvalidSetting, k)
				}
				maxCapStr, hasPendingCap := updates["max_user_retention_days"]
				if !hasPendingCap {
					maxCapStr = s.GetSetting(ctx, "max_user_retention_days")
				}
				if maxCap, cErr := strconv.Atoi(strings.TrimSpace(maxCapStr)); cErr == nil && maxCap > 0 {
					if days == 0 || days > maxCap {
						return fmt.Errorf("%w: 管理员限制个人保留天数上限为 %d 天，不能设为 0 或超过上限", ErrInvalidSetting, maxCap)
					}
				}
			}
		}
		if (k == "archive_all_media" || k == "archive_media_on_save" || k == "show_reading_progress" || k == "eink_mode" || k == "webdav_enabled" || k == "annotation_margin_notes" || k == "annotations_panel_pinned" || k == "show_failed_feed_badge" || k == "reader_toc_enabled" || k == "hide_toolbar_on_scroll" || k == "mcp_write_enabled" || k == "embedding_enabled" || k == "list_infinite_scroll" || k == "onboarding_dismissed" || k == "cross_feed_dedup_enabled") && v != "true" && v != "false" {
			return fmt.Errorf("%w: invalid boolean setting %s=%q", ErrInvalidSetting, k, v)
		}
		if k == "reader_side_panel_tab" && v != "" && v != "toc" && v != "annotations" {
			return fmt.Errorf("%w: invalid reader_side_panel_tab %q", ErrInvalidSetting, v)
		}
		if k == "reader_paper_theme" && v != "" && !isValidLightTheme(v) && !isValidDarkTheme(v) {
			return fmt.Errorf("%w: invalid reader_paper_theme %q", ErrInvalidSetting, v)
		}
		if k == "reader_toolbar_pins" && v != "" {
			if len(v) > 256 {
				return fmt.Errorf("%w: reader_toolbar_pins too large", ErrInvalidSetting)
			}
			var pins []string
			if err := json.Unmarshal([]byte(v), &pins); err != nil || pins == nil {
				return fmt.Errorf("%w: invalid reader_toolbar_pins JSON", ErrInvalidSetting)
			}
			if len(pins) > 3 {
				return fmt.Errorf("%w: reader_toolbar_pins allows at most 3 items", ErrInvalidSetting)
			}
			seenPins := make(map[string]struct{}, len(pins))
			for _, pin := range pins {
				switch pin {
				case "archive_media", "siyuan", "share", "tts", "fullscreen":
				default:
					return fmt.Errorf("%w: invalid reader_toolbar_pins item %q", ErrInvalidSetting, pin)
				}
				if _, dup := seenPins[pin]; dup {
					return fmt.Errorf("%w: duplicate reader_toolbar_pins item %q", ErrInvalidSetting, pin)
				}
				seenPins[pin] = struct{}{}
			}
		}
		if k == "annotation_mark_style" && v != "underline" && v != "highlight" && v != "wavy" {
			return fmt.Errorf("%w: invalid annotation_mark_style %q", ErrInvalidSetting, v)
		}
		if k == "annotation_display_mode" && v != "popup" && v != "sidebar" {
			return fmt.Errorf("%w: invalid annotation_display_mode %q", ErrInvalidSetting, v)
		}
		if k == "annotations_panel_width" {
			pw, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || pw < 260 || pw > 480 {
				return fmt.Errorf("%w: invalid annotations_panel_width %q", ErrInvalidSetting, v)
			}
		}
		if k == "collapsed_folder_ids" {
			if len(v) > 4096 {
				return fmt.Errorf("%w: collapsed_folder_ids too large", ErrInvalidSetting)
			}
			var ids []int64
			if err := json.Unmarshal([]byte(v), &ids); err != nil || ids == nil {
				return fmt.Errorf("%w: invalid collapsed_folder_ids JSON", ErrInvalidSetting)
			}
			for _, id := range ids {
				if id <= 0 {
					return fmt.Errorf("%w: invalid folder id in collapsed_folder_ids", ErrInvalidSetting)
				}
			}
		}
		if k == "last_workspace_state" {
			if len(v) > 2048 {
				return fmt.Errorf("%w: last_workspace_state too large", ErrInvalidSetting)
			}
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				if trimmed == "null" {
					return fmt.Errorf("%w: invalid last_workspace_state JSON", ErrInvalidSetting)
				}
				var ws struct {
					Scope       string   `json:"scope"`
					TargetID    int64    `json:"target_id"`
					EntryID     int64    `json:"entry_id"`
					UpdatedAt   int64    `json:"updated_at"`
					ScrollRatio *float64 `json:"scroll_ratio,omitempty"`
					ReadMode    string   `json:"read_mode,omitempty"`
					DeviceID    string   `json:"device_id,omitempty"`
					DeviceLabel string   `json:"device_label,omitempty"`
					EntryTitle  string   `json:"entry_title,omitempty"`
				}
				if err := json.Unmarshal([]byte(trimmed), &ws); err != nil {
					return fmt.Errorf("%w: invalid last_workspace_state JSON", ErrInvalidSetting)
				}
				if ws.TargetID < 0 || ws.EntryID < 0 || ws.UpdatedAt < 0 {
					return fmt.Errorf("%w: negative id or timestamp in last_workspace_state", ErrInvalidSetting)
				}
				if ws.ScrollRatio != nil && (math.IsNaN(*ws.ScrollRatio) || math.IsInf(*ws.ScrollRatio, 0) || *ws.ScrollRatio < 0 || *ws.ScrollRatio > 1) {
					return fmt.Errorf("%w: invalid scroll_ratio in last_workspace_state", ErrInvalidSetting)
				}
				switch ws.ReadMode {
				case "", "feed", "fulltext", "embed":
				default:
					return fmt.Errorf("%w: invalid read_mode in last_workspace_state", ErrInvalidSetting)
				}
				if utf8.RuneCountInString(ws.DeviceID) > 64 || hasASCIIControlChars(ws.DeviceID) {
					return fmt.Errorf("%w: invalid device_id in last_workspace_state", ErrInvalidSetting)
				}
				if utf8.RuneCountInString(ws.DeviceLabel) > 64 || hasASCIIControlChars(ws.DeviceLabel) {
					return fmt.Errorf("%w: invalid device_label in last_workspace_state", ErrInvalidSetting)
				}
				if utf8.RuneCountInString(ws.EntryTitle) > 240 || hasASCIIControlChars(ws.EntryTitle) {
					return fmt.Errorf("%w: invalid entry_title in last_workspace_state", ErrInvalidSetting)
				}
				switch ws.Scope {
				case "", "all", "today", "history", "pinned", "archived", "read_later", "feed", "folder", "tag", "annotations":
				default:
					return fmt.Errorf("%w: invalid last_workspace_state scope %q", ErrInvalidSetting, ws.Scope)
				}
			}
		}
		if k == "webdav_url" {
			trimmed := strings.TrimSpace(v)
			if len(trimmed) > 512 || strings.ContainsAny(trimmed, "\r\n\x00") {
				return fmt.Errorf("%w: invalid webdav_url", ErrInvalidSetting)
			}
			if trimmed != "" {
				u, uErr := url.Parse(trimmed)
				scheme := ""
				if u != nil {
					scheme = strings.ToLower(u.Scheme)
				}
				if uErr != nil || (scheme != "http" && scheme != "https") || u.Host == "" {
					return fmt.Errorf("%w: webdav_url 须为合法的 http:// 或 https:// 地址", ErrInvalidSetting)
				}
			}
		}
		if k == "webdav_username" {
			if len(v) > 256 || strings.ContainsAny(v, "\r\n\x00") {
				return fmt.Errorf("%w: invalid webdav_username", ErrInvalidSetting)
			}
		}
		if k == "webdav_path" {
			trimmed := strings.TrimSpace(v)
			if len(trimmed) > 256 || strings.ContainsAny(trimmed, "\r\n\x00\\") {
				return fmt.Errorf("%w: invalid webdav_path", ErrInvalidSetting)
			}
			for _, seg := range strings.Split(trimmed, "/") {
				if seg == ".." {
					return fmt.Errorf("%w: webdav_path 不能包含 ..", ErrInvalidSetting)
				}
			}
		}
		if k == "proxy_url" {
			if _, pErr := httputil.NormalizeProxyURL(v); pErr != nil {
				return fmt.Errorf("%w: invalid proxy_url: %v", ErrInvalidSetting, pErr)
			}
		}
		if k == "webdav_mode" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "profile" && trimmed != "full" && trimmed != "db" {
				return fmt.Errorf("%w: webdav_mode 须为 profile、full 或 db", ErrInvalidSetting)
			}
			if trimmed == "db" && !isAdmin {
				return fmt.Errorf("%w: 仅管理员可开启整库 SQLite 快照备份", ErrForbiddenSetting)
			}
		}
		if k == "webdav_asset_scope" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "protected" && trimmed != "none" && trimmed != "all" {
				return fmt.Errorf("%w: webdav_asset_scope 须为 protected、none 或 all", ErrInvalidSetting)
			}
		}
		if k == "webdav_keep_count" {
			cnt, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || cnt < 1 || cnt > 100 {
				return fmt.Errorf("%w: webdav_keep_count 须为 1~100 之间的整数", ErrInvalidSetting)
			}
		}
		if k == "view_feed_overrides" {
			var obj map[string]json.RawMessage
			if err := json.Unmarshal([]byte(v), &obj); err != nil || obj == nil {
				return fmt.Errorf("%w: invalid view_feed_overrides JSON", ErrInvalidSetting)
			}
		}
		if k == "view_feed_overrides_patch" {
			if len(v) > 65536 {
				return fmt.Errorf("%w: view_feed_overrides_patch too large", ErrInvalidSetting)
			}
			var obj map[string]json.RawMessage
			if err := json.Unmarshal([]byte(v), &obj); err != nil || obj == nil {
				return fmt.Errorf("%w: invalid view_feed_overrides_patch JSON", ErrInvalidSetting)
			}
		}
		if k == "renderer_url" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				if strings.ContainsAny(trimmed, "\r\n\x00") {
					return fmt.Errorf("%w: invalid renderer_url", ErrInvalidSetting)
				}
				u, uErr := url.Parse(trimmed)
				scheme := ""
				if u != nil {
					scheme = strings.ToLower(u.Scheme)
				}
				if uErr != nil || (scheme != "http" && scheme != "https") || u.Host == "" {
					return fmt.Errorf("%w: renderer_url 须为合法的 http:// 或 https:// 地址", ErrInvalidSetting)
				}
			}
		}
		if k == "renderer_token" {
			if len(v) > 512 || strings.ContainsAny(v, "\r\n\x00") {
				return fmt.Errorf("%w: invalid renderer_token", ErrInvalidSetting)
			}
		}
		if k == "embedding_base_url" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				if len(trimmed) > 512 || strings.ContainsAny(trimmed, "\r\n\x00") {
					return fmt.Errorf("%w: invalid embedding_base_url", ErrInvalidSetting)
				}
				u, uErr := url.Parse(trimmed)
				scheme := ""
				if u != nil {
					scheme = strings.ToLower(u.Scheme)
				}
				if uErr != nil || (scheme != "http" && scheme != "https") || u.Host == "" {
					return fmt.Errorf("%w: embedding_base_url 须为合法的 http:// 或 https:// 地址", ErrInvalidSetting)
				}
			}
		}
		if k == "embedding_model" {
			trimmed := strings.TrimSpace(v)
			if len(trimmed) > 128 || strings.ContainsAny(trimmed, "\r\n\x00") {
				return fmt.Errorf("%w: invalid embedding_model", ErrInvalidSetting)
			}
		}
		if k == "embedding_api_key" {
			if len(v) > 512 || strings.ContainsAny(v, "\r\n\x00") {
				return fmt.Errorf("%w: invalid embedding_api_key", ErrInvalidSetting)
			}
		}
		if k == "embedding_dimensions" {
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				d, dErr := strconv.Atoi(trimmed)
				if dErr != nil || d < 0 || d > 4096 {
					return fmt.Errorf("%w: embedding_dimensions 须为 0~4096 之间的整数", ErrInvalidSetting)
				}
			}
		}
		if k == "initial_fetch_max_entries" {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 || n > 1000 {
				return fmt.Errorf("%w: initial_fetch_max_entries 须为 0~1000 之间的整数", ErrInvalidSetting)
			}
		}
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	userStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO user_settings(user_id, key, value, updated_at) VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return err
	}
	defer userStmt.Close()

	globalStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO settings(key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return err
	}
	defer globalStmt.Close()

	effectiveUpdates := make(map[string]string, len(updates)+2)
	for k, v := range updates {
		switch k {
		case "view_feed_overrides_patch":
			continue
		case "proxy_url":
			normProxy, _ := httputil.NormalizeProxyURL(v)
			effectiveUpdates[k] = normProxy
		case "user_retention_days", "user_unread_retention_days", "retention_days", "unread_retention_days", "max_user_retention_days", "backup_hour", "backup_keep_count", "webdav_keep_count", "webdav_url", "webdav_path", "webdav_mode", "webdav_asset_scope", "content_width", "annotations_panel_width", "initial_fetch_max_entries":
			effectiveUpdates[k] = strings.TrimSpace(v)
		default:
			effectiveUpdates[k] = v
		}
	}
	if patchRaw, hasPatch := updates["view_feed_overrides_patch"]; hasPatch {
		var patchObj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(patchRaw), &patchObj); err == nil {
			baseRaw := effectiveUpdates["view_feed_overrides"]
			if _, hasDirect := effectiveUpdates["view_feed_overrides"]; !hasDirect {
				if qErr := tx.QueryRowContext(ctx, `SELECT value FROM user_settings WHERE user_id = ? AND key = 'view_feed_overrides'`, userID).Scan(&baseRaw); qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
					return qErr
				}
			}
			merged := make(map[string]json.RawMessage)
			if strings.TrimSpace(baseRaw) != "" {
				_ = json.Unmarshal([]byte(baseRaw), &merged)
			}
			for key, rawVal := range patchObj {
				trimmedVal := strings.TrimSpace(string(rawVal))
				if trimmedVal == "" || trimmedVal == "null" {
					delete(merged, key)
				} else {
					merged[key] = rawVal
				}
			}
			mergedBytes, err := json.Marshal(merged)
			if err != nil {
				return err
			}
			effectiveUpdates["view_feed_overrides"] = string(mergedBytes)
		}
	}
	if legacyTheme, hasLegacy := updates["theme"]; hasLegacy {
		if _, hasMode := updates["theme_mode"]; !hasMode {
			switch legacyTheme {
			case "dark":
				effectiveUpdates["theme_mode"] = "dark"
			case "light":
				effectiveUpdates["theme_mode"] = "light"
			case "sepia":
				effectiveUpdates["theme_mode"] = "light"
				if _, hasLightTheme := updates["light_theme"]; !hasLightTheme {
					effectiveUpdates["light_theme"] = "warm-sand"
				}
			case "auto":
				effectiveUpdates["theme_mode"] = "auto"
			}
		}
	} else if mode, hasMode := updates["theme_mode"]; hasMode {
		switch mode {
		case "dark":
			effectiveUpdates["theme"] = "dark"
		case "auto":
			effectiveUpdates["theme"] = "auto"
		case "light":
			lightTheme, ok := updates["light_theme"]
			if !ok {
				_ = tx.QueryRowContext(ctx, `SELECT value FROM user_settings WHERE user_id = ? AND key = 'light_theme'`, userID).Scan(&lightTheme)
			}
			if lightTheme == "warm-sand" {
				effectiveUpdates["theme"] = "sepia"
			} else {
				effectiveUpdates["theme"] = "light"
			}
		}
	}
	// Keep annotation_display_mode and legacy annotation_margin_notes mirrored across clients (Web/Desktop/HarmonyOS).
	if displayMode, hasDisplayMode := updates["annotation_display_mode"]; hasDisplayMode {
		if _, hasMargin := updates["annotation_margin_notes"]; !hasMargin {
			if displayMode == "sidebar" {
				effectiveUpdates["annotation_margin_notes"] = "true"
			} else {
				effectiveUpdates["annotation_margin_notes"] = "false"
			}
		}
	} else if marginNotes, hasMargin := updates["annotation_margin_notes"]; hasMargin {
		if marginNotes == "true" {
			effectiveUpdates["annotation_display_mode"] = "sidebar"
		} else {
			effectiveUpdates["annotation_display_mode"] = "popup"
		}
	}

	updatedUserSetting := false
	for k, v := range effectiveUpdates {
		if IsUserSettingKey(k) {
			if _, err := userStmt.ExecContext(ctx, userID, k, v); err != nil {
				return err
			}
			updatedUserSetting = true
		} else if IsGlobalSettingKey(k) && isAdmin {
			if _, err := globalStmt.ExecContext(ctx, k, v); err != nil {
				return err
			}
		}
	}
	if updatedUserSetting && userID > 0 {
		seq, err := NextSyncSeqTx(ctx, tx, 1)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_secrets(user_id, key, value, updated_at)
			VALUES (?, ?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(user_id, key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
		`, userID, SecretSettingsSyncSeq, strconv.FormatInt(seq, 10)); err != nil {
			return err
		}
	}
	return tx.Commit()
}
