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

// EntryAnnotation represents a user highlight and optional note attached to an article.
type EntryAnnotation struct {
	ID            int64     `json:"id"`
	UserID        int64     `json:"user_id"`
	EntryID       int64     `json:"entry_id"`
	ViewMode      string    `json:"view_mode"`
	QuoteText     string    `json:"quote_text"`
	PrefixContext string    `json:"prefix_context"`
	SuffixContext string    `json:"suffix_context"`
	Color         string    `json:"color"`
	Note          string    `json:"note"`
	SyncSeq       int64     `json:"sync_seq"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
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

// ListEntryAnnotations returns all highlights and notes for an entry owned by userID.
func (s *Store) ListEntryAnnotations(ctx context.Context, userID, entryID int64) ([]EntryAnnotation, error) {
	if userID <= 0 || entryID <= 0 {
		return nil, sql.ErrNoRows
	}
	var owned int
	if err := s.DB.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, entryID, userID).Scan(&owned); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `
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
	return out, rows.Err()
}

// ListAllAnnotationsForUser returns every annotation owned by userID, ordered by entry_id ASC, id ASC.
func (s *Store) ListAllAnnotationsForUser(ctx context.Context, userID int64) ([]EntryAnnotation, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("user_id is required")
	}
	rows, err := s.DB.QueryContext(ctx, `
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
	return out, rows.Err()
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
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entry_annotations WHERE user_id = ?`, userID).Scan(&count)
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
		where = append(where, `(a.quote_text LIKE ? ESCAPE '\' OR a.note LIKE ? ESCAPE '\' OR e.title LIKE ? ESCAPE '\' OR COALESCE(f.title, NULLIF(e.feed_title_snapshot, ''), '') LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like)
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
	if err := s.DB.QueryRowContext(ctx, countSQL, args...).Scan(&total); err != nil {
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
	rows, err := s.DB.QueryContext(ctx, listSQL, listArgs...)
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
		out = append(out, item)
	}
	return out, total, rows.Err()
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

	if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
		return nil, err
	}

	var out EntryAnnotation
	if err := tx.QueryRowContext(ctx, `
		SELECT id, user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context, color, note, sync_seq, created_at, updated_at
		FROM entry_annotations
		WHERE id = ? AND user_id = ?
	`, id, userID).Scan(
		&out.ID, &out.UserID, &out.EntryID, &out.ViewMode, &out.QuoteText,
		&out.PrefixContext, &out.SuffixContext, &out.Color, &out.Note, &out.SyncSeq, &out.CreatedAt, &out.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &out, nil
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

	if _, err := TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
		return nil, err
	}

	var out EntryAnnotation
	if err := tx.QueryRowContext(ctx, `
		SELECT id, user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context, color, note, sync_seq, created_at, updated_at
		FROM entry_annotations
		WHERE id = ? AND user_id = ?
	`, annotationID, userID).Scan(
		&out.ID, &out.UserID, &out.EntryID, &out.ViewMode, &out.QuoteText,
		&out.PrefixContext, &out.SuffixContext, &out.Color, &out.Note, &out.SyncSeq, &out.CreatedAt, &out.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &out, nil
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
