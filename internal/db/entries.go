package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/readability"
)

// Tag represents a user-defined article label.
type Tag struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Name      string    `json:"name"`
	Color     string    `json:"color"`
	Count     int       `json:"count"`
	CreatedAt time.Time `json:"created_at"`
}

// Entry represents a feed article.
type Entry struct {
	ID              int64      `json:"id"`
	PublicID        string     `json:"public_id,omitempty"`
	UserID          int64      `json:"user_id"`
	FeedID          int64      `json:"feed_id"`
	FeedTitle       string     `json:"feed_title"`
	FeedIconURL     string     `json:"feed_icon_url"`
	FeedSiteURL     string     `json:"feed_site_url"`
	GUID            string     `json:"guid"`
	Title           string     `json:"title"`
	URL             string     `json:"url"`
	Author          string     `json:"author"`
	Summary         string     `json:"summary"`
	ContentHTML     string     `json:"content_html"`
	FulltextHTML    string     `json:"fulltext_html"`
	HasFulltext     bool       `json:"has_fulltext"`
	ThumbnailURL    string     `json:"thumbnail_url"`
	EnclosureURL    string     `json:"enclosure_url"`
	EnclosureType   string     `json:"enclosure_type"`
	EnclosureLength int64      `json:"enclosure_length"`
	PublishedAt     time.Time  `json:"published_at"`
	IsRead          bool       `json:"is_read"`
	IsReadLater     bool       `json:"is_read_later"`
	IsMediaArchived bool       `json:"is_media_archived"`
	IsMediaPinned   bool       `json:"is_media_pinned"`
	IsArchived      bool       `json:"is_archived,omitempty"`
	ArchivedAt      *time.Time `json:"archived_at,omitempty"`
	SyncSeq         int64      `json:"sync_seq"`
	UpdatedAt       time.Time  `json:"updated_at"`
	CreatedAt       time.Time  `json:"created_at"`
	Tags            []Tag      `json:"tags"`
	MatchSnippet    string     `json:"match_snippet,omitempty"`
}

// EntryFilter specifies query filters for listing entries.
type EntryFilter struct {
	UserID int64
	// Valid values: "all", "today", "history", "pinned", "archived", "read_later", "tag", "folder", "feed".
	Scope           string
	TargetID        int64
	OnlyUnread      bool
	IncludeArchived bool
	ArchivedOnly    bool
	SortAsc         bool
	OmitContent     bool
	Since           *time.Time
	Query           string
	Limit           int
	Offset          int
}

