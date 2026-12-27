package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const assetRelPattern = `(?:[0-9a-f]{2}|feed-[0-9]+(?:_[\p{L}\p{N}_-]{1,80})?)/[0-9a-f]{64}\.[a-z0-9]{1,8}`

// AssetRefRegexp matches local archived asset paths in entry HTML/thumbnails.
var AssetRefRegexp = regexp.MustCompile(`/api/media/asset/(` + assetRelPattern + `)`)

var (
	validAssetRelRegexp     = regexp.MustCompile(`^` + assetRelPattern + `$`)
	legacyHexAssetRelRegexp = regexp.MustCompile(`^[0-9a-f]{2}/([0-9a-f]{64}\.[a-z0-9]{1,8})$`)
)

// IsValidAssetRelPath reports whether rel matches a supported asset relative path layout.
func IsValidAssetRelPath(rel string) bool {
	return validAssetRelRegexp.MatchString(rel)
}

func parseFeedIDFromAssetRel(rel string) (int64, bool) {
	if !strings.HasPrefix(rel, "feed-") {
		return 0, false
	}
	rest := strings.TrimPrefix(rel, "feed-")
	end := strings.IndexAny(rest, "_/")
	if end <= 0 {
		return 0, false
	}
	id, err := strconv.ParseInt(rest[:end], 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

type assetQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// UserCanAccessAsset reports whether userID owns the feed or an entry referencing relPath.
func (s *Store) UserCanAccessAsset(ctx context.Context, userID int64, relPath string) bool {
	if s == nil || s.readDB() == nil {
		return false
	}
	return userCanAccessAssetWith(ctx, s.readDB(), userID, relPath)
}

// UserCanAccessAssetTx is the transaction-safe variant of UserCanAccessAsset (avoids single-connection SQLite deadlocks).
func (s *Store) UserCanAccessAssetTx(ctx context.Context, tx *sql.Tx, userID int64, relPath string) bool {
	if tx == nil {
		return false
	}
	return userCanAccessAssetWith(ctx, tx, userID, relPath)
}

func userCanAccessAssetWith(ctx context.Context, q assetQuerier, userID int64, relPath string) bool {
	if q == nil || userID <= 0 {
		return false
	}
	rel := filepath.ToSlash(strings.TrimSpace(relPath))
	rel = strings.TrimPrefix(rel, "/api/media/asset/")
	if !IsValidAssetRelPath(rel) {
		return false
	}
	if feedID, ok := parseFeedIDFromAssetRel(rel); ok {
		var dummy int
		if err := q.QueryRowContext(ctx, `SELECT 1 FROM feeds WHERE id = ? AND user_id = ? LIMIT 1`, feedID, userID).Scan(&dummy); err == nil {
			return true
		}
	}
	assetURL := "/api/media/asset/" + rel
	likePattern := "%" + escapeLike(assetURL) + "%"
	rows, err := q.QueryContext(ctx, `
		SELECT content_html, fulltext_html, thumbnail_url
		FROM entries
		WHERE user_id = ?
		  AND (
			thumbnail_url = ?
			OR content_html LIKE ? ESCAPE '\'
			OR fulltext_html LIKE ? ESCAPE '\'
		  )
	`, userID, assetURL, likePattern, likePattern)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cHTML, fHTML, thumb string
		if scanErr := rows.Scan(&cHTML, &fHTML, &thumb); scanErr != nil {
			return false
		}
		if thumb == assetURL {
			return true
		}
		for _, matched := range ExtractAssetRelPaths(cHTML, fHTML, thumb) {
			if matched == rel {
				return true
			}
		}
	}
	return false
}

// PinAssetInFlight prevents concurrent asset garbage collection from removing relPath until the returned function is called.
func (s *Store) PinAssetInFlight(relPath string) func() {
	if s == nil {
		return func() {}
	}
	rel := filepath.ToSlash(strings.TrimSpace(relPath))
	rel = strings.TrimPrefix(rel, "/api/media/asset/")
	if !IsValidAssetRelPath(rel) {
		return func() {}
	}
	s.inFlightAssetsMu.Lock()
	if s.inFlightAssets == nil {
		s.inFlightAssets = make(map[string]int)
	}
	s.inFlightAssets[rel]++
	s.inFlightAssetsMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.inFlightAssetsMu.Lock()
			if cur := s.inFlightAssets[rel]; cur <= 1 {
				delete(s.inFlightAssets, rel)
			} else {
				s.inFlightAssets[rel] = cur - 1
			}
			// Advance epoch on unpin so concurrent GC snapshots re-check DB before deleting.
			s.inFlightUnpinEpoch.Add(1)
			s.inFlightAssetsMu.Unlock()
		})
	}
}

