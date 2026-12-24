package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"modernc.org/sqlite"
	"modernc.org/sqlite/pcache"
)

var registerPageCacheOnce sync.Once

func init() {
	registerDefaultPageCache()
}

func registerDefaultPageCache() {
	registerPageCacheOnce.Do(func() {
		// Split 4 KiB page buffers and ~200 B headers into separate off-heap allocations
		// so modernc.org/memory does not round each page up to an 8 KiB slot (2x RAM).
		err := sqlite.RegisterPageCache(pcache.New())
		if err != nil && !errors.Is(err, sqlite.ErrPageCacheTooLate) && !errors.Is(err, sqlite.ErrPageCacheConflict) {
			applog.L("db").Warn("register sqlite pcache failed", "error", applog.RedactError(err))
		}
	})
}

// PendingRestoreFilename is the staged SQLite file in DataDir applied on next OpenWithOptions.
const PendingRestoreFilename = "feedweir.db.pending-restore"

const sqliteFileHeader = "SQLite format 3\x00"

// Options configures database and separated NAS media/backup paths plus SQLite tuning.
type Options struct {
	DataDir     string
	AssetsDir   string
	BackupsDir  string
	ExportsDir  string
	CacheSizeMB int
	MmapSizeMB  int
}

// Store wraps the SQLite database connection and data paths.
type Store struct {
	DB         *sql.DB
	DataDir    string
	DBPath     string
	AssetsDir  string
	BackupsDir string
	ExportsDir string
	backupMu         sync.Mutex
	backupActive     atomic.Bool
	inFlightAssetsMu   sync.Mutex
	inFlightAssets     map[string]int
	inFlightUnpinEpoch atomic.Uint64
	publicIDMu         sync.Mutex
	publicIDKey      []byte
	closeOnce        sync.Once
	closeErr         error
}

// IsBackupInProgress reports whether SQLite VACUUM INTO backup/export is currently running.
func (s *Store) IsBackupInProgress() bool {
	return s != nil && s.backupActive.Load()
}

// Open initializes the SQLite database in WAL mode using dataDir for all subdirectories.
func Open(dataDir string) (*Store, error) {
	return OpenWithOptions(Options{DataDir: dataDir})
}

// OpenWithOptions initializes the SQLite database with custom split directories and NAS tuning pragmas.
func OpenWithOptions(opts Options) (*Store, error) {
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = "./data"
	}
	assetsDir := opts.AssetsDir
	if assetsDir == "" {
		assetsDir = filepath.Join(dataDir, "assets")
	}
	backupsDir := opts.BackupsDir
	if backupsDir == "" {
		backupsDir = filepath.Join(dataDir, "backups")
	}
	exportsDir := opts.ExportsDir
	if exportsDir == "" {
		exportsDir = filepath.Join(dataDir, "exports")
	}
	for _, dir := range []string{dataDir, assetsDir, backupsDir, exportsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("ensure dir %s: %w", dir, err)
		}
	}
	if err := applyPendingRestore(dataDir, backupsDir); err != nil {
		return nil, fmt.Errorf("apply pending db restore: %w", err)
	}
	cleanupStaleStagingFiles(dataDir, time.Hour)

	cacheMB := opts.CacheSizeMB
	if cacheMB <= 0 {
		cacheMB = 8
	}
	cacheKB := cacheMB * 1024

	dbPath := filepath.Join(dataDir, "feedweir.db")
	rawQuery := fmt.Sprintf(
		"_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=temp_store(DEFAULT)&_pragma=cache_size(-%d)&_pragma=wal_autocheckpoint(2000)&_pragma=auto_vacuum(INCREMENTAL)",
		cacheKB,
	)
	if opts.MmapSizeMB > 0 {
		mmapBytes := int64(opts.MmapSizeMB) * 1024 * 1024
		rawQuery += fmt.Sprintf("&_pragma=mmap_size(%d)", mmapBytes)
	}

	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(dbPath),
		RawQuery: rawQuery,
	}
	sqlDB, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// modernc.org/sqlite serializes writes safely with a single connection.
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	store := &Store{
		DB:         sqlDB,
		DataDir:    dataDir,
		DBPath:     dbPath,
		AssetsDir:  assetsDir,
		BackupsDir: backupsDir,
		ExportsDir: exportsDir,
	}

	if err := store.migrate(context.Background()); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	if qc, qcErr := store.QuickCheck(context.Background()); qcErr != nil || !strings.EqualFold(strings.TrimSpace(qc), "ok") {
		applog.L("db").Error("startup SQLite quick_check reported anomaly", "result", qc, "error", applog.RedactError(qcErr))
	}
	if migrated, migErr := store.MigrateLegacyAssetsToFeedDirs(context.Background()); migErr != nil {
		applog.L("db").Warn("legacy asset migration incomplete", "migrated", migrated, "error", applog.RedactError(migErr))
	} else if migrated > 0 {
		applog.L("db").Info("migrated legacy assets into per-feed directories", "migrated", migrated)
	}
	// Release unpinned pages read during startup quick_check and migrations immediately.
	if err := store.ShrinkMemory(context.Background()); err != nil {
		applog.L("db").Warn("startup sqlite shrink_memory failed", "error", applog.RedactError(err))
	}
	return store, nil
}

