package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var validBackupFilename = regexp.MustCompile(`^feedweir-[0-9A-Za-z._-]+\.db$`)

// BackupRecord represents a stored SQLite hot backup snapshot.
type BackupRecord struct {
	ID          int64     `json:"id"`
	Filename    string    `json:"filename"`
	SizeBytes   int64     `json:"size_bytes"`
	TriggerType string    `json:"trigger_type"`
	CreatedAt   time.Time `json:"created_at"`
}

// StorageStats summarizes persisted data size and protected entry counts.
type StorageStats struct {
	DBBytes           int64 `json:"db_bytes"`
	AssetsBytes       int64 `json:"assets_bytes"`
	AssetsCount       int64 `json:"assets_count"`
	BackupsBytes      int64 `json:"backups_bytes"`
	BackupsCount      int   `json:"backups_count"`
	FeedCount          int    `json:"feed_count"`
	EntryCount         int    `json:"entry_count"`
	UnreadCount        int    `json:"unread_count"`
	ReadLaterCount     int    `json:"read_later_count"`
	ProtectedCount     int    `json:"protected_count"`
	MediaArchivedCount int    `json:"media_archived_count"`
	DataDir            string `json:"data_dir,omitempty"`
	AssetsDir          string `json:"assets_dir,omitempty"`
	BackupsDir         string `json:"backups_dir,omitempty"`
}

