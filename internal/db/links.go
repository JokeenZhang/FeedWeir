package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidEntryLink indicates invalid input when creating or updating an entry link.
var ErrInvalidEntryLink = errors.New("invalid entry link")

var (
	entryMentionPattern           = regexp.MustCompile(`\[\[entry:(\d+)\|[^\]]+\]\]`)
	singleLineEntryMentionPattern = regexp.MustCompile(`\[\[entry:(\d+)\|([^\r\n\]]*)\]\]`)
)

// EntryLink represents a directional link between two articles owned by the same user.
type EntryLink struct {
	ID              int64      `json:"id"`
	UserID          int64      `json:"user_id"`
	SourceEntryID   int64      `json:"source_entry_id"`
	TargetEntryID   int64      `json:"target_entry_id"`
	RelationType    string     `json:"relation_type"`
	AnnotationID    *int64     `json:"annotation_id,omitempty"`
	CommentID       *int64     `json:"comment_id,omitempty"`
	Note            string     `json:"note"`
	CreatedAt       time.Time  `json:"created_at"`
	PeerEntryID     int64      `json:"peer_entry_id,omitempty"`
	PeerTitle       string     `json:"peer_title,omitempty"`
	PeerFeedTitle   string     `json:"peer_feed_title,omitempty"`
	PeerPublishedAt *time.Time `json:"peer_published_at,omitempty"`
}

// EntryLinksResult bundles both outgoing links and incoming backlinks for an entry.
type EntryLinksResult struct {
	Outgoing []EntryLink `json:"outgoing"`
	Incoming []EntryLink `json:"incoming"`
}