// ShrinkMemory asks SQLite to release unused page cache memory back to the allocator.
func (s *Store) ShrinkMemory(ctx context.Context) error {
	if s == nil || s.DB == nil {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `PRAGMA shrink_memory`)
	return err
}

// IncrementalVacuum reclaims up to maxPages free pages from the SQLite freelist (0 reclaims all).
func (s *Store) IncrementalVacuum(ctx context.Context, maxPages int) error {
	if s == nil || s.DB == nil {
		return nil
	}
	if maxPages <= 0 {
		_, err := s.DB.ExecContext(ctx, `PRAGMA incremental_vacuum`)
		return err
	}
	_, err := s.DB.ExecContext(ctx, fmt.Sprintf("PRAGMA incremental_vacuum(%d)", maxPages))
	return err
}

// QuickCheck runs SQLite PRAGMA quick_check(1) to detect structural index/page anomalies quickly.
func (s *Store) QuickCheck(ctx context.Context) (string, error) {
	if s == nil || s.DB == nil {
		return "", nil
	}
	var res string
	err := s.DB.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&res)
	return res, err
}

// CheckpointWAL runs SQLite PRAGMA wal_checkpoint in mode (PASSIVE, TRUNCATE, or RESTART).
func (s *Store) CheckpointWAL(ctx context.Context, mode string) error {
	if s == nil || s.DB == nil {
		return nil
	}
	switch strings.ToUpper(strings.TrimSpace(mode)) {
	case "TRUNCATE":
		mode = "TRUNCATE"
	case "RESTART":
		mode = "RESTART"
	default:
		mode = "PASSIVE"
	}
	_, err := s.DB.ExecContext(ctx, fmt.Sprintf("PRAGMA wal_checkpoint(%s)", mode))
	return err
}

// Optimize runs SQLite PRAGMA optimize so query planner statistics stay current.
func (s *Store) Optimize(ctx context.Context) error {
	if s == nil || s.DB == nil {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `PRAGMA optimize`)
	return err
}

// Close optimizes planner stats, checkpoints WAL, and closes the database connection once safely across concurrent callers.
func (s *Store) Close() error {
	if s == nil || s.DB == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := s.Optimize(closeCtx); err != nil {
			applog.L("db").Warn("sqlite optimize on close failed", "error", applog.RedactError(err))
		}
		if err := s.CheckpointWAL(closeCtx, "TRUNCATE"); err != nil {
			applog.L("db").Warn("wal checkpoint on close failed", "error", applog.RedactError(err))
		}
		cancel()
		s.closeErr = s.DB.Close()
	})
	return s.closeErr
}

