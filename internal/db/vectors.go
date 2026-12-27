package db

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// ErrInvalidVector indicates a malformed or zero-norm embedding vector.
var ErrInvalidVector = errors.New("invalid embedding vector")

// SimilarEntry pairs an Entry summary with its cosine similarity score.
type SimilarEntry struct {
	Entry
	Score float64 `json:"score"`
}

// VectorStats summarizes a user's vector index coverage for the active model.
type VectorStats struct {
	Model             string `json:"model"`
	TotalEntries      int    `json:"total_entries"`
	IndexedEntries    int    `json:"indexed_entries"`
	OtherModelEntries int    `json:"other_model_entries"`
}

// EntryForEmbedding contains the fields needed to compute an article's embedding text and content hash.
type EntryForEmbedding struct {
	ID           int64
	UserID       int64
	Title        string
	FeedTitle    string
	Summary      string
	ContentHTML  string
	FulltextHTML string
	HasFulltext  bool
	ExistingHash string
	ExistingDims int
}

func (s *Store) ensureEntryEmbeddingsTable(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS entry_embeddings (
			entry_id INTEGER PRIMARY KEY REFERENCES entries(id) ON DELETE CASCADE,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			model TEXT NOT NULL,
			dims INTEGER NOT NULL,
			content_hash TEXT NOT NULL DEFAULT '',
			vector BLOB NOT NULL,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_entry_embeddings_user_model ON entry_embeddings(user_id, model, dims);
	`)
	return err
}

// NormalizeFloat32 returns a unit-length copy of vec suitable for dot-product cosine similarity.
func NormalizeFloat32(vec []float32) ([]float32, error) {
	if len(vec) == 0 {
		return nil, fmt.Errorf("%w: empty vector", ErrInvalidVector)
	}
	var sumSq float64
	for _, v := range vec {
		fv := float64(v)
		if math.IsNaN(fv) || math.IsInf(fv, 0) {
			return nil, fmt.Errorf("%w: vector contains NaN or Inf", ErrInvalidVector)
		}
		sumSq += fv * fv
	}
	norm := math.Sqrt(sumSq)
	if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		return nil, fmt.Errorf("%w: zero-norm vector", ErrInvalidVector)
	}
	out := make([]float32, len(vec))
	for i, v := range vec {
		out[i] = float32(float64(v) / norm)
	}
	return out, nil
}

// EncodeNormalizedFloat32 L2-normalizes vec and encodes it as little-endian IEEE 754 float32 bytes.
func EncodeNormalizedFloat32(vec []float32) ([]byte, error) {
	unit, err := NormalizeFloat32(vec)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, len(unit)*4)
	for i, v := range unit {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf, nil
}

// DecodeFloat32Vector decodes little-endian IEEE 754 float32 bytes into a float32 slice.
func DecodeFloat32Vector(blob []byte) ([]float32, error) {
	if len(blob) == 0 || len(blob)%4 != 0 {
		return nil, fmt.Errorf("%w: invalid byte length %d", ErrInvalidVector, len(blob))
	}
	n := len(blob) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:]))
	}
	return out, nil
}

// DotProductBytes computes the dot product between a little-endian float32 BLOB and a float32 query vector.
// Both inputs are expected to be unit-normalized so the result equals cosine similarity in [-1, 1].
func DotProductBytes(blob []byte, query []float32) float64 {
	if len(blob) != len(query)*4 {
		return -1
	}
	var sum float64
	for i, q := range query {
		v := math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:]))
		sum += float64(v) * float64(q)
	}
	return sum
}

// UpsertEntryEmbedding stores or updates the normalized vector for an entry owned by userID.
func (s *Store) UpsertEntryEmbedding(ctx context.Context, userID, entryID int64, model, contentHash string, vec []float32) error {
	if userID <= 0 || entryID <= 0 {
		return sql.ErrNoRows
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return fmt.Errorf("%w: model is required", ErrInvalidVector)
	}
	blob, err := EncodeNormalizedFloat32(vec)
	if err != nil {
		return err
	}

	var owned int
	if err := s.DB.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, entryID, userID).Scan(&owned); err != nil {
		return err
	}

	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO entry_embeddings(entry_id, user_id, model, dims, content_hash, vector, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(entry_id) DO UPDATE SET
			user_id = excluded.user_id,
			model = excluded.model,
			dims = excluded.dims,
			content_hash = excluded.content_hash,
			vector = excluded.vector,
			updated_at = CURRENT_TIMESTAMP
	`, entryID, userID, model, len(vec), strings.TrimSpace(contentHash), blob)
	return err
}

