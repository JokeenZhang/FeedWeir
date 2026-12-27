package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"math/big"
	"net/url"
	"strings"

	"github.com/feedweir/feedweir/internal/applog"
)

const (
	shareCodeAlphabet   = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	shareCodeLen        = 8
	maxShareLinksPerUsr = 2000
	maxDedupURLBytes    = 8192
)

// ShareLink stores a non-enumerable short locator code without duplicating article content.
type ShareLink struct {
	Code          string
	CreatorUserID int64
	LocType       string
	SourceEntryID int64
	SourceFeedID  int64
	ArticleURL    string
	FeedURL       string
	Title         string
	Pos           int
	Quote         string
}

// ShareLinkInput contains validated fields for creating or reusing a short share link.
type ShareLinkInput struct {
	CreatorUserID int64
	LocType       string
	SourceEntryID int64
	SourceFeedID  int64
	ArticleURL    string
	FeedURL       string
	Title         string
	Pos           int
	Quote         string
}

func isValidShareCode(code string) bool {
	if len(code) < 6 || len(code) > 16 {
		return false
	}
	for i := 0; i < len(code); i++ {
		ch := code[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z')) {
			return false
		}
	}
	return true
}

func generateShareCode() (string, error) {
	maxIdx := big.NewInt(int64(len(shareCodeAlphabet)))
	out := make([]byte, shareCodeLen)
	for i := 0; i < shareCodeLen; i++ {
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", err
		}
		out[i] = shareCodeAlphabet[n.Int64()]
	}
	return string(out), nil
}

func stripDefaultPort(scheme, host string) string {
	lowerHost := strings.ToLower(strings.TrimSpace(host))
	if scheme == "http" && strings.HasSuffix(lowerHost, ":80") {
		return strings.TrimSuffix(lowerHost, ":80")
	}
	if scheme == "https" && strings.HasSuffix(lowerHost, ":443") {
		return strings.TrimSuffix(lowerHost, ":443")
	}
	return lowerHost
}

func escapeSQLLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// CanonicalEntryMatchKey normalizes an article URL into a scheme-agnostic host+path prefix
// and canonical comparison key (strips tracking query params, default ports, fragments, and trailing slashes).
func CanonicalEntryMatchKey(rawURL string) (hostPath string, matchKey string, ok bool) {
	cleaned, err := NormalizeClipURL(rawURL)
	if err != nil {
		return "", "", false
	}
	u, err := url.Parse(cleaned)
	if err != nil {
		return "", "", false
	}
	scheme := strings.ToLower(u.Scheme)
	host := stripDefaultPort(scheme, u.Host)
	path := strings.TrimRight(u.EscapedPath(), "/")
	hostPath = host + path

	var b strings.Builder
	b.WriteString(hostPath)
	if u.RawQuery != "" {
		b.WriteByte('?')
		b.WriteString(u.RawQuery)
	}
	return hostPath, b.String(), true
}

