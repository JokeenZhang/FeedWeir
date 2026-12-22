package db

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
)

const (
	// ClipperFeedURL identifies each user's virtual feed storing single-page web clips.
	ClipperFeedURL = "feedweir://clipper"
	// ClipperFeedTitle is the default display name of the virtual web clipper feed.
	ClipperFeedTitle = "网页剪藏"
	// ExcludeVirtualFeedSQL excludes internal virtual feeds (feedweir://) from RSS queries and stats.
	ExcludeVirtualFeedSQL = "feed_url NOT LIKE 'feedweir://%'"
	// ExcludeVirtualFeedAliasSQL is the table-alias variant (f) of ExcludeVirtualFeedSQL.
	ExcludeVirtualFeedAliasSQL = "f.feed_url NOT LIKE 'feedweir://%'"
)

// ErrInvalidClipURL indicates a clip URL failed basic HTTP(S) validation.
var ErrInvalidClipURL = errors.New("invalid clip URL")

var trackingQueryParams = map[string]bool{
	"fbclid":         true,
	"gclid":          true,
	"spm":            true,
	"isappinstalled": true,
	"share_source":   true,
	"igshid":         true,
	"mc_cid":         true,
	"mc_eid":         true,
	"ref_src":        true,
	"ref_url":        true,
	"si":             true,
}

// IsVirtualFeedURL reports whether raw points to an internal virtual feed rather than an HTTP RSS source.
func IsVirtualFeedURL(raw string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "feedweir://")
}

// NormalizeClipURL validates an HTTP(S) article URL, strips fragments and common tracking query parameters,
// and returns a canonical string suitable for deduplication.
func NormalizeClipURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") {
		return "", ErrInvalidClipURL
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", ErrInvalidClipURL
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", ErrInvalidClipURL
	}
	if strings.TrimSpace(u.Host) == "" {
		return "", ErrInvalidClipURL
	}
	// Reject embedded credentials so userinfo is never persisted in entry URL, GUID, or fallback title.
	if u.User != nil {
		return "", ErrInvalidClipURL
	}
	u.Scheme = scheme
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""

	if u.RawQuery != "" {
		q := u.Query()
		changed := false
		for key := range q {
			lowerKey := strings.ToLower(key)
			if strings.HasPrefix(lowerKey, "utm_") || trackingQueryParams[lowerKey] {
				delete(q, key)
				changed = true
			}
		}
		if changed || strings.Contains(u.RawQuery, "&") {
			// url.Values.Encode() sorts keys deterministically for canonical deduplication.
			u.RawQuery = q.Encode()
		}
	}
	return u.String(), nil
}

// EnsureClipperFeed returns the user's virtual web clipper feed ID, creating or restoring it if needed.
func (s *Store) EnsureClipperFeed(ctx context.Context, userID int64) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	// Use INSERT OR IGNORE before SELECT so concurrent first clips never fail on UNIQUE(user_id, feed_url).
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO feeds(
			user_id, title, feed_url, site_url, description, default_view, refresh_interval_min
		) VALUES (?, ?, ?, '', '单篇网页剪藏归档', 'fulltext', 0)
	`, userID, ClipperFeedTitle, ClipperFeedURL); err != nil {
		return 0, err
	}

	var feedID int64
	var unsubAt sql.NullTime
	if err := tx.QueryRowContext(ctx, `
		SELECT id, unsubscribed_at FROM feeds WHERE user_id = ? AND feed_url = ?
	`, userID, ClipperFeedURL).Scan(&feedID, &unsubAt); err != nil {
		return 0, err
	}
	if unsubAt.Valid {
		if _, err := tx.ExecContext(ctx, `
			UPDATE feeds
			SET unsubscribed_at = NULL, updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND user_id = ?
		`, feedID, userID); err != nil {
			return 0, err
		}
		canon := CanonicalFeedURLKey(ClipperFeedURL)
		if canon != "" {
			if _, err := tx.ExecContext(ctx, `
				DELETE FROM unsubscribed_feed_history WHERE user_id = ? AND canonical_url = ?
			`, userID, canon); err != nil {
				return 0, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return feedID, nil
}

// AttachTagsTx finds or creates each tag name for userID and attaches it to entryID within tx.
// It returns true if at least one new entry_tags link was created.
func AttachTagsTx(ctx context.Context, tx *sql.Tx, userID, entryID int64, tagNames []string) (bool, error) {
	attached := false
	for _, name := range tagNames {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO tags(user_id, name, color) VALUES (?, ?, '#0d9488')
		`, userID, name); err != nil {
			return false, err
		}
		var tagID int64
		if err := tx.QueryRowContext(ctx, `
			SELECT id FROM tags WHERE user_id = ? AND name = ?
		`, userID, name).Scan(&tagID); err != nil {
			return false, err
		}
		res, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)
		`, entryID, tagID)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			attached = true
		}
	}
	return attached, nil
}