// GetEntryEmbedding retrieves the stored unit-normalized vector for entryID owned by userID, matching model and optional dims (>0).
func (s *Store) GetEntryEmbedding(ctx context.Context, userID, entryID int64, model string, dims int) ([]float32, string, bool, error) {
	if userID <= 0 || entryID <= 0 || strings.TrimSpace(model) == "" {
		return nil, "", false, nil
	}
	var blob []byte
	var hash string
	var storedDims int
	err := s.readDB().QueryRowContext(ctx, `
		SELECT vector, content_hash, dims
		FROM entry_embeddings
		WHERE entry_id = ? AND user_id = ? AND model = ?
	`, entryID, userID, strings.TrimSpace(model)).Scan(&blob, &hash, &storedDims)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	if err != nil {
		return nil, "", false, err
	}
	if dims > 0 && storedDims != dims {
		return nil, "", false, nil
	}
	vec, err := DecodeFloat32Vector(blob)
	if err != nil {
		return nil, "", false, err
	}
	return vec, hash, true, nil
}

// CountEntriesNeedingEmbedding returns the number of articles owned by userID that need vector generation or freshness verification.
func (s *Store) CountEntriesNeedingEmbedding(ctx context.Context, userID int64, model string, dims int, force bool) (int, error) {
	if userID <= 0 {
		return 0, nil
	}
	model = strings.TrimSpace(model)
	var total int
	var err error
	if force {
		err = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ? AND archived_at IS NULL`, userID).Scan(&total)
	} else {
		err = s.readDB().QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM entries e
			LEFT JOIN entry_embeddings em ON em.entry_id = e.id AND em.model = ?
			WHERE e.user_id = ?
			  AND e.archived_at IS NULL
			  AND (em.entry_id IS NULL OR (? > 0 AND em.dims != ?) OR e.updated_at > em.updated_at)
		`, model, userID, dims, dims).Scan(&total)
	}
	return total, err
}