func cleanupStaleStagingFiles(dataDir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return
	}
	now := time.Now()
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasPrefix(ent.Name(), "feedweir.db.restore-staging-") {
			continue
		}
		info, iErr := ent.Info()
		if iErr != nil {
			continue
		}
		if maxAge <= 0 || now.Sub(info.ModTime()) >= maxAge {
			_ = os.Remove(filepath.Join(dataDir, ent.Name()))
		}
	}
}

func verifySQLiteHeaderFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() || !info.Mode().IsRegular() || info.Size() < 100 {
		return errors.New("not a valid regular sqlite file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var hdr [16]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return fmt.Errorf("read sqlite header: %w", err)
	}
	if string(hdr[:]) != sqliteFileHeader {
		return errors.New("invalid sqlite file header")
	}
	return nil
}

func copyFileWithSync(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		_ = os.Remove(dstPath)
		return err
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		_ = os.Remove(dstPath)
		return err
	}
	return dst.Close()
}

func applyPendingRestore(dataDir, backupsDir string) error {
	pendingPath := filepath.Join(dataDir, PendingRestoreFilename)
	if _, err := os.Stat(pendingPath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := verifySQLiteHeaderFile(pendingPath); err != nil {
		return fmt.Errorf("invalid pending restore file: %w", err)
	}

	dbPath := filepath.Join(dataDir, "feedweir.db")
	if info, err := os.Stat(dbPath); err == nil && !info.IsDir() {
		if err := os.MkdirAll(backupsDir, 0o755); err != nil {
			return fmt.Errorf("ensure pre-restore backups dir: %w", err)
		}
		walPath := dbPath + "-wal"
		walCheckpointed := false
		if wInfo, wErr := os.Stat(walPath); wErr == nil && !wInfo.IsDir() && wInfo.Size() > 0 {
			walCheckpointed = checkpointExistingWAL(dbPath)
		}
		stamp := time.Now().UTC().Format("20060102-150405")
		prePath := filepath.Join(backupsDir, fmt.Sprintf("feedweir-pre-restore-%s.db", stamp))
		for i := 1; i < 1000; i++ {
			if _, statErr := os.Stat(prePath); errors.Is(statErr, os.ErrNotExist) {
				break
			}
			prePath = filepath.Join(backupsDir, fmt.Sprintf("feedweir-pre-restore-%s-%d.db", stamp, i))
		}
		if err := copyFileWithSync(dbPath, prePath); err != nil {
			return fmt.Errorf("backup existing db before restore: %w", err)
		}
		if !walCheckpointed {
			if wInfo, wErr := os.Stat(walPath); wErr == nil && !wInfo.IsDir() && wInfo.Size() > 0 {
				if copyErr := copyFileWithSync(walPath, prePath+"-wal"); copyErr != nil {
					return fmt.Errorf("backup existing db wal before restore: %w", copyErr)
				}
			}
		}
	}

	for _, suffix := range []string{"-wal", "-shm"} {
		if rmErr := os.Remove(dbPath + suffix); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("remove stale sqlite sidecar %s: %w", suffix, rmErr)
		}
	}
	if err := os.Rename(pendingPath, dbPath); err != nil {
		return fmt.Errorf("swap pending restore into place: %w", err)
	}
	applog.L("db").Info("applied pending SQLite database restore", "db_path", dbPath)
	return nil
}

func checkpointExistingWAL(dbPath string) bool {
	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(dbPath),
		RawQuery: "_pragma=busy_timeout(5000)",
	}
	tmpDB, err := sql.Open("sqlite", u.String())
	if err != nil {
		return false
	}
	defer tmpDB.Close()
	var busy, logPages, checkpointed int
	err = tmpDB.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logPages, &checkpointed)
	if err != nil || busy != 0 {
		applog.L("db").Warn("sqlite wal checkpoint incomplete",
			"busy", busy,
			"log_pages", logPages,
			"checkpointed", checkpointed,
			"error", applog.RedactError(err),
		)
		return false
	}
	return true
}