func (s *Store) ensureEntryLinksTable(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS entry_links (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			source_entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			target_entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			relation_type TEXT NOT NULL DEFAULT 'manual' CHECK (relation_type IN ('manual', 'mention')),
			annotation_id INTEGER REFERENCES entry_annotations(id) ON DELETE CASCADE,
			comment_id INTEGER REFERENCES entry_annotation_comments(id) ON DELETE CASCADE,
			note TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			CHECK (source_entry_id != target_entry_id)
		);
		CREATE INDEX IF NOT EXISTS idx_entry_links_user_source ON entry_links(user_id, source_entry_id);
		CREATE INDEX IF NOT EXISTS idx_entry_links_user_target ON entry_links(user_id, target_entry_id);
		CREATE INDEX IF NOT EXISTS idx_entry_links_comment ON entry_links(comment_id);
		CREATE UNIQUE INDEX IF NOT EXISTS idx_entry_links_manual_unique
			ON entry_links(user_id, source_entry_id, target_entry_id)
			WHERE relation_type = 'manual';
	`)
	return err
}

// ParseEntryMentionIDs extracts unique positive entry IDs from inline [[entry:<id>|<title>]] mention tokens.
func ParseEntryMentionIDs(text string) []int64 {
	if !strings.Contains(text, "[[entry:") {
		return nil
	}
	matches := entryMentionPattern.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[int64]bool, len(matches))
	out := make([]int64, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		id, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// RemapEntryMentions rewrites entry IDs inside [[entry:<id>|<title>]] tokens using idMap.
// Tokens whose IDs are absent from idMap are degraded to readable "@<title>" plain text
// so restored comments cannot accidentally bind to unrelated entries in the destination database.
func RemapEntryMentions(text string, idMap map[int64]int64) string {
	if !strings.Contains(text, "[[entry:") {
		return text
	}
	return entryMentionPattern.ReplaceAllStringFunc(text, func(tok string) string {
		pipeIdx := strings.IndexByte(tok, '|')
		if pipeIdx <= len("[[entry:") {
			return tok
		}
		title := tok[pipeIdx+1 : len(tok)-2]
		oldID, err := strconv.ParseInt(tok[len("[[entry:"):pipeIdx], 10, 64)
		if err != nil || oldID <= 0 {
			return "@" + title
		}
		newID, ok := idMap[oldID]
		if !ok || newID <= 0 {
			return "@" + title
		}
		if newID == oldID {
			return tok
		}
		return fmt.Sprintf("[[entry:%d%s", newID, tok[pipeIdx:])
	})
}

// FormatEntryMentionsReadable converts single-line [[entry:<id>|<title>]] tokens to readable "「<title>」" text for external Markdown exports.
func FormatEntryMentionsReadable(text string) string {
	if !strings.Contains(text, "[[entry:") {
		return text
	}
	return singleLineEntryMentionPattern.ReplaceAllStringFunc(text, func(tok string) string {
		m := singleLineEntryMentionPattern.FindStringSubmatch(tok)
		if len(m) < 3 {
			return tok
		}
		id := m[1]
		var b strings.Builder
		b.Grow(len(m[2]))
		for _, r := range m[2] {
			if r < 0x20 || r == 0x7f {
				b.WriteByte(' ')
				continue
			}
			b.WriteRune(r)
		}
		title := strings.Join(strings.Fields(b.String()), " ")
		if title == "" {
			return "「文章 #" + id + "」"
		}
		return "「" + title + "」"
	})
}

func formatMentionExcerpt(content string, maxRunes int) string {
	trimmed := strings.TrimSpace(content)
	if len([]rune(trimmed)) <= maxRunes {
		return trimmed
	}
	cut := truncateRunes(trimmed, maxRunes)
	lastOpen := strings.LastIndex(cut, "[[entry:")
	lastClose := strings.LastIndex(cut, "]]")
	if lastOpen >= 0 && lastOpen > lastClose {
		cut = strings.TrimSpace(cut[:lastOpen])
		if cut != "" {
			return cut + "…"
		}
		return ""
	}
	return cut
}

// SyncCommentEntryMentionsTx synchronizes mention-type entry_links for a single annotation comment inside tx.
func SyncCommentEntryMentionsTx(ctx context.Context, tx *sql.Tx, userID, sourceEntryID, annotationID, commentID int64, content string) error {
	if userID <= 0 || sourceEntryID <= 0 || commentID <= 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM entry_links
		WHERE user_id = ? AND relation_type = 'mention' AND comment_id = ?
	`, userID, commentID); err != nil {
		return err
	}

	targetIDs := ParseEntryMentionIDs(content)
	if len(targetIDs) == 0 {
		return nil
	}
	excerpt := formatMentionExcerpt(content, 160)
	for _, targetID := range targetIDs {
		if targetID == sourceEntryID {
			continue
		}
		var owned int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, targetID, userID).Scan(&owned)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO entry_links(user_id, source_entry_id, target_entry_id, relation_type, annotation_id, comment_id, note)
			VALUES (?, ?, ?, 'mention', ?, ?, ?)
		`, userID, sourceEntryID, targetID, annotationID, commentID, excerpt); err != nil {
			return err
		}
	}
	return nil
}

// ListEntryLinks returns outgoing links and incoming backlinks for entryID owned by userID.
func (s *Store) ListEntryLinks(ctx context.Context, userID, entryID int64) (*EntryLinksResult, error) {
	if userID <= 0 || entryID <= 0 {
		return nil, sql.ErrNoRows
	}
	var owned int
	if err := s.readDB().QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, entryID, userID).Scan(&owned); err != nil {
		return nil, err
	}

	res := &EntryLinksResult{
		Outgoing: []EntryLink{},
		Incoming: []EntryLink{},
	}

	outRows, err := s.readDB().QueryContext(ctx, `
		SELECT l.id, l.user_id, l.source_entry_id, l.target_entry_id, l.relation_type,
		       l.annotation_id, l.comment_id, l.note, l.created_at,
		       e.id, e.title, COALESCE(f.title, e.feed_title_snapshot, ''), e.published_at
		FROM entry_links l
		JOIN entries e ON e.id = l.target_entry_id AND e.user_id = l.user_id
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE l.user_id = ? AND l.source_entry_id = ?
		ORDER BY (l.relation_type = 'manual') DESC, l.created_at DESC, l.id DESC
	`, userID, entryID)
	if err != nil {
		return nil, err
	}
	for outRows.Next() {
		item, scanErr := scanEntryLinkWithPeer(outRows)
		if scanErr != nil {
			outRows.Close()
			return nil, scanErr
		}
		res.Outgoing = append(res.Outgoing, item)
	}
	outRows.Close()
	if err := outRows.Err(); err != nil {
		return nil, err
	}

	inRows, err := s.readDB().QueryContext(ctx, `
		SELECT l.id, l.user_id, l.source_entry_id, l.target_entry_id, l.relation_type,
		       l.annotation_id, l.comment_id, l.note, l.created_at,
		       e.id, e.title, COALESCE(f.title, e.feed_title_snapshot, ''), e.published_at
		FROM entry_links l
		JOIN entries e ON e.id = l.source_entry_id AND e.user_id = l.user_id
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE l.user_id = ? AND l.target_entry_id = ?
		ORDER BY l.created_at DESC, l.id DESC
	`, userID, entryID)
	if err != nil {
		return nil, err
	}
	for inRows.Next() {
		item, scanErr := scanEntryLinkWithPeer(inRows)
		if scanErr != nil {
			inRows.Close()
			return nil, scanErr
		}
		res.Incoming = append(res.Incoming, item)
	}
	inRows.Close()
	if err := inRows.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

// CreateManualEntryLink creates or updates a manual link between two entries owned by userID.
func (s *Store) CreateManualEntryLink(ctx context.Context, userID, sourceEntryID, targetEntryID int64, note string) (*EntryLink, error) {
	if userID <= 0 || sourceEntryID <= 0 || targetEntryID <= 0 {
		return nil, fmt.Errorf("%w: 无效的文章 ID", ErrInvalidEntryLink)
	}
	if sourceEntryID == targetEntryID {
		return nil, fmt.Errorf("%w: 不能将文章关联到自身", ErrInvalidEntryLink)
	}
	trimmedNote := strings.TrimSpace(note)
	if len([]rune(trimmedNote)) > 500 {
		return nil, fmt.Errorf("%w: 关联备注不能超过 500 字", ErrInvalidEntryLink)
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var srcOwned, dstOwned int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, sourceEntryID, userID).Scan(&srcOwned); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, targetEntryID, userID).Scan(&dstOwned); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO entry_links(user_id, source_entry_id, target_entry_id, relation_type, note)
		VALUES (?, ?, ?, 'manual', ?)
		ON CONFLICT(user_id, source_entry_id, target_entry_id) WHERE relation_type = 'manual'
		DO UPDATE SET note = excluded.note
	`, userID, sourceEntryID, targetEntryID, trimmedNote); err != nil {
		return nil, err
	}

	item, err := scanEntryLinkRow(tx.QueryRowContext(ctx, `
		SELECT l.id, l.user_id, l.source_entry_id, l.target_entry_id, l.relation_type,
		       l.annotation_id, l.comment_id, l.note, l.created_at,
		       e.id, e.title, COALESCE(f.title, e.feed_title_snapshot, ''), e.published_at
		FROM entry_links l
		JOIN entries e ON e.id = l.target_entry_id AND e.user_id = l.user_id
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE l.user_id = ? AND l.source_entry_id = ? AND l.target_entry_id = ? AND l.relation_type = 'manual'
	`, userID, sourceEntryID, targetEntryID))
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &item, nil
}