// ListEntriesNeedingEmbeddingPage returns a bounded cursor-paginated page (ordered by e.id DESC) of entries needing vector generation.
// Pass afterID <= 0 for the first page, then pass the last item's ID for subsequent pages.
func (s *Store) ListEntriesNeedingEmbeddingPage(ctx context.Context, userID int64, model string, dims int, afterID int64, pageSize int, force bool) ([]EntryForEmbedding, error) {
	if userID <= 0 {
		return []EntryForEmbedding{}, nil
	}
	if pageSize <= 0 {
		pageSize = 64
	}
	if pageSize > 200 {
		pageSize = 200
	}
	model = strings.TrimSpace(model)

	var (
		rows *sql.Rows
		err  error
	)
	if force {
		rows, err = s.readDB().QueryContext(ctx, `
			SELECT e.id, e.user_id, e.title, COALESCE(f.title, e.feed_title_snapshot, ''),
			       e.summary, e.content_html, e.fulltext_html, e.has_fulltext,
			       COALESCE(em.content_hash, ''), COALESCE(em.dims, 0)
			FROM entries e
			LEFT JOIN feeds f ON f.id = e.feed_id
			LEFT JOIN entry_embeddings em ON em.entry_id = e.id AND em.model = ?
			WHERE e.user_id = ? AND e.archived_at IS NULL AND (? <= 0 OR e.id < ?)
			ORDER BY e.id DESC
			LIMIT ?
		`, model, userID, afterID, afterID, pageSize)
	} else {
		rows, err = s.readDB().QueryContext(ctx, `
			SELECT e.id, e.user_id, e.title, COALESCE(f.title, e.feed_title_snapshot, ''),
			       e.summary, e.content_html, e.fulltext_html, e.has_fulltext,
			       COALESCE(em.content_hash, ''), COALESCE(em.dims, 0)
			FROM entries e
			LEFT JOIN feeds f ON f.id = e.feed_id
			LEFT JOIN entry_embeddings em ON em.entry_id = e.id AND em.model = ?
			WHERE e.user_id = ?
			  AND e.archived_at IS NULL
			  AND (? <= 0 OR e.id < ?)
			  AND (em.entry_id IS NULL OR (? > 0 AND em.dims != ?) OR e.updated_at > em.updated_at)
			ORDER BY e.id DESC
			LIMIT ?
		`, model, userID, afterID, afterID, dims, dims, pageSize)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []EntryForEmbedding{}
	for rows.Next() {
		var item EntryForEmbedding
		var hasFT int
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.Title, &item.FeedTitle,
			&item.Summary, &item.ContentHTML, &item.FulltextHTML, &hasFT,
			&item.ExistingHash, &item.ExistingDims,
		); err != nil {
			return nil, err
		}
		item.HasFulltext = hasFT != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

// TouchEntryEmbeddingTimestamp bumps updated_at on an unchanged embedding row so metadata-only entry edits do not re-trigger checks.
func (s *Store) TouchEntryEmbeddingTimestamp(ctx context.Context, userID, entryID int64, model string) error {
	if userID <= 0 || entryID <= 0 || strings.TrimSpace(model) == "" {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE entry_embeddings
		SET updated_at = CURRENT_TIMESTAMP
		WHERE entry_id = ? AND user_id = ? AND model = ?
	`, entryID, userID, strings.TrimSpace(model))
	return err
}

// GetVectorStatsForUser returns vector coverage counts scoped strictly to userID, model, and optional dims (>0).
func (s *Store) GetVectorStatsForUser(ctx context.Context, userID int64, model string, dims int) (*VectorStats, error) {
	stats := &VectorStats{Model: strings.TrimSpace(model)}
	if userID <= 0 {
		return stats, nil
	}
	if err := s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ? AND archived_at IS NULL`, userID).Scan(&stats.TotalEntries); err != nil {
		return nil, err
	}
	if stats.Model != "" {
		if err := s.readDB().QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM entry_embeddings em
			JOIN entries e ON e.id = em.entry_id AND e.user_id = em.user_id
			WHERE em.user_id = ? AND e.archived_at IS NULL AND em.model = ? AND (? <= 0 OR em.dims = ?)
		`, userID, stats.Model, dims, dims).Scan(&stats.IndexedEntries); err != nil {
			return nil, err
		}
		if err := s.readDB().QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM entry_embeddings em
			JOIN entries e ON e.id = em.entry_id AND e.user_id = em.user_id
			WHERE em.user_id = ? AND e.archived_at IS NULL AND (em.model != ? OR (? > 0 AND em.dims != ?))
		`, userID, stats.Model, dims, dims).Scan(&stats.OtherModelEntries); err != nil {
			return nil, err
		}
	}
	return stats, nil
}

// SearchSimilarEmbeddings scans vectors owned by userID for model/dims and returns the top-K most similar entries.
func (s *Store) SearchSimilarEmbeddings(
	ctx context.Context,
	userID int64,
	model string,
	queryVec []float32,
	excludeEntryID int64,
	limit int,
	minScore float64,
) ([]SimilarEntry, error) {
	if userID <= 0 {
		return []SimilarEntry{}, nil
	}
	unitQuery, err := NormalizeFloat32(queryVec)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	model = strings.TrimSpace(model)
	dims := len(unitQuery)

	rows, err := s.readDB().QueryContext(ctx, `
		SELECT entry_id, vector
		FROM entry_embeddings
		WHERE user_id = ? AND model = ? AND dims = ?
	`, userID, model, dims)
	if err != nil {
		return nil, err
	}

	type scoredID struct {
		entryID int64
		score   float64
	}
	matches := make([]scoredID, 0, limit*2)
	for rows.Next() {
		var eid int64
		var blob []byte
		if scanErr := rows.Scan(&eid, &blob); scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		if excludeEntryID > 0 && eid == excludeEntryID {
			continue
		}
		score := DotProductBytes(blob, unitQuery)
		if score < minScore || math.IsNaN(score) {
			continue
		}
		matches = append(matches, scoredID{entryID: eid, score: score})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return []SimilarEntry{}, nil
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].entryID > matches[j].entryID
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}

	ids := make([]int64, len(matches))
	for i, m := range matches {
		ids[i] = m.entryID
	}
	hydrated, err := s.GetEntriesByIDsForUser(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]Entry, len(hydrated))
	for _, e := range hydrated {
		// Omit heavy HTML bodies from list/similar responses so payloads remain fast and lightweight.
		e.ContentHTML = ""
		e.FulltextHTML = ""
		byID[e.ID] = e
	}

	out := make([]SimilarEntry, 0, len(matches))
	for _, m := range matches {
		e, ok := byID[m.entryID]
		if !ok {
			continue
		}
		// Clamp tiny float rounding drift to [0, 1] for display friendliness while preserving rank.
		clamped := math.Round(m.score*10000) / 10000
		if clamped > 1 {
			clamped = 1
		}
		out = append(out, SimilarEntry{
			Entry: e,
			Score: clamped,
		})
	}
	return out, nil
}
