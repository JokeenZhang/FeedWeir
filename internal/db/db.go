package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"github.com/feedweir/feedweir/internal/applog"
	_ "modernc.org/sqlite"
)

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
	backupMu   sync.Mutex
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

	cacheMB := opts.CacheSizeMB
	if cacheMB <= 0 {
		cacheMB = 32
	}
	cacheKB := cacheMB * 1024

	dbPath := filepath.Join(dataDir, "feedweir.db")
	rawQuery := fmt.Sprintf(
		"_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-%d)&_pragma=wal_autocheckpoint(2000)&_pragma=auto_vacuum(INCREMENTAL)",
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
	if migrated, migErr := store.MigrateLegacyAssetsToFeedDirs(context.Background()); migErr != nil {
		applog.L("db").Warn("legacy asset migration incomplete", "migrated", migrated, "error", applog.RedactError(migErr))
	} else if migrated > 0 {
		applog.L("db").Info("migrated legacy assets into per-feed directories", "migrated", migrated)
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

// Close closes the underlying database connection.
func (s *Store) Close() error {
	if s.DB == nil {
		return nil
	}
	return s.DB.Close()
}
