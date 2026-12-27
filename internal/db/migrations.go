package db

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
)

// MigrationRecord represents a recorded schema migration entry.
type MigrationRecord struct {
	Version   int       `json:"version"`
	Name      string    `json:"name"`
	AppliedAt time.Time `json:"applied_at"`
}

type schemaMigration struct {
	Version int
	Name    string
	Up      func(ctx context.Context, s *Store) error
}

const createSchemaMigrationsSQL = `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
`

var registeredMigrations = []schemaMigration{
	{
		Version: 1,
		Name:    "v0001_baseline",
		Up:      migrateV0001Baseline,
	},
}

func runBaselineEnsures(ctx context.Context, s *Store) error {
	steps := []struct {
		name string
		fn   func(context.Context) error
	}{
		{"ensureSessionColumns", s.ensureSessionColumns},
		{"ensureFeedColumns", s.ensureFeedColumns},
		{"ensureEntryColumns", s.ensureEntryColumns},
		{"ensureSyncTables", s.ensureSyncTables},
		{"ensureAnnotationsTable", s.ensureAnnotationsTable},
		{"ensureEntryLinksTable", s.ensureEntryLinksTable},
		{"ensureEntryEmbeddingsTable", s.ensureEntryEmbeddingsTable},
		{"ensureUserSecretsTable", s.ensureUserSecretsTable},
		{"ensureUnsubscribedHistoryTable", s.ensureUnsubscribedHistoryTable},
		{"ensureFeedArchiveRulesTable", s.ensureFeedArchiveRulesTable},
		{"ensureIngestRulesTable", s.ensureIngestRulesTable},
		{"ensureSiYuanTables", s.ensureSiYuanTables},
		{"ensurePrunedEntryGUIDsTable", s.ensurePrunedEntryGUIDsTable},
		{"ensurePerformanceIndexes", s.ensurePerformanceIndexes},
		{"ensureContentlessFTS", s.ensureContentlessFTS},
	}
	for _, step := range steps {
		if err := step.fn(ctx); err != nil {
			return fmt.Errorf("%s: %w", step.name, err)
		}
	}
	return s.ensureDefaultSettings(ctx)
}

func migrateV0001Baseline(ctx context.Context, s *Store) error {
	var userVer int
	if err := s.DB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&userVer); err != nil {
		return err
	}

	if userVer >= 2 {
		if _, err := s.DB.ExecContext(ctx, schemaV2SQL); err != nil {
			return err
		}
		return runBaselineEnsures(ctx, s)
	}

	var usersTableCount int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='users'`).Scan(&usersTableCount); err != nil {
		return err
	}

	if usersTableCount == 0 {
		applog.L("db").Info("initializing database schema", "to_version", 2)
		if _, err := s.DB.ExecContext(ctx, schemaV2SQL); err != nil {
			return err
		}
		if _, err := s.DB.ExecContext(ctx, `PRAGMA user_version = 2`); err != nil {
			return err
		}
		return runBaselineEnsures(ctx, s)
	}

	return s.migrateV1ToV2(ctx)
}

func (s *Store) migrate(ctx context.Context) error {
	return s.runMigrations(ctx, registeredMigrations)
}

func (s *Store) backupBeforeIncrementalMigration(ctx context.Context, targetVersion int) {
	if s.BackupsDir == "" {
		return
	}
	dest := filepath.Join(
		s.BackupsDir,
		fmt.Sprintf("pre-migrate-v%04d-%s.db", targetVersion, time.Now().UTC().Format("20060102-150405")),
	)
	escaped := strings.ReplaceAll(filepath.ToSlash(dest), "'", "''")
	if _, err := s.DB.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
		applog.L("db").Warn("pre-migration backup failed",
			"target_version", targetVersion,
			"dest", dest,
			"error", applog.RedactError(err),
		)
		return
	}
	applog.L("db").Info("pre-migration backup created",
		"target_version", targetVersion,
		"dest", dest,
	)
}

func (s *Store) runMigrations(ctx context.Context, migrations []schemaMigration) error {
	if _, err := s.DB.ExecContext(ctx, createSchemaMigrationsSQL); err != nil {
		return fmt.Errorf("create schema_migrations table: %w", err)
	}

	applied := make(map[int]bool)
	rows, err := s.DB.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("query applied migrations: %w", err)
	}
	for rows.Next() {
		var ver int
		if scanErr := rows.Scan(&ver); scanErr != nil {
			rows.Close()
			return fmt.Errorf("scan applied migration version: %w", scanErr)
		}
		applied[ver] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate applied migrations: %w", err)
	}

	var pending []schemaMigration
	for _, m := range migrations {
		if !applied[m.Version] {
			pending = append(pending, m)
		}
	}
	if len(pending) > 0 && pending[0].Version > 1 {
		s.backupBeforeIncrementalMigration(ctx, pending[0].Version)
	}

	dbLog := applog.L("db")
	for _, m := range pending {
		start := time.Now()
		dbLog.Info("applying schema migration", "version", m.Version, "name", m.Name)
		if err := m.Up(ctx, s); err != nil {
			dbLog.Error("schema migration failed",
				"version", m.Version,
				"name", m.Name,
				"error", applog.RedactError(err),
			)
			return fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
		}
		if _, err := s.DB.ExecContext(ctx,
			`INSERT OR IGNORE INTO schema_migrations(version, name) VALUES (?, ?)`,
			m.Version, m.Name,
		); err != nil {
			return fmt.Errorf("record migration %d (%s): %w", m.Version, m.Name, err)
		}
		dbLog.Info("schema migration applied",
			"version", m.Version,
			"name", m.Name,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	}

	// Keep default settings seeding lightweight on fast restarts after baseline is recorded.
	return s.ensureDefaultSettings(ctx)
}

// AppliedMigrations returns all recorded schema migrations ordered by version ascending.
func (s *Store) AppliedMigrations(ctx context.Context) ([]MigrationRecord, error) {
	rows, err := s.readDB().QueryContext(ctx,
		`SELECT version, name, applied_at FROM schema_migrations ORDER BY version ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []MigrationRecord{}
	for rows.Next() {
		var rec MigrationRecord
		if err := rows.Scan(&rec.Version, &rec.Name, &rec.AppliedAt); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