func (s *Store) isAssetInFlight(rel string) bool {
	if s == nil {
		return false
	}
	s.inFlightAssetsMu.Lock()
	_, ok := s.inFlightAssets[rel]
	s.inFlightAssetsMu.Unlock()
	return ok
}

// BuildFeedAssetDir formats a readable, path-safe per-feed asset subdirectory name.
func BuildFeedAssetDir(feedID int64, feedTitle string) string {
	var b strings.Builder
	lastUnderscore := false
	runeCount := 0
	for _, r := range strings.TrimSpace(feedTitle) {
		if runeCount >= 40 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' {
			b.WriteRune(r)
			lastUnderscore = false
			runeCount++
		} else if !lastUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			lastUnderscore = true
			runeCount++
		}
	}
	slug := strings.Trim(b.String(), "_-")
	if feedID <= 0 && slug == "" {
		slug = "unassigned"
	}
	if slug == "" {
		return fmt.Sprintf("feed-%d", feedID)
	}
	return fmt.Sprintf("feed-%d_%s", feedID, slug)
}

// ResolveFeedAssetDir returns an existing feed-<id>* directory under assetsDir when present, or builds a new readable name.
func ResolveFeedAssetDir(assetsDir string, feedID int64, feedTitle string) string {
	if assetsDir != "" && feedID > 0 {
		prefixExact := fmt.Sprintf("feed-%d", feedID)
		prefixWithSlug := prefixExact + "_"
		if entries, err := os.ReadDir(assetsDir); err == nil {
			for _, ent := range entries {
				if !ent.IsDir() {
					continue
				}
				name := ent.Name()
				if name == prefixExact || strings.HasPrefix(name, prefixWithSlug) {
					if validDirSegment(name) {
						return name
					}
				}
			}
		}
	}
	return BuildFeedAssetDir(feedID, feedTitle)
}

func validDirSegment(seg string) bool {
	if seg == "" {
		return false
	}
	return validAssetRelRegexp.MatchString(seg + "/" + strings.Repeat("0", 64) + ".png")
}

// ExtractAssetRelPaths extracts deduplicated relative asset paths referenced in texts.
func ExtractAssetRelPaths(texts ...string) []string {
	var c AssetPathCollector
	c.Add(texts...)
	return c.Paths()
}

// AssetPathCollector incrementally deduplicates asset relative paths without retaining full HTML strings.
type AssetPathCollector struct {
	seen  map[string]struct{}
	paths []string
}

// Add extracts asset paths from texts and records unseen relative paths.
func (c *AssetPathCollector) Add(texts ...string) {
	for _, txt := range texts {
		if !strings.Contains(txt, "/api/media/asset/") {
			continue
		}
		for _, m := range AssetRefRegexp.FindAllStringSubmatch(txt, -1) {
			rel := strings.Clone(m[1])
			if c.seen == nil {
				c.seen = make(map[string]struct{})
			}
			if _, ok := c.seen[rel]; !ok {
				c.seen[rel] = struct{}{}
				c.paths = append(c.paths, rel)
			}
		}
	}
}

// Paths returns the collected deduplicated relative asset paths.
func (c *AssetPathCollector) Paths() []string {
	return c.paths
}

func (s *Store) isAssetReferencedDB(ctx context.Context, assetURL string) bool {
	likePattern := "%" + escapeLike(assetURL) + "%"
	var dummy int
	err := s.DB.QueryRowContext(ctx, `
		SELECT 1 FROM entries
		WHERE content_html LIKE ? ESCAPE '\'
		   OR fulltext_html LIKE ? ESCAPE '\'
		   OR thumbnail_url = ?
		LIMIT 1
	`, likePattern, likePattern, assetURL).Scan(&dummy)
	// Fail-safe: treat DB query errors as referenced so GC never deletes live assets.
	return !errors.Is(err, sql.ErrNoRows)
}

