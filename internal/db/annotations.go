package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrInvalidAnnotation = errors.New("invalid annotation input")

// AnnotationComment represents a single comment/note entry in an annotation's chronological timeline.
type AnnotationComment struct {
	ID           int64     `json:"id"`
	UserID       int64     `json:"user_id"`
	AnnotationID int64     `json:"annotation_id"`
	Content      string    `json:"content"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// EntryAnnotation represents a user highlight and optional note attached to an article.
type EntryAnnotation struct {
	ID            int64               `json:"id"`
	UserID        int64               `json:"user_id"`
	EntryID       int64               `json:"entry_id"`
	ViewMode      string              `json:"view_mode"`
	QuoteText     string              `json:"quote_text"`
	PrefixContext string              `json:"prefix_context"`
	SuffixContext string              `json:"suffix_context"`
	Color         string              `json:"color"`
	Note          string              `json:"note"`
	Comments      []AnnotationComment `json:"comments"`
	SyncSeq       int64               `json:"sync_seq"`
	CreatedAt     time.Time           `json:"created_at"`
	UpdatedAt     time.Time           `json:"updated_at"`
}

// IsValidAnnotationColor reports whether c is one of the supported highlight colors.
func IsValidAnnotationColor(c string) bool {
	switch c {
	case "yellow", "green", "blue", "pink":
		return true
	default:
		return false
	}
}

// IsValidAnnotationViewMode reports whether m is a supported annotation view mode.
func IsValidAnnotationViewMode(m string) bool {
	return m == "feed" || m == "fulltext"
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}

func loadCommentsForAnnotationsQuery(ctx context.Context, q rowQuerier, annIDs []int64) (map[int64][]AnnotationComment, error) {
	result := make(map[int64][]AnnotationComment, len(annIDs))
	if len(annIDs) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(annIDs))
	args := make([]any, len(annIDs))
	for i, id := range annIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(`
		SELECT id, user_id, annotation_id, content, created_at, updated_at
		FROM entry_annotation_comments
		WHERE annotation_id IN (%s)
		ORDER BY id ASC
	`, strings.Join(placeholders, ","))
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c AnnotationComment
		if err := rows.Scan(&c.ID, &c.UserID, &c.AnnotationID, &c.Content, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		result[c.AnnotationID] = append(result[c.AnnotationID], c)
	}
	return result, rows.Err()
}

func attachComments(ctx context.Context, q rowQuerier, anns []EntryAnnotation) error {
	if len(anns) == 0 {
		return nil
	}
	ids := make([]int64, len(anns))
	for i := range anns {
		ids[i] = anns[i].ID
		anns[i].Comments = []AnnotationComment{}
	}
	cMap, err := loadCommentsForAnnotationsQuery(ctx, q, ids)
	if err != nil {
		return err
	}
	for i := range anns {
		if list, ok := cMap[anns[i].ID]; ok {
			anns[i].Comments = list
		}
	}
	return nil
}

func getAnnotationTx(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	rowQuerier
}, userID, annotationID int64) (*EntryAnnotation, error) {
	var out EntryAnnotation
	if err := q.QueryRowContext(ctx, `
		SELECT id, user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context, color, note, sync_seq, created_at, updated_at
		FROM entry_annotations
		WHERE id = ? AND user_id = ?
	`, annotationID, userID).Scan(
		&out.ID, &out.UserID, &out.EntryID, &out.ViewMode, &out.QuoteText,
		&out.PrefixContext, &out.SuffixContext, &out.Color, &out.Note, &out.SyncSeq, &out.CreatedAt, &out.UpdatedAt,
	); err != nil {
		return nil, err
	}
	out.Comments = []AnnotationComment{}
	cMap, err := loadCommentsForAnnotationsQuery(ctx, q, []int64{out.ID})
	if err != nil {
		return nil, err
	}
	if list, ok := cMap[out.ID]; ok {
		out.Comments = list
	}
	return &out, nil
}

// ListEntryAnnotations returns all highlights and notes for an entry owned by userID.
func (s *Store) ListEntryAnnotations(ctx context.Context, userID, entryID int64) ([]EntryAnnotation, error) {
	if userID <= 0 || entryID <= 0 {
		return nil, sql.ErrNoRows
	}
	var owned int
	if err := s.readDB().QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, entryID, userID).Scan(&owned); err != nil {
		return nil, err
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id, user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context, color, note, sync_seq, created_at, updated_at
		FROM entry_annotations
		WHERE user_id = ? AND entry_id = ?
		ORDER BY id ASC
	`, userID, entryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EntryAnnotation{}
	for rows.Next() {
		var a EntryAnnotation
		if err := rows.Scan(
			&a.ID, &a.UserID, &a.EntryID, &a.ViewMode, &a.QuoteText,
			&a.PrefixContext, &a.SuffixContext, &a.Color, &a.Note, &a.SyncSeq, &a.CreatedAt, &a.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := attachComments(ctx, s.readDB(), out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListAllAnnotationsForUser returns every annotation owned by userID, ordered by entry_id ASC, id ASC.
func (s *Store) ListAllAnnotationsForUser(ctx context.Context, userID int64) ([]EntryAnnotation, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("user_id is required")
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id, user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context, color, note, sync_seq, created_at, updated_at
		FROM entry_annotations
		WHERE user_id = ?
		ORDER BY entry_id ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EntryAnnotation{}
	for rows.Next() {
		var a EntryAnnotation
		if err := rows.Scan(
			&a.ID, &a.UserID, &a.EntryID, &a.ViewMode, &a.QuoteText,
			&a.PrefixContext, &a.SuffixContext, &a.Color, &a.Note, &a.SyncSeq, &a.CreatedAt, &a.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := attachComments(ctx, s.readDB(), out); err != nil {
		return nil, err
	}
	return out, nil
}

// EntryAnnotationItem enriches an annotation with parent entry and feed display metadata.
type EntryAnnotationItem struct {
	EntryAnnotation
	EntryTitle       string    `json:"entry_title"`
	EntryURL         string    `json:"entry_url"`
	EntryPublishedAt time.Time `json:"entry_published_at"`
	FeedID           int64     `json:"feed_id"`
	FeedTitle        string    `json:"feed_title"`
}

// CountUserAnnotations returns the total number of annotations owned by userID.
func (s *Store) CountUserAnnotations(ctx context.Context, userID int64) (int, error) {
	if userID <= 0 {
		return 0, nil
	}
	var count int
	err := s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entry_annotations WHERE user_id = ?`, userID).Scan(&count)
	return count, err
}

// ListUserAnnotations lists paginated cross-article highlights and notes owned by userID with optional text search.
func (s *Store) ListUserAnnotations(ctx context.Context, userID int64, query string, limit, offset int) ([]EntryAnnotationItem, int, error) {
	if userID <= 0 {
		return nil, 0, fmt.Errorf("user_id is required")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	where := []string{"a.user_id = ?"}
	args := []any{userID}
	q := strings.TrimSpace(query)
	if q != "" {
		like := "%" + escapeLike(q) + "%"
		where = append(where, `(a.quote_text LIKE ? ESCAPE '\' OR a.note LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM entry_annotation_comments c WHERE c.annotation_id = a.id AND c.content LIKE ? ESCAPE '\') OR e.title LIKE ? ESCAPE '\' OR COALESCE(f.title, NULLIF(e.feed_title_snapshot, ''), '') LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like, like)
	}
	whereClause := "WHERE " + strings.Join(where, " AND ")

	var total int
	countSQL := fmt.Sprintf(`
		SELECT COUNT(*)
		FROM entry_annotations a
		JOIN entries e ON e.id = a.entry_id AND e.user_id = a.user_id
		LEFT JOIN feeds f ON f.id = e.feed_id
		%s
	`, whereClause)
	if err := s.readDB().QueryRowContext(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	listSQL := fmt.Sprintf(`
		SELECT a.id, a.user_id, a.entry_id, a.view_mode, a.quote_text, a.prefix_context, a.suffix_context, a.color, a.note, a.sync_seq, a.created_at, a.updated_at,
		       e.title, e.url, e.published_at, COALESCE(e.feed_id, 0),
		       COALESCE(f.title, NULLIF(e.feed_title_snapshot, ''), '已归档订阅源')
		FROM entry_annotations a
		JOIN entries e ON e.id = a.entry_id AND e.user_id = a.user_id
		LEFT JOIN feeds f ON f.id = e.feed_id
		%s
		ORDER BY a.updated_at DESC, a.id DESC
		LIMIT ? OFFSET ?
	`, whereClause)
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.readDB().QueryContext(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []EntryAnnotationItem{}
	for rows.Next() {
		var item EntryAnnotationItem
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.EntryID, &item.ViewMode, &item.QuoteText,
			&item.PrefixContext, &item.SuffixContext, &item.Color, &item.Note, &item.SyncSeq, &item.CreatedAt, &item.UpdatedAt,
			&item.EntryTitle, &item.EntryURL, &item.EntryPublishedAt, &item.FeedID, &item.FeedTitle,
		); err != nil {
			return nil, 0, err
		}
		item.Comments = []AnnotationComment{}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(out) > 0 {
		ids := make([]int64, len(out))
		for i := range out {
			ids[i] = out[i].ID
		}
		cMap, cErr := loadCommentsForAnnotationsQuery(ctx, s.readDB(), ids)
		if cErr != nil {
			return nil, 0, cErr
		}
		for i := range out {
			if list, ok := cMap[out[i].ID]; ok {
				out[i].Comments = list
			}
		}
	}
	return out, total, nil
}

func loadCommentsForAnnotationsForUser(ctx context.Context, q rowQuerier, userID int64, annIDs []int64) (map[int64][]AnnotationComment, error) {
	result := make(map[int64][]AnnotationComment, len(annIDs))
	if userID <= 0 || len(annIDs) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(annIDs))
	args := make([]any, 0, len(annIDs)+1)
	args = append(args, userID)
	for i, id := range annIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	query := fmt.Sprintf(`
		SELECT id, user_id, annotation_id, content, created_at, updated_at
		FROM entry_annotation_comments
		WHERE user_id = ? AND annotation_id IN (%s)
		ORDER BY id ASC
	`, strings.Join(placeholders, ","))
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c AnnotationComment
		if err := rows.Scan(&c.ID, &c.UserID, &c.AnnotationID, &c.Content, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		result[c.AnnotationID] = append(result[c.AnnotationID], c)
	}
	return result, rows.Err()
}

// ListUserAnnotationIDsForExport snapshots up to limit matching annotation IDs in descending (updated_at, id) order
// without running a redundant COUNT(*), preventing OFFSET drift across concurrent writes.
func (s *Store) ListUserAnnotationIDsForExport(ctx context.Context, userID int64, query string, limit int) ([]int64, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("user_id is required")
	}
	if limit <= 0 {
		return []int64{}, nil
	}
	where := []string{"a.user_id = ?"}
	args := []any{userID}
	q := strings.TrimSpace(query)
	if q != "" {
		like := "%" + escapeLike(q) + "%"
		where = append(where, `(a.quote_text LIKE ? ESCAPE '\' OR a.note LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM entry_annotation_comments c WHERE c.annotation_id = a.id AND c.user_id = a.user_id AND c.content LIKE ? ESCAPE '\') OR e.title LIKE ? ESCAPE '\' OR COALESCE(f.title, NULLIF(e.feed_title_snapshot, ''), '') LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like, like)
	}
	sqlStr := fmt.Sprintf(`
		SELECT a.id
		FROM entry_annotations a
		JOIN entries e ON e.id = a.entry_id AND e.user_id = a.user_id
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE %s
		ORDER BY a.updated_at DESC, a.id DESC
		LIMIT ?
	`, strings.Join(where, " AND "))
	args = append(args, limit)
	rows, err := s.readDB().QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0, min(limit, 64))
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// GetUserAnnotationsByIDs loads annotation items owned by userID for the given snapshot IDs,
// preserving the caller's ID order and silently skipping concurrently deleted rows.
func (s *Store) GetUserAnnotationsByIDs(ctx context.Context, userID int64, ids []int64) ([]EntryAnnotationItem, error) {
	if userID <= 0 || len(ids) == 0 {
		return []EntryAnnotationItem{}, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, userID)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	listSQL := fmt.Sprintf(`
		SELECT a.id, a.user_id, a.entry_id, a.view_mode, a.quote_text, a.prefix_context, a.suffix_context, a.color, a.note, a.sync_seq, a.created_at, a.updated_at,
		       e.title, e.url, e.published_at, COALESCE(e.feed_id, 0),
		       COALESCE(f.title, NULLIF(e.feed_title_snapshot, ''), '低噪订阅源')
		FROM entry_annotations a
		JOIN entries e ON e.id = a.entry_id AND e.user_id = a.user_id
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE a.user_id = ? AND a.id IN (%s)
	`, strings.Join(placeholders, ","))
	rows, err := s.readDB().QueryContext(ctx, listSQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byID := make(map[int64]EntryAnnotationItem, len(ids))
	for rows.Next() {
		var item EntryAnnotationItem
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.EntryID, &item.ViewMode, &item.QuoteText,
			&item.PrefixContext, &item.SuffixContext, &item.Color, &item.Note, &item.SyncSeq, &item.CreatedAt, &item.UpdatedAt,
			&item.EntryTitle, &item.EntryURL, &item.EntryPublishedAt, &item.FeedID, &item.FeedTitle,
		); err != nil {
			return nil, err
		}
		item.Comments = []AnnotationComment{}
		byID[item.ID] = item
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]EntryAnnotationItem, 0, len(byID))
	presentIDs := make([]int64, 0, len(byID))
	for _, id := range ids {
		if item, ok := byID[id]; ok {
			out = append(out, item)
			presentIDs = append(presentIDs, id)
		}
	}
	if len(presentIDs) > 0 {
		cMap, cErr := loadCommentsForAnnotationsForUser(ctx, s.readDB(), userID, presentIDs)
		if cErr != nil {
			return nil, cErr
		}
		for i := range out {
			if list, ok := cMap[out[i].ID]; ok {
				out[i].Comments = list
			}
		}
	}
	return out, nil
}

// CreateEntryAnnotation stores a new highlight/note for an entry owned by userID and advances sync_seq.
func (s *Store) CreateEntryAnnotation(ctx context.Context, userID, entryID int64, input EntryAnnotation) (*EntryAnnotation, error) {
	if userID <= 0 || entryID <= 0 {
		return nil, sql.ErrNoRows
	}
	quote := strings.TrimSpace(input.QuoteText)
	if quote == "" || len([]rune(quote)) > 4000 {
		return nil, fmt.Errorf("%w: 划线文本不能为空且不能超过 4000 字", ErrInvalidAnnotation)
	}
	note := strings.TrimSpace(input.Note)
	if len([]rune(note)) > 8000 {
		return nil, fmt.Errorf("%w: 笔记内容不能超过 8000 字", ErrInvalidAnnotation)
	}
	viewMode := strings.TrimSpace(input.ViewMode)
	if viewMode == "" {
		viewMode = "feed"
	}
	if !IsValidAnnotationViewMode(viewMode) {
		return nil, fmt.Errorf("%w: invalid view_mode %q", ErrInvalidAnnotation, viewMode)
	}
	color := strings.TrimSpace(input.Color)
	if color == "" {
		color = "yellow"
	}
	if !IsValidAnnotationColor(color) {
		return nil, fmt.Errorf("%w: invalid color %q", ErrInvalidAnnotation, color)
	}
	prefix := truncateRunes(input.PrefixContext, 200)
	suffix := truncateRunes(input.SuffixContext, 200)

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var owned int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, entryID, userID).Scan(&owned); err != nil {
		return nil, err
	}

	annSeq, err := NextSyncSeqTx(ctx, tx, 1)
	if err != nil {
		return nil, err
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO entry_annotations(user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context, color, note, sync_seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, userID, entryID, viewMode, quote, prefix, suffix, color, note, annSeq)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()

	if note != "" {
		cRes, err := tx.ExecContext(ctx, `
			INSERT INTO entry_annotation_comments(user_id, annotation_id, content)
			VALUES (?, ?, ?)
		`, userID, id, note)
		if err != nil {
			return nil, err
		}
		commentID, _ := cRes.LastInsertId()
		if err := SyncCommentEntryMentionsTx(ctx, tx, userID, entryID, id, commentID, note); err != nil {
			return nil, err
		}
	}

	if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
		return nil, err
	}

	out, err := getAnnotationTx(ctx, tx, userID, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateEntryAnnotation updates color and/or note on an annotation owned by userID.
func (s *Store) UpdateEntryAnnotation(ctx context.Context, userID, annotationID int64, color *string, note *string) (*EntryAnnotation, error) {
	if userID <= 0 || annotationID <= 0 {
		return nil, sql.ErrNoRows
	}
	if color != nil {
		c := strings.TrimSpace(*color)
		if !IsValidAnnotationColor(c) {
			return nil, fmt.Errorf("%w: invalid color %q", ErrInvalidAnnotation, c)
		}
	}
	if note != nil && len([]rune(strings.TrimSpace(*note))) > 8000 {
		return nil, fmt.Errorf("%w: 笔记内容不能超过 8000 字", ErrInvalidAnnotation)
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var entryID int64
	var curColor, curNote string
	if err := tx.QueryRowContext(ctx, `
		SELECT entry_id, color, note FROM entry_annotations WHERE id = ? AND user_id = ?
	`, annotationID, userID).Scan(&entryID, &curColor, &curNote); err != nil {
		return nil, err
	}

	nextColor := curColor
	if color != nil {
		nextColor = strings.TrimSpace(*color)
	}
	nextNote := curNote
	if note != nil {
		nextNote = strings.TrimSpace(*note)
	}

	annSeq, err := NextSyncSeqTx(ctx, tx, 1)
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE entry_annotations
		SET color = ?, note = ?, sync_seq = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ?
	`, nextColor, nextNote, annSeq, annotationID, userID); err != nil {
		return nil, err
	}

	if note != nil {
		var latestCommentID int64
		qErr := tx.QueryRowContext(ctx, `
			SELECT id FROM entry_annotation_comments WHERE annotation_id = ? AND user_id = ? ORDER BY id DESC LIMIT 1
		`, annotationID, userID).Scan(&latestCommentID)
		if nextNote == "" {
			if qErr == nil {
				if _, err := tx.ExecContext(ctx, `DELETE FROM entry_annotation_comments WHERE id = ? AND user_id = ?`, latestCommentID, userID); err != nil {
					return nil, err
				}
				var remainingNote string
				remErr := tx.QueryRowContext(ctx, `
					SELECT content FROM entry_annotation_comments WHERE annotation_id = ? AND user_id = ? ORDER BY id DESC LIMIT 1
				`, annotationID, userID).Scan(&remainingNote)
				if remErr == nil && remainingNote != "" {
					if _, err := tx.ExecContext(ctx, `UPDATE entry_annotations SET note = ? WHERE id = ? AND user_id = ?`, remainingNote, annotationID, userID); err != nil {
						return nil, err
					}
				} else if remErr != nil && !errors.Is(remErr, sql.ErrNoRows) {
					return nil, remErr
				}
			} else if !errors.Is(qErr, sql.ErrNoRows) {
				return nil, qErr
			}
		} else if errors.Is(qErr, sql.ErrNoRows) {
			cRes, err := tx.ExecContext(ctx, `
				INSERT INTO entry_annotation_comments(user_id, annotation_id, content)
				VALUES (?, ?, ?)
			`, userID, annotationID, nextNote)
			if err != nil {
				return nil, err
			}
			newCommentID, _ := cRes.LastInsertId()
			if err := SyncCommentEntryMentionsTx(ctx, tx, userID, entryID, annotationID, newCommentID, nextNote); err != nil {
				return nil, err
			}
		} else if qErr != nil {
			return nil, qErr
		} else if nextNote != curNote {
			if _, err := tx.ExecContext(ctx, `
				UPDATE entry_annotation_comments SET content = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?
			`, nextNote, latestCommentID, userID); err != nil {
				return nil, err
			}
			if err := SyncCommentEntryMentionsTx(ctx, tx, userID, entryID, annotationID, latestCommentID, nextNote); err != nil {
				return nil, err
			}
		}
	}

	if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
		return nil, err
	}

	out, err := getAnnotationTx(ctx, tx, userID, annotationID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateAnnotationComment appends a new chronological note/comment to an annotation and syncs its summary note.
func (s *Store) CreateAnnotationComment(ctx context.Context, userID, annotationID int64, content string) (*EntryAnnotation, error) {
	if userID <= 0 || annotationID <= 0 {
		return nil, sql.ErrNoRows
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || len([]rune(trimmed)) > 8000 {
		return nil, fmt.Errorf("%w: 笔记内容不能为空且不能超过 8000 字", ErrInvalidAnnotation)
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var entryID int64
	if err := tx.QueryRowContext(ctx, `SELECT entry_id FROM entry_annotations WHERE id = ? AND user_id = ?`, annotationID, userID).Scan(&entryID); err != nil {
		return nil, err
	}

	cRes, err := tx.ExecContext(ctx, `
		INSERT INTO entry_annotation_comments(user_id, annotation_id, content)
		VALUES (?, ?, ?)
	`, userID, annotationID, trimmed)
	if err != nil {
		return nil, err
	}
	commentID, _ := cRes.LastInsertId()
	if err := SyncCommentEntryMentionsTx(ctx, tx, userID, entryID, annotationID, commentID, trimmed); err != nil {
		return nil, err
	}

	annSeq, err := NextSyncSeqTx(ctx, tx, 1)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE entry_annotations SET note = ?, sync_seq = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?
	`, trimmed, annSeq, annotationID, userID); err != nil {
		return nil, err
	}
	if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
		return nil, err
	}

	out, err := getAnnotationTx(ctx, tx, userID, annotationID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateAnnotationComment edits an existing comment on annotationID owned by userID and refreshes the annotation summary note.
func (s *Store) UpdateAnnotationComment(ctx context.Context, userID, annotationID, commentID int64, content string) (*EntryAnnotation, error) {
	if userID <= 0 || annotationID <= 0 || commentID <= 0 {
		return nil, sql.ErrNoRows
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || len([]rune(trimmed)) > 8000 {
		return nil, fmt.Errorf("%w: 笔记内容不能为空且不能超过 8000 字", ErrInvalidAnnotation)
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var entryID int64
	if err := tx.QueryRowContext(ctx, `
		SELECT a.entry_id
		FROM entry_annotation_comments c
		JOIN entry_annotations a ON a.id = c.annotation_id
		WHERE c.id = ? AND c.annotation_id = ? AND c.user_id = ? AND a.user_id = ?
	`, commentID, annotationID, userID, userID).Scan(&entryID); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE entry_annotation_comments SET content = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND annotation_id = ? AND user_id = ?
	`, trimmed, commentID, annotationID, userID); err != nil {
		return nil, err
	}
	if err := SyncCommentEntryMentionsTx(ctx, tx, userID, entryID, annotationID, commentID, trimmed); err != nil {
		return nil, err
	}

	var latestNote string
	if err := tx.QueryRowContext(ctx, `
		SELECT content FROM entry_annotation_comments WHERE annotation_id = ? AND user_id = ? ORDER BY id DESC LIMIT 1
	`, annotationID, userID).Scan(&latestNote); err != nil {
		return nil, err
	}

	annSeq, err := NextSyncSeqTx(ctx, tx, 1)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE entry_annotations SET note = ?, sync_seq = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?
	`, latestNote, annSeq, annotationID, userID); err != nil {
		return nil, err
	}
	if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
		return nil, err
	}

	out, err := getAnnotationTx(ctx, tx, userID, annotationID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteAnnotationComment removes a comment on annotationID owned by userID and recalculates the summary note.
func (s *Store) DeleteAnnotationComment(ctx context.Context, userID, annotationID, commentID int64) (*EntryAnnotation, error) {
	if userID <= 0 || annotationID <= 0 || commentID <= 0 {
		return nil, sql.ErrNoRows
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var entryID int64
	if err := tx.QueryRowContext(ctx, `
		SELECT a.entry_id
		FROM entry_annotation_comments c
		JOIN entry_annotations a ON a.id = c.annotation_id
		WHERE c.id = ? AND c.annotation_id = ? AND c.user_id = ? AND a.user_id = ?
	`, commentID, annotationID, userID, userID).Scan(&entryID); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM entry_annotation_comments WHERE id = ? AND annotation_id = ? AND user_id = ?
	`, commentID, annotationID, userID); err != nil {
		return nil, err
	}

	var latestNote string
	err = tx.QueryRowContext(ctx, `
		SELECT content FROM entry_annotation_comments WHERE annotation_id = ? AND user_id = ? ORDER BY id DESC LIMIT 1
	`, annotationID, userID).Scan(&latestNote)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	annSeq, err := NextSyncSeqTx(ctx, tx, 1)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE entry_annotations SET note = ?, sync_seq = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?
	`, latestNote, annSeq, annotationID, userID); err != nil {
		return nil, err
	}
	if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
		return nil, err
	}

	out, err := getAnnotationTx(ctx, tx, userID, annotationID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteEntryAnnotation deletes an annotation owned by userID and touches the parent entry sync_seq.
func (s *Store) DeleteEntryAnnotation(ctx context.Context, userID, annotationID int64) error {
	if userID <= 0 || annotationID <= 0 {
		return sql.ErrNoRows
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var entryID int64
	if err := tx.QueryRowContext(ctx, `
		SELECT entry_id FROM entry_annotations WHERE id = ? AND user_id = ?
	`, annotationID, userID).Scan(&entryID); err != nil {
		return err
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM entry_annotations WHERE id = ? AND user_id = ?`, annotationID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	if _, err := RecordDeletedAnnotationsTx(ctx, tx, userID, []int64{annotationID}); err != nil {
		return err
	}
	if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordDeletedAnnotationsTx inserts deletion tombstones for annotations with monotonically increasing sync_seq.
func RecordDeletedAnnotationsTx(ctx context.Context, tx *sql.Tx, userID int64, annotationIDs []int64) (int64, error) {
	if userID <= 0 || len(annotationIDs) == 0 {
		return 0, nil
	}
	firstSeq, err := NextSyncSeqTx(ctx, tx, int64(len(annotationIDs)))
	if err != nil {
		return 0, err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO deleted_annotations(user_id, annotation_id, sync_seq, deleted_at)
		VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, annotation_id) DO UPDATE SET sync_seq = excluded.sync_seq, deleted_at = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	var lastSeq int64
	for i, aid := range annotationIDs {
		seq := firstSeq + int64(i)
		if _, err := stmt.ExecContext(ctx, userID, aid, seq); err != nil {
			return 0, err
		}
		lastSeq = seq
	}
	return lastSeq, nil
}