// ListEntries returns entries matching the filter along with total count.
func (s *Store) ListEntries(ctx context.Context, f EntryFilter) ([]Entry, int, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	if f.UserID <= 0 {
		return nil, 0, fmt.Errorf("user_id is required")
	}

	where := []string{"e.user_id = ?"}
	args := []any{f.UserID}

	switch f.Scope {
	case "all", "":
		// Exclude archived feeds and per-entry archived items from the main stream unless callers explicitly opt in.
		if !f.IncludeArchived {
			where = append(where, "(f.id IS NULL OR f.archived_at IS NULL) AND e.archived_at IS NULL")
		}
	case "today":
		where = append(where, "(f.id IS NULL OR f.archived_at IS NULL) AND e.archived_at IS NULL")
		cutoff := time.Now().UTC().Add(-24 * time.Hour)
		if f.Since != nil {
			cutoff = f.Since.UTC()
		}
		where = append(where, "replace(substr(e.published_at, 1, 19), 'T', ' ') >= ?")
		args = append(args, cutoff.Format("2006-01-02 15:04:05"))
	case "history":
		where = append(where, "COALESCE(e.last_opened_at, e.opened_at) IS NOT NULL")
	case "pinned":
		where = append(where, "f.is_pinned = 1 AND f.unsubscribed_at IS NULL AND f.archived_at IS NULL AND e.archived_at IS NULL")
	case "archived":
		where = append(where, "f.archived_at IS NOT NULL AND f.unsubscribed_at IS NULL")
		if !f.IncludeArchived {
			where = append(where, "e.archived_at IS NULL")
		}
	case "read_later":
		where = append(where, "e.is_read_later = 1")
	case "tag":
		where = append(where, "EXISTS (SELECT 1 FROM entry_tags et JOIN tags tg ON tg.id = et.tag_id WHERE et.entry_id = e.id AND et.tag_id = ? AND tg.user_id = e.user_id)")
		args = append(args, f.TargetID)
	case "folder":
		where = append(where, "f.folder_id = ? AND f.unsubscribed_at IS NULL AND f.archived_at IS NULL AND e.archived_at IS NULL")
		args = append(args, f.TargetID)
	case "feed":
		where = append(where, "e.feed_id = ?")
		args = append(args, f.TargetID)
		if f.ArchivedOnly {
			where = append(where, "e.archived_at IS NOT NULL")
		} else if !f.IncludeArchived {
			where = append(where, "e.archived_at IS NULL")
		}
	}

	if f.OnlyUnread {
		where = append(where, "e.is_read = 0")
	}

	q := strings.TrimSpace(f.Query)
	if q != "" {
		if searchClause, searchArgs := BuildEntrySearchWhereClause(q); searchClause != "" {
			where = append(where, searchClause)
			args = append(args, searchArgs...)
		}
	}

	whereClause := ""
	if len(where) > 0 {
		whereClause = "WHERE " + strings.Join(where, " AND ")
	}

	var total int
	countSQL := fmt.Sprintf(`SELECT COUNT(*) FROM entries e LEFT JOIN feeds f ON f.id = e.feed_id %s`, whereClause)
	if err := s.readDB().QueryRowContext(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	orderDir := "DESC"
	if f.SortAsc {
		orderDir = "ASC"
	}
	cols := entrySelectColumns
	if f.OmitContent {
		cols = entrySelectColumnsNoContent
	}
	orderExpr := fmt.Sprintf("e.published_at %s, e.id %s", orderDir, orderDir)
	if f.Scope == "history" {
		orderExpr = fmt.Sprintf("COALESCE(e.last_opened_at, e.opened_at) %s, e.id %s", orderDir, orderDir)
	}
	listSQL := fmt.Sprintf(`
		SELECT %s
		FROM entries e
		LEFT JOIN feeds f ON f.id = e.feed_id
		%s
		ORDER BY %s
		LIMIT ? OFFSET ?
	`, cols, whereClause, orderExpr)

	listArgs := append(append([]any{}, args...), f.Limit, f.Offset)
	rows, err := s.readDB().QueryContext(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var entries []Entry
	var entryIDs []int64
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, 0, err
		}
		entries = append(entries, e)
		entryIDs = append(entryIDs, e.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	for i := range entries {
		entries[i].PublicID = s.EncodeEntryPublicID(ctx, entries[i].UserID, entries[i].ID)
	}

	if len(entryIDs) > 0 {
		tagMap, err := s.loadTagsForEntries(ctx, entryIDs)
		if err != nil {
			return nil, 0, err
		}
		for i := range entries {
			if tags, ok := tagMap[entries[i].ID]; ok {
				entries[i].Tags = tags
			}
		}
		if q != "" {
			s.populateMatchSnippets(ctx, f.UserID, q, entries, f.OmitContent)
		}
	}
	return entries, total, nil
}

func (s *Store) populateMatchSnippets(ctx context.Context, userID int64, query string, entries []Entry, omitContent bool) {
	tokens := extractSearchQueryTokens(query)
	if len(tokens) == 0 || len(entries) == 0 {
		return
	}
	// Only inspect body HTML for entries whose summary does not already contain a matched token.
	needIDs := make([]int64, 0, len(entries))
	idxByID := make(map[int64]int, len(entries))
	for i := range entries {
		if containsAnyTokenFold(entries[i].Summary, tokens) {
			continue
		}
		if !omitContent {
			entries[i].MatchSnippet = buildBodyMatchSnippet(tokens, entries[i].FulltextHTML, entries[i].ContentHTML)
			continue
		}
		needIDs = append(needIDs, entries[i].ID)
		idxByID[entries[i].ID] = i
	}
	if len(needIDs) == 0 {
		return
	}
	placeholders := make([]string, len(needIDs))
	qArgs := make([]any, 0, len(needIDs)+1)
	qArgs = append(qArgs, userID)
	for i, id := range needIDs {
		placeholders[i] = "?"
		qArgs = append(qArgs, id)
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, content_html, fulltext_html
		FROM entries
		WHERE user_id = ? AND id IN (`+strings.Join(placeholders, ",")+`)
	`, qArgs...)
	if err != nil {
		applog.L("db").Warn("populate match snippets query failed", "user_id", userID, "error", applog.RedactError(err))
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var contentHTML, fulltextHTML string
		if scanErr := rows.Scan(&id, &contentHTML, &fulltextHTML); scanErr != nil {
			continue
		}
		if idx, ok := idxByID[id]; ok {
			entries[idx].MatchSnippet = buildBodyMatchSnippet(tokens, fulltextHTML, contentHTML)
		}
	}
}

func extractSearchQueryTokens(raw string) []string {
	return extractSearchQueryTokensLimit(raw, 5)
}

func extractSearchQueryTokensLimit(raw string, maxTokens int) []string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(fields))
	tokens := make([]string, 0, len(fields))
	for _, f := range fields {
		low := strings.ToLower(strings.Trim(f, `"`))
		if low == "" {
			continue
		}
		if _, dup := seen[low]; dup {
			continue
		}
		seen[low] = struct{}{}
		tokens = append(tokens, low)
		if maxTokens > 0 && len(tokens) >= maxTokens {
			break
		}
	}
	return tokens
}

func containsAnyTokenFold(text string, lowerTokens []string) bool {
	if text == "" || len(lowerTokens) == 0 {
		return false
	}
	low := strings.ToLower(text)
	for _, tok := range lowerTokens {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

func buildBodyMatchSnippet(lowerTokens []string, fulltextHTML, contentHTML string) string {
	for _, rawHTML := range []string{fulltextHTML, contentHTML} {
		if strings.TrimSpace(rawHTML) == "" {
			continue
		}
		plain := strings.Join(strings.Fields(readability.ExtractPlainText(rawHTML)), " ")
		if plain == "" {
			continue
		}
		if snip := sliceSnippetAroundMatch(plain, lowerTokens); snip != "" {
			return snip
		}
	}
	return ""
}

func sliceSnippetAroundMatch(plain string, lowerTokens []string) string {
	origRunes := []rune(plain)
	lowerRunes := []rune(strings.ToLower(plain))
	if len(origRunes) == 0 || len(origRunes) != len(lowerRunes) {
		// Fall back to byte-level match when Unicode case-folding changes rune count.
		lowPlain := strings.ToLower(plain)
		for _, tok := range lowerTokens {
			if idx := strings.Index(lowPlain, tok); idx >= 0 {
				prefixRunes := len([]rune(lowPlain[:idx]))
				tokRunes := len([]rune(tok))
				start := prefixRunes - 36
				if start < 0 {
					start = 0
				}
				end := prefixRunes + tokRunes + 84
				if end > len(origRunes) {
					end = len(origRunes)
				}
				if start >= end {
					return ""
				}
				out := string(origRunes[start:end])
				if start > 0 {
					out = "…" + out
				}
				if end < len(origRunes) {
					out += "…"
				}
				return out
			}
		}
		return ""
	}
	bestPos := -1
	bestLen := 0
	for _, tok := range lowerTokens {
		tokRunes := []rune(tok)
		if len(tokRunes) == 0 || len(tokRunes) > len(lowerRunes) {
			continue
		}
		for i := 0; i <= len(lowerRunes)-len(tokRunes); i++ {
			if bestPos >= 0 && i >= bestPos {
				break
			}
			matched := true
			for j := range tokRunes {
				if lowerRunes[i+j] != tokRunes[j] {
					matched = false
					break
				}
			}
			if matched {
				bestPos = i
				bestLen = len(tokRunes)
				break
			}
		}
	}
	if bestPos < 0 {
		return ""
	}
	start := bestPos - 36
	if start < 0 {
		start = 0
	}
	end := bestPos + bestLen + 84
	if end > len(origRunes) {
		end = len(origRunes)
	}
	out := string(origRunes[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(origRunes) {
		out += "…"
	}
	return out
}

// ListAllEntriesForUser returns all entries (with tags) belonging to userID, ordered newest first.
func (s *Store) ListAllEntriesForUser(ctx context.Context, userID int64) ([]Entry, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("user_id is required")
	}
	query := fmt.Sprintf(`
		SELECT %s
		FROM entries e
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE e.user_id = ?
		ORDER BY e.published_at DESC, e.id DESC
	`, entrySelectColumns)
	rows, err := s.DB.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []Entry
	var entryIDs []int64
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
		entryIDs = append(entryIDs, e.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range entries {
		entries[i].PublicID = s.EncodeEntryPublicID(ctx, entries[i].UserID, entries[i].ID)
	}
	if len(entryIDs) > 0 {
		tagMap, err := s.loadTagsForEntries(ctx, entryIDs)
		if err != nil {
			return nil, err
		}
		for i := range entries {
			if tags, ok := tagMap[entries[i].ID]; ok {
				entries[i].Tags = tags
			}
		}
	}
	if entries == nil {
		entries = []Entry{}
	}
	return entries, nil
}

// ListEntryIDsForUser returns entry IDs belonging to userID, ordered newest first.
func (s *Store) ListEntryIDsForUser(ctx context.Context, userID int64) ([]int64, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("user_id is required")
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id
		FROM entries
		WHERE user_id = ?
		ORDER BY published_at DESC, id DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// GetEntriesByIDsForUser loads full entry rows (with tags) for a bounded slice of entry IDs, preserving input order.
func (s *Store) GetEntriesByIDsForUser(ctx context.Context, userID int64, ids []int64) ([]Entry, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("user_id is required")
	}
	if len(ids) == 0 {
		return []Entry{}, nil
	}

	const chunkSize = 500
	byID := make(map[int64]Entry, len(ids))
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]

		placeholders := make([]string, 0, len(chunk))
		args := make([]any, 0, len(chunk)+1)
		args = append(args, userID)
		for _, id := range chunk {
			placeholders = append(placeholders, "?")
			args = append(args, id)
		}

		query := fmt.Sprintf(`
			SELECT %s
			FROM entries e
			LEFT JOIN feeds f ON f.id = e.feed_id
			WHERE e.user_id = ? AND e.id IN (%s)
		`, entrySelectColumns, strings.Join(placeholders, ","))
		rows, err := s.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}

		var foundIDs []int64
		for rows.Next() {
			e, err := scanEntry(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			byID[e.ID] = e
			foundIDs = append(foundIDs, e.ID)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		// Close rows before querying tags because modernc SQLite uses MaxOpenConns(1).
		_ = rows.Close()

		if len(foundIDs) > 0 {
			tagMap, err := s.loadTagsForEntries(ctx, foundIDs)
			if err != nil {
				return nil, err
			}
			for _, id := range foundIDs {
				e := byID[id]
				e.PublicID = s.EncodeEntryPublicID(ctx, e.UserID, e.ID)
				if tags, ok := tagMap[id]; ok {
					e.Tags = tags
				}
				byID[id] = e
			}
		}
	}

	out := make([]Entry, 0, len(byID))
	seen := make(map[int64]struct{}, len(byID))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		if e, ok := byID[id]; ok {
			seen[id] = struct{}{}
			out = append(out, e)
		}
	}
	return out, nil
}

// GetEntry returns a single entry by ID (for internal background workers).
func (s *Store) GetEntry(ctx context.Context, id int64) (*Entry, error) {
	return s.getEntry(ctx, 0, id)
}

// GetEntryForUser returns a single entry owned by userID.
func (s *Store) GetEntryForUser(ctx context.Context, userID, id int64) (*Entry, error) {
	return s.getEntry(ctx, userID, id)
}

const entrySelectColumns = `e.id, e.user_id, COALESCE(e.feed_id, 0),
       COALESCE(f.title, NULLIF(e.feed_title_snapshot, ''), '已归档订阅源'),
       COALESCE(f.icon_url, ''), COALESCE(f.site_url, ''),
       e.guid, e.title, e.url,
       e.author, e.summary, e.content_html, e.fulltext_html, e.has_fulltext,
       e.thumbnail_url, e.enclosure_url, e.enclosure_type, e.enclosure_length,
       e.published_at, e.is_read, e.is_read_later, e.is_media_archived, e.is_media_pinned, e.archived_at, e.sync_seq, e.updated_at, e.created_at`

const entrySelectColumnsNoContent = `e.id, e.user_id, COALESCE(e.feed_id, 0),
       COALESCE(f.title, NULLIF(e.feed_title_snapshot, ''), '已归档订阅源'),
       COALESCE(f.icon_url, ''), COALESCE(f.site_url, ''),
       e.guid, e.title, e.url,
       e.author, e.summary, '', '', e.has_fulltext,
       e.thumbnail_url, e.enclosure_url, e.enclosure_type, e.enclosure_length,
       e.published_at, e.is_read, e.is_read_later, e.is_media_archived, e.is_media_pinned, e.archived_at, e.sync_seq, e.updated_at, e.created_at`

func scanEntry(scanner interface{ Scan(dest ...any) error }) (Entry, error) {
	var e Entry
	var hasFT, isRead, isRL, isArch, isPinned int
	var archivedAt, updatedAt sql.NullTime
	if err := scanner.Scan(
		&e.ID, &e.UserID, &e.FeedID, &e.FeedTitle, &e.FeedIconURL, &e.FeedSiteURL,
		&e.GUID, &e.Title, &e.URL, &e.Author, &e.Summary,
		&e.ContentHTML, &e.FulltextHTML, &hasFT,
		&e.ThumbnailURL, &e.EnclosureURL, &e.EnclosureType, &e.EnclosureLength,
		&e.PublishedAt, &isRead, &isRL, &isArch, &isPinned, &archivedAt, &e.SyncSeq, &updatedAt, &e.CreatedAt,
	); err != nil {
		return Entry{}, err
	}
	e.HasFulltext = hasFT != 0
	e.IsRead = isRead != 0
	e.IsReadLater = isRL != 0
	e.IsMediaArchived = isArch != 0
	e.IsMediaPinned = isPinned != 0
	if archivedAt.Valid {
		t := archivedAt.Time
		e.ArchivedAt = &t
		e.IsArchived = true
	}
	if updatedAt.Valid {
		e.UpdatedAt = updatedAt.Time
	} else {
		e.UpdatedAt = e.CreatedAt
	}
	e.Tags = []Tag{}
	return e, nil
}

func (s *Store) getEntry(ctx context.Context, userID, id int64) (*Entry, error) {
	query := fmt.Sprintf(`
		SELECT %s
		FROM entries e
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE e.id = ?`, entrySelectColumns)
	args := []any{id}
	if userID > 0 {
		query += ` AND e.user_id = ?`
		args = append(args, userID)
	}
	e, err := scanEntry(s.DB.QueryRowContext(ctx, query, args...))
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	e.PublicID = s.EncodeEntryPublicID(ctx, e.UserID, e.ID)
	tagMap, err := s.loadTagsForEntries(ctx, []int64{e.ID})
	if err != nil {
		return nil, err
	}
	if tags, ok := tagMap[e.ID]; ok {
		e.Tags = tags
	}
	return &e, nil
}

type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) loadTagsForEntries(ctx context.Context, entryIDs []int64) (map[int64][]Tag, error) {
	return loadTagsForEntriesQuery(ctx, s.readDB(), entryIDs)
}

func loadTagsForEntriesQuery(ctx context.Context, q rowQuerier, entryIDs []int64) (map[int64][]Tag, error) {
	placeholders := make([]string, len(entryIDs))
	args := make([]any, len(entryIDs))
	for i, id := range entryIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(`
		SELECT et.entry_id, t.id, t.user_id, t.name, t.color, t.created_at
		FROM entry_tags et
		JOIN tags t ON t.id = et.tag_id
		WHERE et.entry_id IN (%s)
		ORDER BY t.name ASC
	`, strings.Join(placeholders, ","))
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[int64][]Tag)
	for rows.Next() {
		var entryID int64
		var t Tag
		if err := rows.Scan(&entryID, &t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
			return nil, err
		}
		result[entryID] = append(result[entryID], t)
	}
	return result, rows.Err()
}

const (
	// MaxMarkReadUndoIDs caps undoable entry IDs returned by mark-read and accepted by mark-unread.
	MaxMarkReadUndoIDs = 2000
	markReadChunkSize  = 500
)

// EntryStateUpdate specifies optional entry state mutations.
// Setting Opened alone intentionally does not advance sync_seq or updated_at.
type EntryStateUpdate struct {
	IsRead      *bool
	IsReadLater *bool
	IsArchived  *bool
	Opened      *bool
}

// MarkReadOptions configures scope/time/query filtering and write behavior for MarkRead operations.
type MarkReadOptions struct {
	Before          *time.Time
	PublishedBefore *time.Time
	Since           *time.Time
	Query           string
	// Non-nil only for offline sync/mutations mark_scope_read; nil writes max(nowUTC, existing+1s).
	WriteReadUpdatedAt *time.Time
	CollectUndoIDs     bool
}

// MarkReadResult summarizes the outcome of a mark-read transaction.
type MarkReadResult struct {
	LastSeq        int64
	MarkedCount    int
	MarkedEntryIDs []int64
	MaxWrittenTS   time.Time
}

type readTargetRow struct {
	id            int64
	readUpdatedAt sql.NullTime
}

// NextMonotonicReadUpdatedAt ensures LWW read timestamps advance strictly past any existing value.
func NextMonotonicReadUpdatedAt(nowUTC time.Time, existing sql.NullTime) time.Time {
	ts := nowUTC.UTC()
	if existing.Valid && !ts.After(existing.Time.UTC()) {
		return existing.Time.UTC().Add(time.Second)
	}
	return ts
}

func dedupePositiveIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func queryEntriesForReadToggleTx(ctx context.Context, tx *sql.Tx, userID int64, currentIsRead int, ids []int64) ([]readTargetRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	targets := make([]readTargetRow, 0, len(ids))
	for start := 0; start < len(ids); start += markReadChunkSize {
		end := start + markReadChunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+2)
		args = append(args, userID, currentIsRead)
		for i, id := range chunk {
			placeholders[i] = "?"
			args = append(args, id)
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT id, read_updated_at FROM entries WHERE user_id = ? AND is_read = ? AND id IN (`+strings.Join(placeholders, ",")+`)`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var t readTargetRow
			if err := rows.Scan(&t.id, &t.readUpdatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			targets = append(targets, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

// MarkReadTx marks matching unread entries for userID inside an existing transaction.
func MarkReadTx(ctx context.Context, tx *sql.Tx, userID int64, entryIDs []int64, scope string, targetID int64, opts MarkReadOptions) (MarkReadResult, error) {
	var targets []readTargetRow
	nowUTC := time.Now().UTC()
	if len(entryIDs) > 0 {
		deduped := dedupePositiveIDs(entryIDs)
		if len(deduped) == 0 {
			return MarkReadResult{MaxWrittenTS: nowUTC}, nil
		}
		var err error
		targets, err = queryEntriesForReadToggleTx(ctx, tx, userID, 0, deduped)
		if err != nil {
			return MarkReadResult{}, err
		}
	} else {
		var fromSQL string
		var where []string
		var args []any
		switch scope {
		case "all", "":
			fromSQL = `FROM entries e LEFT JOIN feeds f ON f.id = e.feed_id`
			where = []string{"e.user_id = ?", "e.is_read = 0", "e.archived_at IS NULL", "(f.id IS NULL OR f.archived_at IS NULL)"}
			args = []any{userID}
		case "today":
			fromSQL = `FROM entries e LEFT JOIN feeds f ON f.id = e.feed_id`
			cutoff := nowUTC.Add(-24 * time.Hour)
			if opts.Since != nil {
				cutoff = opts.Since.UTC()
			}
			where = []string{
				"e.user_id = ?",
				"e.is_read = 0",
				"e.archived_at IS NULL",
				"(f.id IS NULL OR f.archived_at IS NULL)",
				"replace(substr(e.published_at, 1, 19), 'T', ' ') >= ?",
			}
			args = []any{userID, cutoff.Format("2006-01-02 15:04:05")}
		case "pinned":
			fromSQL = `FROM entries e JOIN feeds f ON f.id = e.feed_id`
			where = []string{"e.user_id = ?", "e.is_read = 0", "e.archived_at IS NULL", "f.is_pinned = 1", "f.unsubscribed_at IS NULL", "f.archived_at IS NULL"}
			args = []any{userID}
		case "archived":
			fromSQL = `FROM entries e JOIN feeds f ON f.id = e.feed_id`
			where = []string{"e.user_id = ?", "e.is_read = 0", "e.archived_at IS NULL", "f.archived_at IS NOT NULL", "f.unsubscribed_at IS NULL"}
			args = []any{userID}
		case "read_later":
			fromSQL = `FROM entries e`
			where = []string{"e.user_id = ?", "e.is_read_later = 1", "e.is_read = 0"}
			args = []any{userID}
		case "feed":
			fromSQL = `FROM entries e`
			where = []string{"e.user_id = ?", "e.feed_id = ?", "e.is_read = 0", "e.archived_at IS NULL"}
			args = []any{userID, targetID}
		case "folder":
			fromSQL = `FROM entries e`
			where = []string{"e.user_id = ?", "e.is_read = 0", "e.archived_at IS NULL", "e.feed_id IN (SELECT id FROM feeds WHERE user_id = ? AND folder_id = ? AND unsubscribed_at IS NULL AND archived_at IS NULL)"}
			args = []any{userID, userID, targetID}
		case "tag":
			fromSQL = `FROM entries e`
			where = []string{"e.user_id = ?", "e.is_read = 0", "e.id IN (SELECT et.entry_id FROM entry_tags et JOIN tags t ON t.id = et.tag_id WHERE et.tag_id = ? AND t.user_id = ?)"}
			args = []any{userID, targetID, userID}
		case "history":
			fromSQL = `FROM entries e`
			where = []string{"e.user_id = ?", "e.is_read = 0", "(e.last_opened_at IS NOT NULL OR e.opened_at IS NOT NULL)"}
			args = []any{userID}
		default:
			return MarkReadResult{MaxWrittenTS: nowUTC}, nil
		}
		if opts.PublishedBefore != nil {
			pubCutoff := opts.PublishedBefore.UTC().Format("2006-01-02 15:04:05")
			where = append(where, "replace(substr(e.published_at, 1, 19), 'T', ' ') <= ?")
			args = append(args, pubCutoff)
		}
		if opts.Before != nil {
			cutoffStr := opts.Before.UTC().Format("2006-01-02 15:04:05")
			// Normalize both SQLite DEFAULT CURRENT_TIMESTAMP ("YYYY-MM-DD HH:MM:SS") and RFC3339 ('T' separator) timestamps.
			where = append(
				where,
				"replace(substr(COALESCE(e.created_at, e.published_at), 1, 19), 'T', ' ') <= ?",
				"(e.read_updated_at IS NULL OR replace(substr(e.read_updated_at, 1, 19), 'T', ' ') <= ?)",
			)
			args = append(args, cutoffStr, cutoffStr)
		}
		if q := strings.TrimSpace(opts.Query); q != "" {
			searchClause, searchArgs := BuildEntrySearchWhereClause(q)
			if searchClause == "" {
				// Non-empty query yielded no searchable tokens (e.g. quotes only): match nothing instead of marking entire scope read.
				return MarkReadResult{MaxWrittenTS: nowUTC}, nil
			}
			where = append(where, searchClause)
			args = append(args, searchArgs...)
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT e.id, e.read_updated_at `+fromSQL+` WHERE `+strings.Join(where, " AND "),
			args...,
		)
		if err != nil {
			return MarkReadResult{}, err
		}
		for rows.Next() {
			var t readTargetRow
			if err := rows.Scan(&t.id, &t.readUpdatedAt); err != nil {
				rows.Close()
				return MarkReadResult{}, err
			}
			targets = append(targets, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return MarkReadResult{}, err
		}
	}

	res := MarkReadResult{
		MarkedCount:  len(targets),
		MaxWrittenTS: nowUTC,
	}
	if len(targets) == 0 {
		return res, nil
	}

	firstSeq, err := NextSyncSeqTx(ctx, tx, int64(len(targets)))
	if err != nil {
		return MarkReadResult{}, err
	}
	stmt, err := tx.PrepareContext(ctx, `UPDATE entries SET is_read = 1, read_updated_at = ?, sync_seq = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`)
	if err != nil {
		return MarkReadResult{}, err
	}
	defer stmt.Close()

	collectIDs := opts.CollectUndoIDs && len(targets) <= MaxMarkReadUndoIDs
	if collectIDs {
		res.MarkedEntryIDs = make([]int64, 0, len(targets))
	}
	var lastSeq int64
	for i, target := range targets {
		seq := firstSeq + int64(i)
		updatedTS := NextMonotonicReadUpdatedAt(nowUTC, target.readUpdatedAt)
		if opts.WriteReadUpdatedAt != nil {
			updatedTS = opts.WriteReadUpdatedAt.UTC()
		}
		if _, err := stmt.ExecContext(ctx, updatedTS, seq, target.id, userID); err != nil {
			return MarkReadResult{}, err
		}
		if updatedTS.After(res.MaxWrittenTS) {
			res.MaxWrittenTS = updatedTS
		}
		if collectIDs {
			res.MarkedEntryIDs = append(res.MarkedEntryIDs, target.id)
		}
		lastSeq = seq
	}
	res.LastSeq = lastSeq
	return res, nil
}

// MarkRead executes MarkReadTx inside a dedicated transaction.
func (s *Store) MarkRead(ctx context.Context, userID int64, entryIDs []int64, scope string, targetID int64, opts MarkReadOptions) (MarkReadResult, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return MarkReadResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := MarkReadTx(ctx, tx, userID, entryIDs, scope, targetID, opts)
	if err != nil {
		return MarkReadResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return MarkReadResult{}, err
	}
	return res, nil
}

// MarkUnreadBatch restores read entries back to unread in chunks, returning count and max timestamp.
// When zero entries match, sync_seq is intentionally left untouched.
func (s *Store) MarkUnreadBatch(ctx context.Context, userID int64, entryIDs []int64, nowUTC time.Time) (int, time.Time, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, nowUTC, err
	}
	defer func() { _ = tx.Rollback() }()

	targets, err := queryEntriesForReadToggleTx(ctx, tx, userID, 1, entryIDs)
	if err != nil {
		return 0, nowUTC, err
	}

	maxWrittenTS := nowUTC.UTC()
	if len(targets) > 0 {
		firstSeq, err := NextSyncSeqTx(ctx, tx, int64(len(targets)))
		if err != nil {
			return 0, nowUTC, err
		}
		stmt, err := tx.PrepareContext(ctx, `UPDATE entries SET is_read = 0, read_updated_at = ?, sync_seq = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`)
		if err != nil {
			return 0, nowUTC, err
		}
		defer stmt.Close()

		for i, target := range targets {
			seq := firstSeq + int64(i)
			updatedTS := NextMonotonicReadUpdatedAt(nowUTC, target.readUpdatedAt)
			if _, err := stmt.ExecContext(ctx, updatedTS, seq, target.id, userID); err != nil {
				return 0, nowUTC, err
			}
			if updatedTS.After(maxWrittenTS) {
				maxWrittenTS = updatedTS
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, nowUTC, err
	}
	return len(targets), maxWrittenTS, nil
}

// UpdateEntryState applies read/read_later/archived/opened updates atomically for userID.
func (s *Store) UpdateEntryState(ctx context.Context, userID, entryID int64, u EntryStateUpdate) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	changed := false
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, entryID, userID).Scan(&exists); err != nil {
		return err
	}
	now := time.Now().UTC()
	if u.IsRead != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE entries SET is_read = ?, read_updated_at = ? WHERE id = ? AND user_id = ?`, boolToInt(*u.IsRead), now, entryID, userID); err != nil {
			return err
		}
		changed = true
	}
	if u.IsReadLater != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE entries SET is_read_later = ?, read_later_updated_at = ? WHERE id = ? AND user_id = ?`, boolToInt(*u.IsReadLater), now, entryID, userID); err != nil {
			return err
		}
		changed = true
	}
	if u.IsArchived != nil {
		if *u.IsArchived {
			if _, err := tx.ExecContext(ctx, `UPDATE entries SET archived_at = COALESCE(archived_at, CURRENT_TIMESTAMP) WHERE id = ? AND user_id = ?`, entryID, userID); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE entries SET archived_at = NULL WHERE id = ? AND user_id = ?`, entryID, userID); err != nil {
				return err
			}
		}
		changed = true
	}
	// Record opened_at/last_opened_at without bumping sync_seq so HarmonyOS incremental sync stays quiet.
	if u.Opened != nil && *u.Opened {
		if _, err := tx.ExecContext(ctx, `UPDATE entries SET opened_at = COALESCE(opened_at, ?), last_opened_at = ? WHERE id = ? AND user_id = ?`, now, now, entryID, userID); err != nil {
			return err
		}
	}
	if changed {
		if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SaveEntryFulltext persists extracted fulltext HTML, bumps sync_seq, and updates FTS5 inside one transaction.
func (s *Store) SaveEntryFulltext(ctx context.Context, userID, entryID int64, contentHTML, plainText string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	resUpdate, err := tx.ExecContext(ctx, `
		UPDATE entries SET fulltext_html = ?, has_fulltext = 1 WHERE id = ? AND user_id = ?
	`, contentHTML, entryID, userID)
	if err != nil {
		return err
	}
	if affected, _ := resUpdate.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	var curTitle, curSummary, curContentHTML string
	if err := tx.QueryRowContext(ctx,
		`SELECT title, summary, content_html FROM entries WHERE id = ? AND user_id = ?`,
		entryID, userID,
	).Scan(&curTitle, &curSummary, &curContentHTML); err != nil {
		return err
	}
	if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
		return err
	}
	if err := SyncEntryFTSTx(ctx, tx, entryID, curTitle, curSummary, readability.ExtractPlainText(curContentHTML), plainText); err != nil {
		return err
	}
	return tx.Commit()
}

// SetEntryMediaPinned toggles is_media_pinned and bumps sync_seq atomically.
func (s *Store) SetEntryMediaPinned(ctx context.Context, userID, entryID int64, pinned bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE entries SET is_media_pinned = ? WHERE id = ? AND user_id = ?`, boolToInt(pinned), entryID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
		return err
	}
	return tx.Commit()
}