// CreateBackup runs SQLite VACUUM INTO to generate a consistent hot backup and rotates old backups.
func (s *Store) CreateBackup(ctx context.Context, triggerType string, keepCount int) (*BackupRecord, error) {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	s.backupActive.Store(true)
	defer s.backupActive.Store(false)

	if triggerType == "" {
		triggerType = "manual"
	}
	if keepCount <= 0 {
		keepCount = 14
	}
	if err := os.MkdirAll(s.BackupsDir, 0o755); err != nil {
		return nil, err
	}

	stamp := time.Now().Format("20060102-150405")
	filename := fmt.Sprintf("feedweir-%s.db", stamp)
	target := filepath.Join(s.BackupsDir, filename)
	for i := 1; i < 1000; i++ {
		if _, err := os.Stat(target); errors.Is(err, os.ErrNotExist) {
			break
		}
		filename = fmt.Sprintf("feedweir-%s-%d.db", stamp, i)
		target = filepath.Join(s.BackupsDir, filename)
	}

	escaped := strings.ReplaceAll(target, "'", "''")
	if _, err := s.DB.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
		return nil, fmt.Errorf("vacuum into: %w", err)
	}

	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}

	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO backups(filename, size_bytes, trigger_type) VALUES (?, ?, ?)`,
		filename, info.Size(), triggerType,
	)
	if err != nil {
		_ = os.Remove(target)
		return nil, err
	}
	id, _ := res.LastInsertId()

	if err := s.rotateBackups(ctx, keepCount); err != nil {
		return nil, err
	}

	var rec BackupRecord
	err = s.DB.QueryRowContext(ctx,
		`SELECT id, filename, size_bytes, trigger_type, created_at FROM backups WHERE id = ?`, id,
	).Scan(&rec.ID, &rec.Filename, &rec.SizeBytes, &rec.TriggerType, &rec.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ExportSnapshotTo runs SQLite VACUUM INTO to write a clean standalone snapshot at targetPath.
func (s *Store) ExportSnapshotTo(ctx context.Context, targetPath string) error {
	if s == nil || s.DB == nil {
		return errors.New("database store is not initialized")
	}
	absPath, err := filepath.Abs(targetPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return err
	}

	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	s.backupActive.Store(true)
	defer s.backupActive.Store(false)

	if err := os.Remove(absPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	escaped := strings.ReplaceAll(absPath, "'", "''")
	if _, err := s.DB.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	return nil
}

// StagePendingDBRestore verifies srcPath as a healthy FeedWeir SQLite database and stages it for next-boot replacement.
func (s *Store) StagePendingDBRestore(ctx context.Context, srcPath string) (string, error) {
	if s == nil || s.DataDir == "" {
		return "", errors.New("database store is not initialized")
	}
	absSrc, err := filepath.Abs(srcPath)
	if err != nil {
		return "", err
	}
	if err := verifySQLiteHeaderFile(absSrc); err != nil {
		return "", fmt.Errorf("快照文件不是有效的 SQLite 数据库: %w", err)
	}

	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(absSrc),
		RawQuery: "mode=ro&_pragma=busy_timeout(5000)",
	}
	probeDB, err := sql.Open("sqlite", u.String())
	if err != nil {
		return "", fmt.Errorf("打开快照数据库失败: %w", err)
	}
	var integrity string
	if qErr := probeDB.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); qErr != nil {
		_ = probeDB.Close()
		return "", fmt.Errorf("快照完整性校验失败: %w", qErr)
	}
	if !strings.EqualFold(strings.TrimSpace(integrity), "ok") {
		_ = probeDB.Close()
		return "", fmt.Errorf("快照数据库完整性检查未通过: %s", integrity)
	}
	var tableCount int
	if qErr := probeDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('users','feeds','entries')`,
	).Scan(&tableCount); qErr != nil {
		_ = probeDB.Close()
		return "", fmt.Errorf("检查快照表结构失败: %w", qErr)
	}
	_ = probeDB.Close()
	if tableCount != 3 {
		return "", errors.New("快照文件缺少 FeedWeir 核心数据表（users/feeds/entries）")
	}

	s.backupMu.Lock()
	defer s.backupMu.Unlock()

	if err := os.MkdirAll(s.DataDir, 0o755); err != nil {
		return "", err
	}
	srcFile, err := os.Open(absSrc)
	if err != nil {
		return "", err
	}
	defer srcFile.Close()

	tmpFile, err := os.CreateTemp(s.DataDir, "feedweir.db.restore-staging-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := io.Copy(tmpFile, srcFile); err != nil {
		cleanupTmp()
		return "", fmt.Errorf("暂存整库恢复文件失败: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		cleanupTmp()
		return "", fmt.Errorf("同步整库恢复文件失败: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	pendingPath := filepath.Join(s.DataDir, PendingRestoreFilename)
	if err := os.Rename(tmpPath, pendingPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("提交整库恢复暂存文件失败: %w", err)
	}
	return PendingRestoreFilename, nil
}

func (s *Store) rotateBackups(ctx context.Context, keepCount int) error {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, filename FROM backups ORDER BY created_at DESC, id DESC LIMIT -1 OFFSET ?`,
		keepCount,
	)
	if err != nil {
		return err
	}
	type item struct {
		id       int64
		filename string
	}
	var toDelete []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.filename); err != nil {
			rows.Close()
			return err
		}
		toDelete = append(toDelete, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, it := range toDelete {
		if path, err := s.GetBackupPath(it.filename); err == nil {
			if rmErr := os.Remove(path); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return rmErr
			}
		}
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM backups WHERE id = ?`, it.id); err != nil {
			return err
		}
	}
	return nil
}

// ListBackups returns all tracked backup records, newest first.
func (s *Store) ListBackups(ctx context.Context) ([]BackupRecord, error) {
	rows, err := s.readDB().QueryContext(ctx,
		`SELECT id, filename, size_bytes, trigger_type, created_at FROM backups ORDER BY created_at DESC, id DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []BackupRecord
	for rows.Next() {
		var rec BackupRecord
		if err := rows.Scan(&rec.ID, &rec.Filename, &rec.SizeBytes, &rec.TriggerType, &rec.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, rec)
	}
	if list == nil {
		list = []BackupRecord{}
	}
	return list, rows.Err()
}

// GetBackupPath validates a backup filename against path traversal and returns its full path.
func (s *Store) GetBackupPath(filename string) (string, error) {
	base := filepath.Base(filename)
	if base != filename || !validBackupFilename.MatchString(base) {
		return "", fmt.Errorf("invalid backup filename")
	}
	absDir, err := filepath.Abs(s.BackupsDir)
	if err != nil {
		return "", err
	}
	target := filepath.Join(absDir, base)
	rel, err := filepath.Rel(absDir, target)
	if err != nil || strings.HasPrefix(rel, "..") || rel == "." {
		return "", fmt.Errorf("invalid backup path")
	}
	return target, nil
}

// DeleteBackup removes a backup file and its metadata record safely under backupMu.
func (s *Store) DeleteBackup(ctx context.Context, filename string) error {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()

	path, err := s.GetBackupPath(filename)
	if err != nil {
		return err
	}
	var id int64
	if err := s.DB.QueryRowContext(ctx, `SELECT id FROM backups WHERE filename = ?`, filename).Scan(&id); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM backups WHERE id = ?`, id)
	return err
}

