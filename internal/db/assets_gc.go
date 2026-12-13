package db

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// AssetRefRegexp matches local archived asset paths in entry HTML/thumbnails.
var AssetRefRegexp = regexp.MustCompile(`/api/media/asset/([0-9a-f]{2}/[0-9a-f]{64}\.[a-z0-9]{1,8})`)

var validAssetRelRegexp = regexp.MustCompile(`^[0-9a-f]{2}/[0-9a-f]{64}\.[a-z0-9]{1,8}$`)

// ExtractAssetRelPaths extracts deduplicated relative asset paths referenced in texts.
func ExtractAssetRelPaths(texts ...string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, txt := range texts {
		if !strings.Contains(txt, "/api/media/asset/") {
			continue
		}
		for _, m := range AssetRefRegexp.FindAllStringSubmatch(txt, -1) {
			rel := m[1]
			if _, ok := seen[rel]; !ok {
				seen[rel] = struct{}{}
				out = append(out, rel)
			}
		}
	}
	return out
}

// CleanupUnreferencedAssets removes candidate relative asset files that are no longer referenced by any entry.
func (s *Store) CleanupUnreferencedAssets(ctx context.Context, candidateRelPaths []string) int {
	if len(candidateRelPaths) == 0 || s.AssetsDir == "" {
		return 0
	}
	absRoot, err := filepath.Abs(s.AssetsDir)
	if err != nil {
		return 0
	}

	seen := make(map[string]struct{}, len(candidateRelPaths))
	removed := 0
	for _, rel := range candidateRelPaths {
		relSlash := filepath.ToSlash(strings.TrimSpace(rel))
		if !validAssetRelRegexp.MatchString(relSlash) {
			continue
		}
		if _, ok := seen[relSlash]; ok {
			continue
		}
		seen[relSlash] = struct{}{}

		assetURL := "/api/media/asset/" + relSlash
		likePattern := "%" + escapeLike(assetURL) + "%"
		var dummy int
		err := s.DB.QueryRowContext(ctx, `
			SELECT 1 FROM entries
			WHERE content_html LIKE ? ESCAPE '\'
			   OR fulltext_html LIKE ? ESCAPE '\'
			   OR thumbnail_url = ?
			LIMIT 1
		`, likePattern, likePattern, assetURL).Scan(&dummy)
		if !errors.Is(err, sql.ErrNoRows) {
			continue
		}

		target := filepath.Join(absRoot, filepath.FromSlash(relSlash))
		checkRel, relErr := filepath.Rel(absRoot, target)
		if relErr != nil || strings.HasPrefix(checkRel, "..") {
			continue
		}
		if rmErr := os.Remove(target); rmErr == nil {
			removed++
		}
	}
	return removed
}

// SweepOrphanAssets scans AssetsDir and deletes unreferenced asset files older than minAge.
func (s *Store) SweepOrphanAssets(ctx context.Context, minAge time.Duration) (int, int64, error) {
	if s.AssetsDir == "" {
		return 0, 0, nil
	}
	absRoot, err := filepath.Abs(s.AssetsDir)
	if err != nil {
		return 0, 0, err
	}
	if _, statErr := os.Stat(absRoot); errors.Is(statErr, os.ErrNotExist) {
		return 0, 0, nil
	}

	rows, err := s.DB.QueryContext(ctx, `
		SELECT content_html, fulltext_html, thumbnail_url
		FROM entries
		WHERE content_html LIKE '%/api/media/asset/%'
		   OR fulltext_html LIKE '%/api/media/asset/%'
		   OR thumbnail_url LIKE '/api/media/asset/%'
	`)
	if err != nil {
		return 0, 0, err
	}
	referenced := make(map[string]struct{})
	for rows.Next() {
		var cHTML, fHTML, thumb string
		if scanErr := rows.Scan(&cHTML, &fHTML, &thumb); scanErr != nil {
			rows.Close()
			return 0, 0, scanErr
		}
		for _, rel := range ExtractAssetRelPaths(cHTML, fHTML, thumb) {
			referenced[rel] = struct{}{}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	now := time.Now()
	var removedCount int
	var reclaimedBytes int64
	walkErr := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil || d.IsDir() {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, rErr := filepath.Rel(absRoot, path)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if !validAssetRelRegexp.MatchString(relSlash) {
			return nil
		}
		if _, ok := referenced[relSlash]; ok {
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil {
			return nil
		}
		if minAge > 0 && now.Sub(info.ModTime()) < minAge {
			return nil
		}
		if rmErr := os.Remove(path); rmErr == nil {
			removedCount++
			reclaimedBytes += info.Size()
		}
		return nil
	})
	return removedCount, reclaimedBytes, walkErr
}