// ListBackfillFulltextEntryIDs returns unread unarchived entry IDs lacking fulltext for a feed.
func (s *Store) ListBackfillFulltextEntryIDs(ctx context.Context, userID, feedID int64, limit int) ([]int64, error) {
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id FROM entries
		WHERE user_id = ? AND feed_id = ? AND is_read = 0 AND archived_at IS NULL AND has_fulltext = 0 AND url != ''
		ORDER BY published_at DESC, id DESC
		LIMIT ?
	`, userID, feedID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var eid int64
		if scanErr := rows.Scan(&eid); scanErr != nil {
			return nil, scanErr
		}
		ids = append(ids, eid)
	}
	return ids, rows.Err()
}

// ListTagsForUser returns all tags owned by userID with attached entry counts.
func (s *Store) ListTagsForUser(ctx context.Context, userID int64) ([]Tag, error) {
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT t.id, t.user_id, t.name, t.color, COUNT(et.entry_id) AS cnt, t.created_at
		FROM tags t
		LEFT JOIN entry_tags et ON et.tag_id = t.id
		WHERE t.user_id = ?
		GROUP BY t.id
		ORDER BY t.name COLLATE NOCASE ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := []Tag{}
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.Count, &t.CreatedAt); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tags, nil
}

// CreateTag creates a tag for userID and returns the inserted row.
func (s *Store) CreateTag(ctx context.Context, userID int64, name, color string) (*Tag, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO tags(user_id, name, color) VALUES (?, ?, ?)`, userID, name, color)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	var t Tag
	if err := s.DB.QueryRowContext(ctx, `SELECT id, user_id, name, color, created_at FROM tags WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
		return nil, err
	}
	return &t, nil
}

// ErrTagNameConflict distinguishes a unique-name constraint failure on tag update.
var ErrTagNameConflict = errors.New("tag name conflict")

// UpdateTag updates optional name/color fields on a user-owned tag.
func (s *Store) UpdateTag(ctx context.Context, userID, tagID int64, name, color *string) (*Tag, error) {
	if name != nil && strings.TrimSpace(*name) != "" {
		if _, err := s.DB.ExecContext(ctx, `UPDATE tags SET name = ? WHERE id = ? AND user_id = ?`, strings.TrimSpace(*name), tagID, userID); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return nil, fmt.Errorf("%w: %v", ErrTagNameConflict, err)
			}
			return nil, err
		}
	}
	if color != nil && strings.TrimSpace(*color) != "" {
		if _, err := s.DB.ExecContext(ctx, `UPDATE tags SET color = ? WHERE id = ? AND user_id = ?`, strings.TrimSpace(*color), tagID, userID); err != nil {
			return nil, err
		}
	}
	var t Tag
	if err := s.DB.QueryRowContext(ctx, `SELECT id, user_id, name, color, created_at FROM tags WHERE id = ? AND user_id = ?`, tagID, userID).
		Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
		return nil, err
	}
	return &t, nil
}

// DeleteTag removes a user-owned tag and bumps sync_seq for all affected entries.
func (s *Store) DeleteTag(ctx context.Context, userID, tagID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `
		SELECT et.entry_id
		FROM entry_tags et
		JOIN entries e ON e.id = et.entry_id
		WHERE et.tag_id = ? AND e.user_id = ?
	`, tagID, userID)
	if err != nil {
		return err
	}
	var affectedEntryIDs []int64
	for rows.Next() {
		var eid int64
		if err := rows.Scan(&eid); err != nil {
			rows.Close()
			return err
		}
		affectedEntryIDs = append(affectedEntryIDs, eid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM tags WHERE id = ? AND user_id = ?`, tagID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	if len(affectedEntryIDs) > 0 {
		if _, err := TouchEntriesSyncSeqTx(ctx, tx, affectedEntryIDs); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ErrTagNotFound indicates a requested tag does not exist or is not owned by the caller.
var ErrTagNotFound = errors.New("tag not found")

// AttachEntryTag binds a user-owned tag to a user-owned entry and returns the tag name.
func (s *Store) AttachEntryTag(ctx context.Context, userID, entryID, tagID int64) (string, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var ownedEntry int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, entryID, userID).Scan(&ownedEntry); err != nil {
		return "", err
	}
	var tagName string
	if err := tx.QueryRowContext(ctx, `SELECT name FROM tags WHERE id = ? AND user_id = ?`, tagID, userID).Scan(&tagName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrTagNotFound
		}
		return "", err
	}

	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, entryID, tagID)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return tagName, nil
}