// CleanupUnreferencedAssets removes candidate relative asset files that are no longer referenced by any entry.
func (s *Store) CleanupUnreferencedAssets(ctx context.Context, candidateRelPaths []string) int {
	if s == nil || s.DB == nil || len(candidateRelPaths) == 0 || s.AssetsDir == "" {
		return 0
	}
	absRoot, err := filepath.Abs(s.AssetsDir)
	if err != nil {
		return 0
	}

	seen := make(map[string]struct{}, len(candidateRelPaths))
	candidates := make([]string, 0, len(candidateRelPaths))
	for _, rel := range candidateRelPaths {
		relSlash := filepath.ToSlash(strings.TrimSpace(rel))
		if !validAssetRelRegexp.MatchString(relSlash) {
			continue
		}
		if _, ok := seen[relSlash]; ok {
			continue
		}
		seen[relSlash] = struct{}{}
		candidates = append(candidates, relSlash)
	}
	if len(candidates) == 0 {
		return 0
	}

	var referenced map[string]struct{}
	batchScan := len(candidates) >= 8
	var epochBefore uint64
	if batchScan {
		epochBefore = s.inFlightUnpinEpoch.Load()
		referenced, err = s.loadReferencedAssetSet(ctx)
		if err != nil {
			return 0
		}
	}

	removed := 0
	for _, relSlash := range candidates {
		assetURL := "/api/media/asset/" + relSlash
		var itemEpoch uint64
		if batchScan {
			itemEpoch = epochBefore
			if _, inUse := referenced[relSlash]; inUse {
				continue
			}
		} else {
			itemEpoch = s.inFlightUnpinEpoch.Load()
			if s.isAssetReferencedDB(ctx, assetURL) {
				continue
			}
		}

		if s.isAssetInFlight(relSlash) {
			continue
		}
		// Re-check DB if any in-flight pin was released after the snapshot was taken.
		if s.inFlightUnpinEpoch.Load() != itemEpoch {
			if s.isAssetReferencedDB(ctx, assetURL) || s.isAssetInFlight(relSlash) {
				continue
			}
		}
		if target, ok := removeAssetFileIfInside(absRoot, relSlash); ok {
			removed++
			s.DeleteAssetURLCacheByPath(ctx, assetURL)
			removeEmptyAssetSubdir(absRoot, filepath.Dir(target))
		}
	}
	return removed
}

func removeAssetFileIfInside(absRoot, relSlash string) (string, bool) {
	target := filepath.Join(absRoot, filepath.FromSlash(relSlash))
	checkRel, relErr := filepath.Rel(absRoot, target)
	if relErr != nil || checkRel == "." || strings.HasPrefix(checkRel, "..") {
		return "", false
	}
	if rmErr := os.Remove(target); rmErr != nil {
		return "", false
	}
	return target, true
}