// GetStorageStats returns disk usage and entry protection statistics.
func (s *Store) GetStorageStats(ctx context.Context) (*StorageStats, error) {
	stats := &StorageStats{
		DataDir:    s.DataDir,
		AssetsDir:  s.AssetsDir,
		BackupsDir: s.BackupsDir,
	}
	if info, err := os.Stat(s.DBPath); err == nil {
		stats.DBBytes = info.Size()
	}
	if walInfo, err := os.Stat(s.DBPath + "-wal"); err == nil {
		stats.DBBytes += walInfo.Size()
	}
	stats.AssetsBytes, stats.AssetsCount = dirSizeAndCount(s.AssetsDir)
	var backupsCount int64
	stats.BackupsBytes, backupsCount = dirSizeAndCount(s.BackupsDir)
	stats.BackupsCount = int(backupsCount)

	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE unsubscribed_at IS NULL AND `+ExcludeVirtualFeedSQL).Scan(&stats.FeedCount)
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries`).Scan(&stats.EntryCount)
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE is_read = 0`).Scan(&stats.UnreadCount)
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE is_read_later = 1`).Scan(&stats.ReadLaterCount)
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE is_media_archived = 1`).Scan(&stats.MediaArchivedCount)
	_ = s.readDB().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM entries
		WHERE is_read_later = 1
		   OR is_media_pinned = 1
		   OR id IN (SELECT entry_id FROM entry_tags)
		   OR id IN (SELECT entry_id FROM entry_annotations)
		   OR id IN (SELECT source_entry_id FROM entry_links)
		   OR id IN (SELECT target_entry_id FROM entry_links)
	`).Scan(&stats.ProtectedCount)

	return stats, nil
}

// GetUserStorageStats returns entry and subscription counts scoped to a single user.
func (s *Store) GetUserStorageStats(ctx context.Context, userID int64) (*StorageStats, error) {
	stats := &StorageStats{}
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE user_id = ? AND unsubscribed_at IS NULL AND `+ExcludeVirtualFeedSQL, userID).Scan(&stats.FeedCount)
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ?`, userID).Scan(&stats.EntryCount)
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ? AND is_read = 0`, userID).Scan(&stats.UnreadCount)
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ? AND is_read_later = 1`, userID).Scan(&stats.ReadLaterCount)
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ? AND is_media_archived = 1`, userID).Scan(&stats.MediaArchivedCount)
	_ = s.readDB().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM entries
		WHERE user_id = ?
		  AND (
			is_read_later = 1
			OR is_media_pinned = 1
			OR id IN (SELECT entry_id FROM entry_tags)
			OR id IN (SELECT entry_id FROM entry_annotations WHERE user_id = ?)
			OR id IN (SELECT source_entry_id FROM entry_links WHERE user_id = ?)
			OR id IN (SELECT target_entry_id FROM entry_links WHERE user_id = ?)
		  )
	`, userID, userID, userID, userID).Scan(&stats.ProtectedCount)
	return stats, nil
}

func dirSizeAndCount(root string) (int64, int64) {
	var totalBytes, count int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			totalBytes += info.Size()
			count++
		}
		return nil
	})
	return totalBytes, count
}