// BatchAttachEntryTag attaches tagID to each user-owned entry in entryIDs and returns applied entry IDs and tag name.
func (s *Store) BatchAttachEntryTag(ctx context.Context, userID int64, entryIDs []int64, tagID int64) ([]int64, string, error) {
	var ownedTag int
	var tagName string
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(name), '') FROM tags WHERE id = ? AND user_id = ?`, tagID, userID).Scan(&ownedTag, &tagName); err != nil || ownedTag == 0 {
		return nil, "", ErrTagNotFound
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback() }()

	var appliedIDs []int64
	var touchedIDs []int64
	for _, eid := range entryIDs {
		var ownedEntry int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE id = ? AND user_id = ?`, eid, userID).Scan(&ownedEntry); err != nil || ownedEntry == 0 {
			continue
		}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, eid, tagID)
		if err != nil {
			return nil, "", err
		}
		appliedIDs = append(appliedIDs, eid)
		if n, _ := res.RowsAffected(); n > 0 {
			touchedIDs = append(touchedIDs, eid)
		}
	}
	if len(touchedIDs) > 0 {
		if _, err := TouchEntriesSyncSeqTx(ctx, tx, touchedIDs); err != nil {
			return nil, "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	return appliedIDs, tagName, nil
}

// DetachEntryTag removes tagID from a user-owned entry and bumps sync_seq if a link was removed.
func (s *Store) DetachEntryTag(ctx context.Context, userID, entryID, tagID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var ownedEntry int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, entryID, userID).Scan(&ownedEntry); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		DELETE FROM entry_tags
		WHERE entry_id = ? AND tag_id = ?
		  AND EXISTS (SELECT 1 FROM entries e WHERE e.id = entry_tags.entry_id AND e.user_id = ?)
	`, entryID, tagID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CreateOrAttachTag attaches a named tag (creating it if absent) to a user-owned entry.
func (s *Store) CreateOrAttachTag(ctx context.Context, userID, entryID int64, name, color string) (int64, bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback() }()

	var owned int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, entryID, userID).Scan(&owned); err != nil {
		return 0, false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tags(user_id, name, color) VALUES (?, ?, ?)`, userID, name, color); err != nil {
		return 0, false, err
	}
	var tagID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM tags WHERE user_id = ? AND name = ?`, userID, name).Scan(&tagID); err != nil {
		return 0, false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, entryID, tagID)
	if err != nil {
		return 0, false, err
	}
	attached := false
	if n, _ := res.RowsAffected(); n > 0 {
		attached = true
		if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
			return 0, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return tagID, attached, nil
}

// FindClipEntryByURL checks whether normalizedURL already exists in userID's clipper feed.
func (s *Store) FindClipEntryByURL(ctx context.Context, userID, feedID int64, normalizedURL string) (int64, bool, error) {
	var existingID int64
	err := s.DB.QueryRowContext(ctx, `
		SELECT id FROM entries WHERE user_id = ? AND feed_id = ? AND guid = ?
	`, userID, feedID, normalizedURL).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return existingID, existingID > 0, nil
}

// EnsureDuplicateClipProtected marks an existing clipped entry protected and attaches requested tags atomically.
func (s *Store) EnsureDuplicateClipProtected(ctx context.Context, userID, entryID int64, tags []string, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	updRes, uErr := tx.ExecContext(ctx, `
		UPDATE entries
		SET is_read_later = 1,
		    is_media_pinned = 1,
		    read_later_updated_at = COALESCE(read_later_updated_at, ?)
		WHERE id = ? AND user_id = ? AND (is_read_later = 0 OR is_media_pinned = 0)
	`, now, entryID, userID)
	if uErr != nil {
		return uErr
	}
	changedFlags, _ := updRes.RowsAffected()
	attachedTags := false
	if len(tags) > 0 {
		var tErr error
		attachedTags, tErr = AttachTagsTx(ctx, tx, userID, entryID, tags)
		if tErr != nil {
			return tErr
		}
	}
	if changedFlags > 0 || attachedTags {
		if _, sErr := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); sErr != nil {
			return sErr
		}
	}
	return tx.Commit()
}

// ClipUpsertParams holds extracted article fields for inserting or refreshing a clipped entry.
type ClipUpsertParams struct {
	UserID        int64
	FeedID        int64
	ExistingID    int64
	AlreadyExists bool
	NormalizedURL string
	Title         string
	Summary       string
	ContentHTML   string
	PlainText     string
	ThumbnailURL  string
	Tags          []string
	Now           time.Time
}

// UpsertClippedEntry inserts or refreshes a clipped entry, attaches tags, bumps sync_seq, and syncs FTS5.
// Returns (entryID, concurrentDuplicate, error).
func (s *Store) UpsertClippedEntry(ctx context.Context, p ClipUpsertParams) (int64, bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback() }()

	var entryID int64
	if p.AlreadyExists {
		entryID = p.ExistingID
		if _, err := tx.ExecContext(ctx, `
			UPDATE entries
			SET title = ?,
			    summary = ?,
			    content_html = ?,
			    fulltext_html = ?,
			    has_fulltext = 1,
			    thumbnail_url = CASE WHEN ? != '' THEN ? ELSE thumbnail_url END,
			    is_read_later = 1,
			    is_media_pinned = 1,
			    read_later_updated_at = COALESCE(read_later_updated_at, ?)
			WHERE id = ? AND user_id = ?
		`, p.Title, p.Summary, p.ContentHTML, p.ContentHTML, p.ThumbnailURL, p.ThumbnailURL, p.Now, entryID, p.UserID); err != nil {
			return 0, false, err
		}
	} else {
		// Use INSERT OR IGNORE then SELECT so concurrent clips of the same URL never fail on UNIQUE(feed_id, guid).
		insRes, iErr := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO entries(
				user_id, feed_id, feed_title_snapshot, guid, title, url, summary,
				content_html, fulltext_html, has_fulltext, thumbnail_url,
				published_at, is_read, is_read_later, is_media_pinned, read_later_updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, 0, 1, 1, ?)
		`, p.UserID, p.FeedID, ClipperFeedTitle, p.NormalizedURL, p.Title, p.NormalizedURL, p.Summary,
			p.ContentHTML, p.ContentHTML, p.ThumbnailURL, p.Now, p.Now)
		if iErr != nil {
			return 0, false, iErr
		}
		affected, _ := insRes.RowsAffected()
		if affected == 0 {
			if qErr := tx.QueryRowContext(ctx, `
				SELECT id FROM entries WHERE user_id = ? AND feed_id = ? AND guid = ?
			`, p.UserID, p.FeedID, p.NormalizedURL).Scan(&entryID); qErr != nil {
				return 0, false, qErr
			}
			_ = tx.Rollback()
			return entryID, true, nil
		}
		entryID, err = insRes.LastInsertId()
		if err != nil {
			return 0, false, err
		}
	}

	if len(p.Tags) > 0 {
		if _, tErr := AttachTagsTx(ctx, tx, p.UserID, entryID, p.Tags); tErr != nil {
			return 0, false, tErr
		}
	}
	if _, sErr := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); sErr != nil {
		return 0, false, sErr
	}
	if fErr := SyncEntryFTSTx(ctx, tx, entryID, p.Title, p.Summary, p.PlainText, p.PlainText); fErr != nil {
		return 0, false, fErr
	}
	if cErr := tx.Commit(); cErr != nil {
		return 0, false, cErr
	}
	return entryID, false, nil
}