// DeleteManualEntryLink removes a manual entry link owned by userID.
func (s *Store) DeleteManualEntryLink(ctx context.Context, userID, sourceEntryID, linkID int64) error {
	if userID <= 0 || sourceEntryID <= 0 || linkID <= 0 {
		return sql.ErrNoRows
	}
	res, err := s.DB.ExecContext(ctx, `
		DELETE FROM entry_links
		WHERE id = ? AND user_id = ? AND source_entry_id = ? AND relation_type = 'manual'
	`, linkID, userID, sourceEntryID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ListAllManualEntryLinksForUser returns all manual entry links owned by userID for portable archive export.
func (s *Store) ListAllManualEntryLinksForUser(ctx context.Context, userID int64) ([]EntryLink, error) {
	if userID <= 0 {
		return []EntryLink{}, nil
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id, user_id, source_entry_id, target_entry_id, relation_type, note, created_at
		FROM entry_links
		WHERE user_id = ? AND relation_type = 'manual'
		ORDER BY id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EntryLink{}
	for rows.Next() {
		var l EntryLink
		if err := rows.Scan(&l.ID, &l.UserID, &l.SourceEntryID, &l.TargetEntryID, &l.RelationType, &l.Note, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func scanEntryLinkWithPeer(rows *sql.Rows) (EntryLink, error) {
	return scanEntryLinkRow(rows)
}

func scanEntryLinkRow(scanner interface{ Scan(dest ...any) error }) (EntryLink, error) {
	var item EntryLink
	var annID, commID sql.NullInt64
	var pubAt sql.NullTime
	if err := scanner.Scan(
		&item.ID, &item.UserID, &item.SourceEntryID, &item.TargetEntryID, &item.RelationType,
		&annID, &commID, &item.Note, &item.CreatedAt,
		&item.PeerEntryID, &item.PeerTitle, &item.PeerFeedTitle, &pubAt,
	); err != nil {
		return EntryLink{}, err
	}
	if annID.Valid {
		v := annID.Int64
		item.AnnotationID = &v
	}
	if commID.Valid {
		v := commID.Int64
		item.CommentID = &v
	}
	if pubAt.Valid {
		t := pubAt.Time
		item.PeerPublishedAt = &t
	}
	return item, nil
}