// CanonicalEntryDedupHash returns a lowercase SHA-256 hex digest of a strictly normalized article URL
// for cross-feed deduplication. Bare homepages, SPA hash-only routes, invalid URLs, and URLs over
// maxDedupURLBytes return "" to avoid false-positive collisions or oversized allocations.
// Leading "www." is intentionally preserved (D1=A) to match FindEntryByURLForUser semantics.
func CanonicalEntryDedupHash(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || len(trimmed) > maxDedupURLBytes {
		return ""
	}
	cleaned, err := NormalizeClipURL(trimmed)
	if err != nil {
		return ""
	}
	u, err := url.Parse(cleaned)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := stripDefaultPort(scheme, u.Host)
	path := strings.TrimRight(u.EscapedPath(), "/")
	encodedQuery := ""
	if u.RawQuery != "" {
		// Always re-encode non-empty queries so single-param "%20" and "+" normalize identically.
		encodedQuery = u.Query().Encode()
	}
	if path == "" && encodedQuery == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(host) + len(path) + len(encodedQuery) + 1)
	b.WriteString(host)
	b.WriteString(path)
	if encodedQuery != "" {
		b.WriteByte('?')
		b.WriteString(encodedQuery)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func toggleTrailingSlash(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if u.Path == "" || u.Path == "/" {
		return raw
	}
	if strings.HasSuffix(u.Path, "/") {
		u.Path = strings.TrimRight(u.Path, "/")
	} else {
		u.Path += "/"
	}
	return u.String()
}

// FindEntryByURLForUser locates an article owned strictly by userID using exact URL/GUID
// lookup first, then canonical host+path+query matching to absorb tracking params and scheme diffs.
func (s *Store) FindEntryByURLForUser(ctx context.Context, userID int64, rawURL string) (*Entry, error) {
	normURL, err := NormalizeClipURL(rawURL)
	if err != nil {
		return nil, err
	}
	hostPath, targetKey, ok := CanonicalEntryMatchKey(normURL)
	if !ok {
		return nil, ErrInvalidClipURL
	}

	rawTrimmed := strings.TrimSpace(rawURL)
	altSlash := toggleTrailingSlash(normURL)

	var matchedID int64
	err = s.readDB().QueryRowContext(ctx, `
		SELECT id FROM entries
		WHERE user_id = ?
		  AND (url IN (?, ?, ?) OR guid = ?)
		ORDER BY published_at DESC, id DESC
		LIMIT 1
	`, userID, rawTrimmed, normURL, altSlash, rawTrimmed).Scan(&matchedID)
	if err == nil && matchedID > 0 {
		return s.GetEntryForUser(ctx, userID, matchedID)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	likePattern := "%" + escapeSQLLike(hostPath) + "%"
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id, url FROM entries
		WHERE user_id = ?
		  AND url LIKE ? ESCAPE '\'
		ORDER BY published_at DESC, id DESC
		LIMIT 50
	`, userID, likePattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var candidateURL string
		if scanErr := rows.Scan(&id, &candidateURL); scanErr != nil {
			continue
		}
		_, candKey, candOK := CanonicalEntryMatchKey(candidateURL)
		if candOK && candKey == targetKey {
			rows.Close()
			return s.GetEntryForUser(ctx, userID, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}

// FindFeedByURLForUser locates an active (non-unsubscribed, non-virtual) feed owned strictly by userID
// by comparing canonical feed_url first, then scheme-agnostic feed_url, and finally canonical site_url.
func (s *Store) FindFeedByURLForUser(ctx context.Context, userID int64, rawFeedURL string) (int64, error) {
	targetKey := CanonicalFeedURLKey(rawFeedURL)
	if targetKey == "" || IsVirtualFeedURL(targetKey) {
		return 0, nil
	}
	_, targetAgnostic, hasAgnostic := CanonicalEntryMatchKey(rawFeedURL)

	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id, feed_url, site_url FROM feeds
		WHERE user_id = ? AND unsubscribed_at IS NULL AND `+ExcludeVirtualFeedSQL+`
		ORDER BY id ASC
	`, userID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var agnosticMatchID, siteMatchID int64
	for rows.Next() {
		var id int64
		var feedURL, siteURL string
		if scanErr := rows.Scan(&id, &feedURL, &siteURL); scanErr != nil {
			continue
		}
		if CanonicalFeedURLKey(feedURL) == targetKey {
			return id, nil
		}
		if agnosticMatchID == 0 && hasAgnostic {
			if _, candAgnostic, ok := CanonicalEntryMatchKey(feedURL); ok && candAgnostic == targetAgnostic {
				agnosticMatchID = id
			}
		}
		if siteMatchID == 0 && siteURL != "" && CanonicalFeedURLKey(siteURL) == targetKey {
			siteMatchID = id
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if agnosticMatchID > 0 {
		return agnosticMatchID, nil
	}
	return siteMatchID, nil
}

// CreateOrGetShareLinkForUser reuses an identical short link created by the same user
// or inserts a new random base62 code while enforcing a soft per-user cap.
func (s *Store) CreateOrGetShareLinkForUser(ctx context.Context, in ShareLinkInput) (*ShareLink, error) {
	var existingCode string
	err := s.DB.QueryRowContext(ctx, `
		SELECT code FROM share_links
		WHERE creator_user_id = ?
		  AND loc_type = ?
		  AND source_entry_id = ?
		  AND source_feed_id = ?
		  AND pos = ?
		  AND quote = ?
		LIMIT 1
	`, in.CreatorUserID, in.LocType, in.SourceEntryID, in.SourceFeedID, in.Pos, in.Quote).Scan(&existingCode)
	if err == nil && existingCode != "" {
		return &ShareLink{
			Code:          existingCode,
			CreatorUserID: in.CreatorUserID,
			LocType:       in.LocType,
			SourceEntryID: in.SourceEntryID,
			SourceFeedID:  in.SourceFeedID,
			ArticleURL:    in.ArticleURL,
			FeedURL:       in.FeedURL,
			Title:         in.Title,
			Pos:           in.Pos,
			Quote:         in.Quote,
		}, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	var code string
	for attempt := 0; attempt < 5; attempt++ {
		cand, genErr := generateShareCode()
		if genErr != nil {
			return nil, genErr
		}
		_, insErr := s.DB.ExecContext(ctx, `
			INSERT INTO share_links(
				code, creator_user_id, loc_type, source_entry_id, source_feed_id,
				article_url, feed_url, title, pos, quote
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, cand, in.CreatorUserID, in.LocType, in.SourceEntryID, in.SourceFeedID,
			in.ArticleURL, in.FeedURL, in.Title, in.Pos, in.Quote)
		if insErr == nil {
			code = cand
			break
		}
		if !strings.Contains(strings.ToLower(insErr.Error()), "unique") {
			return nil, insErr
		}
	}
	if code == "" {
		return nil, errors.New("failed to allocate unique share code")
	}

	// Keep the share_links table bounded per user by pruning oldest entries past the cap.
	if _, pruneErr := s.DB.ExecContext(ctx, `
		DELETE FROM share_links
		WHERE creator_user_id = ?
		  AND code NOT IN (
			SELECT code FROM share_links
			WHERE creator_user_id = ?
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		  )
	`, in.CreatorUserID, in.CreatorUserID, maxShareLinksPerUsr); pruneErr != nil {
		applog.L("db").Warn("prune share_links failed", "user_id", in.CreatorUserID, "error", applog.RedactError(pruneErr))
	}

	return &ShareLink{
		Code:          code,
		CreatorUserID: in.CreatorUserID,
		LocType:       in.LocType,
		SourceEntryID: in.SourceEntryID,
		SourceFeedID:  in.SourceFeedID,
		ArticleURL:    in.ArticleURL,
		FeedURL:       in.FeedURL,
		Title:         in.Title,
		Pos:           in.Pos,
		Quote:         in.Quote,
	}, nil
}

// GetShareLinkByCode fetches a short share link by its base62 code, returning nil if invalid or missing.
func (s *Store) GetShareLinkByCode(ctx context.Context, rawCode string) (*ShareLink, error) {
	code := strings.TrimSpace(rawCode)
	if !isValidShareCode(code) {
		return nil, nil
	}
	var link ShareLink
	err := s.readDB().QueryRowContext(ctx, `
		SELECT code, creator_user_id, loc_type, source_entry_id, source_feed_id,
		       article_url, feed_url, title, pos, quote
		FROM share_links
		WHERE code = ?
		LIMIT 1
	`, code).Scan(
		&link.Code,
		&link.CreatorUserID,
		&link.LocType,
		&link.SourceEntryID,
		&link.SourceFeedID,
		&link.ArticleURL,
		&link.FeedURL,
		&link.Title,
		&link.Pos,
		&link.Quote,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &link, nil
}