func (s *Store) loadReferencedAssetSet(ctx context.Context) (map[string]struct{}, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT content_html, fulltext_html, thumbnail_url
		FROM entries
		WHERE content_html LIKE '%/api/media/asset/%'
		   OR fulltext_html LIKE '%/api/media/asset/%'
		   OR thumbnail_url LIKE '/api/media/asset/%'
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var collector AssetPathCollector
	for rows.Next() {
		var cHTML, fHTML, thumb string
		if scanErr := rows.Scan(&cHTML, &fHTML, &thumb); scanErr != nil {
			return nil, scanErr
		}
		collector.Add(cHTML, fHTML, thumb)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if collector.seen == nil {
		return map[string]struct{}{}, nil
	}
	return collector.seen, nil
}

func removeEmptyAssetSubdir(absRoot, dirPath string) {
	if dirPath == "" || dirPath == absRoot {
		return
	}
	_ = os.Remove(dirPath)
}

// SweepOrphanAssets scans AssetsDir and deletes unreferenced asset files older than minAge.
func (s *Store) SweepOrphanAssets(ctx context.Context, minAge time.Duration) (int, int64, error) {
	if s == nil || s.DB == nil || s.AssetsDir == "" {
		return 0, 0, nil
	}
	absRoot, err := filepath.Abs(s.AssetsDir)
	if err != nil {
		return 0, 0, err
	}
	if _, statErr := os.Stat(absRoot); errors.Is(statErr, os.ErrNotExist) {
		return 0, 0, nil
	}

	epochBefore := s.inFlightUnpinEpoch.Load()
	referenced, err := s.loadReferencedAssetSet(ctx)
	if err != nil {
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
		base := filepath.Base(path)
		if strings.HasPrefix(base, ".tmp-") || strings.HasPrefix(base, ".mig-") || strings.HasPrefix(base, ".restore-asset-") {
			info, iErr := d.Info()
			if iErr != nil {
				return nil
			}
			if minAge <= 0 || now.Sub(info.ModTime()) >= minAge {
				if rmErr := os.Remove(path); rmErr == nil {
					removedCount++
					reclaimedBytes += info.Size()
					removeEmptyAssetSubdir(absRoot, filepath.Dir(path))
				}
			}
			return nil
		}
		if !validAssetRelRegexp.MatchString(relSlash) {
			return nil
		}
		if _, ok := referenced[relSlash]; ok {
			return nil
		}
		if s.isAssetInFlight(relSlash) {
			return nil
		}
		// Re-check DB if any in-flight pin was released after the snapshot was taken.
		if s.inFlightUnpinEpoch.Load() != epochBefore {
			if s.isAssetReferencedDB(ctx, "/api/media/asset/"+relSlash) || s.isAssetInFlight(relSlash) {
				return nil
			}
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
			s.DeleteAssetURLCacheByPath(ctx, "/api/media/asset/"+relSlash)
			removeEmptyAssetSubdir(absRoot, filepath.Dir(path))
		}
		return nil
	})
	return removedCount, reclaimedBytes, walkErr
}

