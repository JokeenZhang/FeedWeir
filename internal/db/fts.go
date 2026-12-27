package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
)

// RepairFTSIndex reconciles orphan or missing entries_fts rows in bounded batches.
func (s *Store) RepairFTSIndex(ctx context.Context, extractPlainText func(string) string) (repaired int, removedOrphans int, err error) {
	readTx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, err
	}
	var entryCount, ftsCount, hasMissing int
	if err := readTx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries`).Scan(&entryCount); err != nil {
		_ = readTx.Rollback()
		return 0, 0, err
	}
	if err := readTx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries_fts`).Scan(&ftsCount); err != nil {
		_ = readTx.Rollback()
		return 0, 0, err
	}
	if err := readTx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM entries e LEFT JOIN entries_fts f ON f.rowid = e.id WHERE f.rowid IS NULL)`).Scan(&hasMissing); err != nil {
		_ = readTx.Rollback()
		return 0, 0, err
	}
	if entryCount == ftsCount && hasMissing == 0 {
		_ = readTx.Rollback()
		return 0, 0, nil
	}

	var missingIDs []int64
	if hasMissing != 0 {
		rows, qErr := readTx.QueryContext(ctx, `
			SELECT e.id FROM entries e
			LEFT JOIN entries_fts f ON f.rowid = e.id
			WHERE f.rowid IS NULL
			ORDER BY e.id ASC
		`)
		if qErr != nil {
			_ = readTx.Rollback()
			return 0, 0, qErr
		}
		for rows.Next() {
			var id int64
			if scanErr := rows.Scan(&id); scanErr != nil {
				rows.Close()
				_ = readTx.Rollback()
				return 0, 0, scanErr
			}
			missingIDs = append(missingIDs, id)
		}
		if rowsErr := rows.Err(); rowsErr != nil {
			rows.Close()
			_ = readTx.Rollback()
			return 0, 0, rowsErr
		}
		rows.Close()
	}
	_ = readTx.Rollback()

	if res, dErr := s.DB.ExecContext(ctx, `DELETE FROM entries_fts WHERE NOT EXISTS (SELECT 1 FROM entries e WHERE e.id = entries_fts.rowid)`); dErr != nil {
		return 0, 0, dErr
	} else {
		n, _ := res.RowsAffected()
		removedOrphans = int(n)
	}

	const batchSize = 100
	for start := 0; start < len(missingIDs); start += batchSize {
		if ctx.Err() != nil {
			return repaired, removedOrphans, ctx.Err()
		}
		end := start + batchSize
		if end > len(missingIDs) {
			end = len(missingIDs)
		}
		tx, txErr := s.DB.BeginTx(ctx, nil)
		if txErr != nil {
			return repaired, removedOrphans, txErr
		}
		for _, id := range missingIDs[start:end] {
			var title, summary, contentHTML, fulltextHTML string
			if qErr := tx.QueryRowContext(ctx,
				`SELECT title, summary, content_html, fulltext_html FROM entries WHERE id = ?`,
				id,
			).Scan(&title, &summary, &contentHTML, &fulltextHTML); qErr != nil {
				if errors.Is(qErr, sql.ErrNoRows) {
					continue
				}
				_ = tx.Rollback()
				return repaired, removedOrphans, qErr
			}
			contentText := contentHTML
			fulltextText := fulltextHTML
			if extractPlainText != nil {
				contentText = extractPlainText(contentHTML)
				fulltextText = extractPlainText(fulltextHTML)
			}
			if fErr := SyncEntryFTSTx(ctx, tx, id, title, summary, contentText, fulltextText); fErr != nil {
				_ = tx.Rollback()
				return repaired, removedOrphans, fErr
			}
			repaired++
		}
		if cErr := tx.Commit(); cErr != nil {
			return repaired, removedOrphans, cErr
		}
	}
	return repaired, removedOrphans, nil
}

// SyncEntryFTSTx updates the FTS5 index row for an entry inside an existing transaction.
func SyncEntryFTSTx(ctx context.Context, tx *sql.Tx, entryID int64, title, summary, contentText, fulltextText string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM entries_fts WHERE rowid = ?`, entryID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO entries_fts(rowid, title, summary, content_text, fulltext_text) VALUES (?, ?, ?, ?, ?)`,
		entryID, title, summary, contentText, fulltextText,
	)
	return err
}

// SyncEntryFTS updates the FTS5 index row for an entry atomically.
func (s *Store) SyncEntryFTS(ctx context.Context, entryID int64, title, summary, contentText, fulltextText string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := SyncEntryFTSTx(ctx, tx, entryID, title, summary, contentText, fulltextText); err != nil {
		return err
	}
	return tx.Commit()
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			return true
		}
	}
	return false
}

// BuildEntrySearchWhereClause builds an AND-combined SQL WHERE predicate (aliasing entries as e)
// that supports multi-keyword CJK substring matching while using FTS5 for non-CJK tokens to avoid
// matching raw HTML tags/attributes in content_html and fulltext_html.
func BuildEntrySearchWhereClause(rawQuery string) (string, []any) {
	// Allow up to 16 tokens in SQL filtering while snippet highlighting keeps its 5-token cap.
	tokens := extractSearchQueryTokensLimit(rawQuery, 16)
	if len(tokens) == 0 {
		return "", nil
	}
	clauses := make([]string, 0, len(tokens))
	args := make([]any, 0, len(tokens)*4)
	for _, tok := range tokens {
		like := "%" + escapeLike(tok) + "%"
		if containsCJK(tok) {
			clauses = append(clauses, `(e.title LIKE ? ESCAPE '\' OR e.summary LIKE ? ESCAPE '\' OR e.content_html LIKE ? ESCAPE '\' OR e.fulltext_html LIKE ? ESCAPE '\')`)
			args = append(args, like, like, like, like)
			continue
		}
		if ftsExpr := buildFTSQuery(tok); ftsExpr != "" {
			clauses = append(clauses, `(e.id IN (SELECT rowid FROM entries_fts WHERE entries_fts MATCH ?) OR e.title LIKE ? ESCAPE '\' OR e.summary LIKE ? ESCAPE '\')`)
			args = append(args, ftsExpr, like, like)
		} else {
			clauses = append(clauses, `(e.title LIKE ? ESCAPE '\' OR e.summary LIKE ? ESCAPE '\')`)
			args = append(args, like, like)
		}
	}
	return "(" + strings.Join(clauses, " AND ") + ")", args
}

func buildFTSQuery(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	var quoted []string
	for _, f := range fields {
		clean := strings.ReplaceAll(f, `"`, "")
		if clean != "" {
			quoted = append(quoted, `"`+clean+`"`)
		}
	}
	return strings.Join(quoted, " ")
}