// MigrateLegacyAssetsToFeedDirs migrates legacy 2-hex asset buckets into readable feed-<id>_<title> directories once.
func (s *Store) MigrateLegacyAssetsToFeedDirs(ctx context.Context) (int, error) {
	if s == nil || s.DB == nil || s.AssetsDir == "" {
		return 0, nil
	}
	if s.GetSetting(ctx, "assets_layout_version") == "feed_v1" {
		return 0, nil
	}
	absRoot, err := filepath.Abs(s.AssetsDir)
	if err != nil {
		return 0, err
	}

	rows, err := s.DB.QueryContext(ctx, `
		SELECT e.id, COALESCE(e.feed_id, 0), COALESCE(f.title, NULLIF(e.feed_title_snapshot, ''), 'unassigned'),
		       e.content_html, e.fulltext_html, e.thumbnail_url
		FROM entries e
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE e.content_html LIKE '%/api/media/asset/%'
		   OR e.fulltext_html LIKE '%/api/media/asset/%'
		   OR e.thumbnail_url LIKE '/api/media/asset/%'
	`)
	if err != nil {
		return 0, err
	}
	type candidate struct {
		id        int64
		feedID    int64
		feedTitle string
		content   string
		fulltext  string
		thumbnail string
	}
	var list []candidate
	for rows.Next() {
		var c candidate
		if scanErr := rows.Scan(&c.id, &c.feedID, &c.feedTitle, &c.content, &c.fulltext, &c.thumbnail); scanErr != nil {
			rows.Close()
			return 0, scanErr
		}
		list = append(list, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	type feedDirKey struct {
		id    int64
		title string
	}
	feedDirCache := make(map[feedDirKey]string)
	oldRelCollector := make(map[string]struct{})
	type entryRewrite struct {
		id        int64
		content   string
		fulltext  string
		thumbnail string
	}
	var rewrites []entryRewrite
	migratedFiles := 0
	migrationHadError := false
	var firstMigrationErr error
	recordMigrationErr := func(err error) {
		migrationHadError = true
		if firstMigrationErr == nil {
			firstMigrationErr = err
		}
	}

	for _, c := range list {
		rels := ExtractAssetRelPaths(c.content, c.fulltext, c.thumbnail)
		var replPairs []string
		for _, oldRel := range rels {
			m := legacyHexAssetRelRegexp.FindStringSubmatch(oldRel)
			if len(m) != 2 {
				continue
			}
			filename := m[1]
			dk := feedDirKey{id: c.feedID, title: c.feedTitle}
			feedDir, ok := feedDirCache[dk]
			if !ok {
				feedDir = ResolveFeedAssetDir(absRoot, c.feedID, c.feedTitle)
				feedDirCache[dk] = feedDir
			}
			srcPath := filepath.Join(absRoot, filepath.FromSlash(oldRel))
			dstDir := filepath.Join(absRoot, feedDir)
			dstPath := filepath.Join(dstDir, filename)

			if _, dstErr := os.Stat(dstPath); dstErr != nil {
				if !errors.Is(dstErr, os.ErrNotExist) {
					recordMigrationErr(dstErr)
					continue
				}
				if _, srcErr := os.Stat(srcPath); srcErr != nil {
					if !errors.Is(srcErr, os.ErrNotExist) {
						recordMigrationErr(srcErr)
					}
					continue
				}
				if mkErr := os.MkdirAll(dstDir, 0o755); mkErr != nil {
					recordMigrationErr(mkErr)
					continue
				}
				if copyErr := copyOrLinkFile(srcPath, dstPath); copyErr != nil {
					recordMigrationErr(copyErr)
					continue
				}
				migratedFiles++
			}
			newRel := feedDir + "/" + filename
			replPairs = append(replPairs, "/api/media/asset/"+oldRel, "/api/media/asset/"+newRel)
			oldRelCollector[oldRel] = struct{}{}
		}
		if len(replPairs) == 0 {
			continue
		}
		replacer := strings.NewReplacer(replPairs...)
		newContent := replacer.Replace(c.content)
		newFulltext := replacer.Replace(c.fulltext)
		newThumb := replacer.Replace(c.thumbnail)
		if newContent != c.content || newFulltext != c.fulltext || newThumb != c.thumbnail {
			rewrites = append(rewrites, entryRewrite{
				id:        c.id,
				content:   newContent,
				fulltext:  newFulltext,
				thumbnail: newThumb,
			})
		}
	}

	if len(rewrites) > 0 {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return migratedFiles, err
		}
		defer func() { _ = tx.Rollback() }()
		stmt, err := tx.PrepareContext(ctx, `UPDATE entries SET content_html = ?, fulltext_html = ?, thumbnail_url = ? WHERE id = ?`)
		if err != nil {
			return migratedFiles, err
		}
		touchedIDs := make([]int64, 0, len(rewrites))
		for _, rw := range rewrites {
			if _, err := stmt.ExecContext(ctx, rw.content, rw.fulltext, rw.thumbnail, rw.id); err != nil {
				stmt.Close()
				return migratedFiles, err
			}
			touchedIDs = append(touchedIDs, rw.id)
		}
		stmt.Close()
		if _, err := TouchEntriesSyncSeqTx(ctx, tx, touchedIDs); err != nil {
			return migratedFiles, err
		}
		if err := tx.Commit(); err != nil {
			return migratedFiles, err
		}
	}

	_, _ = s.DB.ExecContext(ctx, `DELETE FROM asset_url_cache WHERE asset_path NOT LIKE '/api/media/asset/feed-%'`)

	// Gather all candidate legacy hex assets (both migrated and orphan files) and check references in one pass
	legacyCandidates := make(map[string]struct{}, len(oldRelCollector))
	for rel := range oldRelCollector {
		if validAssetRelRegexp.MatchString(rel) {
			legacyCandidates[rel] = struct{}{}
		}
	}
	var hexSubDirs []string
	topEntries, rErr := os.ReadDir(absRoot)
	if rErr != nil {
		if !errors.Is(rErr, os.ErrNotExist) {
			recordMigrationErr(rErr)
		}
	} else {
		for _, ent := range topEntries {
			if !ent.IsDir() || !isHexPairDir(ent.Name()) {
				continue
			}
			hexSub := filepath.Join(absRoot, ent.Name())
			hexSubDirs = append(hexSubDirs, hexSub)
			files, fErr := os.ReadDir(hexSub)
			if fErr != nil {
				recordMigrationErr(fErr)
				continue
			}
			for _, f := range files {
				if f.IsDir() {
					continue
				}
				rel := ent.Name() + "/" + f.Name()
				if legacyHexAssetRelRegexp.MatchString(rel) {
					legacyCandidates[rel] = struct{}{}
				}
			}
		}
	}
	if len(legacyCandidates) > 0 {
		referenced, refErr := s.loadReferencedAssetSet(ctx)
		if refErr != nil {
			recordMigrationErr(refErr)
		} else {
			for rel := range legacyCandidates {
				if _, inUse := referenced[rel]; inUse {
					continue
				}
				removeAssetFileIfInside(absRoot, rel)
			}
			for _, hexSub := range hexSubDirs {
				_ = os.Remove(hexSub)
			}
		}
	} else {
		for _, hexSub := range hexSubDirs {
			_ = os.Remove(hexSub)
		}
	}

	if migrationHadError {
		return migratedFiles, firstMigrationErr
	}

	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO settings(key, value, updated_at) VALUES ('assets_layout_version', 'feed_v1', CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET value = 'feed_v1', updated_at = CURRENT_TIMESTAMP
	`)
	return migratedFiles, err
}

func isHexPairDir(name string) bool {
	if len(name) != 2 {
		return false
	}
	for i := 0; i < 2; i++ {
		c := name[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func copyOrLinkFile(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".mig-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// AssetURLCacheEntry represents a cached remote image URL to local asset mapping.
type AssetURLCacheEntry struct {
	SourceURL    string
	AssetPath    string
	ETag         string
	LastModified string
	VerifiedAt   time.Time
}

// GetAssetURLCache returns the cached mapping for sourceURL, or nil if absent.
func (s *Store) GetAssetURLCache(ctx context.Context, sourceURL string) (*AssetURLCacheEntry, error) {
	if s == nil || s.readDB() == nil {
		return nil, sql.ErrNoRows
	}
	var e AssetURLCacheEntry
	err := s.readDB().QueryRowContext(ctx, `
		SELECT source_url, asset_path, etag, last_modified, verified_at
		FROM asset_url_cache WHERE source_url = ?
	`, sourceURL).Scan(&e.SourceURL, &e.AssetPath, &e.ETag, &e.LastModified, &e.VerifiedAt)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// UpsertAssetURLCache inserts or refreshes the source_url -> asset_path cache entry.
func (s *Store) UpsertAssetURLCache(ctx context.Context, entry AssetURLCacheEntry) error {
	if s == nil || s.DB == nil {
		return nil
	}
	verified := entry.VerifiedAt.UTC()
	if verified.IsZero() {
		verified = time.Now().UTC()
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO asset_url_cache(source_url, asset_path, etag, last_modified, verified_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(source_url) DO UPDATE SET
			etag = CASE
				WHEN excluded.asset_path != asset_url_cache.asset_path THEN excluded.etag
				WHEN excluded.etag != '' THEN excluded.etag
				ELSE asset_url_cache.etag
			END,
			last_modified = CASE
				WHEN excluded.asset_path != asset_url_cache.asset_path THEN excluded.last_modified
				WHEN excluded.last_modified != '' THEN excluded.last_modified
				ELSE asset_url_cache.last_modified
			END,
			asset_path = excluded.asset_path,
			verified_at = excluded.verified_at
	`, entry.SourceURL, entry.AssetPath, entry.ETag, entry.LastModified, verified)
	return err
}

// DeleteAssetURLCacheByURL removes a cache record for a specific remote image URL.
func (s *Store) DeleteAssetURLCacheByURL(ctx context.Context, sourceURL string) {
	if s == nil || s.DB == nil || sourceURL == "" {
		return
	}
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM asset_url_cache WHERE source_url = ?`, sourceURL)
}

// DeleteAssetURLCacheByPath removes all cache records referencing a deleted local asset path.
func (s *Store) DeleteAssetURLCacheByPath(ctx context.Context, assetPath string) {
	if s == nil || s.DB == nil || assetPath == "" {
		return
	}
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM asset_url_cache WHERE asset_path = ?`, assetPath)
}
