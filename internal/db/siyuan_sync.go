package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// SiYuanConfig holds per-user configuration for syncing protected articles to a SiYuan Note kernel.
type SiYuanConfig struct {
	UserID             int64      `json:"user_id"`
	Enabled            bool       `json:"enabled"`
	BaseURL            string     `json:"base_url"`
	NotebookID         string     `json:"notebook_id"`
	PathPrefix         string     `json:"path_prefix"`
	AutoOnReadLater    bool       `json:"auto_on_read_later"`
	AutoOnArchiveMedia bool       `json:"auto_on_archive_media"`
	AutoOnAnnotation   bool       `json:"auto_on_annotation"`
	AutoOnTag          string     `json:"auto_on_tag"`
	UploadAssets       bool       `json:"upload_assets"`
	LastSyncAt         *time.Time `json:"last_sync_at,omitempty"`
	LastError          string     `json:"last_error"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// SiYuanConfigView is the API-safe DTO exposing token presence and sync counts without secrets.
type SiYuanConfigView struct {
	SiYuanConfig
	HasToken    bool `json:"has_token"`
	SyncedCount int  `json:"synced_count"`
	FailedCount int  `json:"failed_count"`
}

// SiYuanSyncEntry records the mapping between a FeedWeir entry and its synced SiYuan document.
type SiYuanSyncEntry struct {
	UserID      int64      `json:"user_id"`
	EntryID     int64      `json:"entry_id"`
	SiYuanDocID string     `json:"siyuan_doc_id"`
	SiYuanPath  string     `json:"siyuan_path"`
	ContentHash string     `json:"content_hash"`
	SyncedAt    *time.Time `json:"synced_at,omitempty"`
	LastError   string     `json:"last_error"`
}

func (s *Store) ensureSiYuanTables(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS siyuan_configs (
			user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
			enabled INTEGER NOT NULL DEFAULT 0,
			base_url TEXT NOT NULL DEFAULT '',
			notebook_id TEXT NOT NULL DEFAULT '',
			path_prefix TEXT NOT NULL DEFAULT '/FeedWeir',
			auto_on_read_later INTEGER NOT NULL DEFAULT 1,
			auto_on_archive_media INTEGER NOT NULL DEFAULT 1,
			auto_on_annotation INTEGER NOT NULL DEFAULT 1,
			auto_on_tag TEXT NOT NULL DEFAULT '',
			upload_assets INTEGER NOT NULL DEFAULT 1,
			last_sync_at DATETIME,
			last_error TEXT NOT NULL DEFAULT '',
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE IF NOT EXISTS siyuan_sync_entries (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			siyuan_doc_id TEXT NOT NULL DEFAULT '',
			siyuan_path TEXT NOT NULL DEFAULT '',
			content_hash TEXT NOT NULL DEFAULT '',
			synced_at DATETIME,
			last_error TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (user_id, entry_id)
		);
		CREATE INDEX IF NOT EXISTS idx_siyuan_sync_entries_user_err ON siyuan_sync_entries(user_id, last_error);
	`)
	return err
}

func defaultSiYuanConfig(userID int64) *SiYuanConfig {
	return &SiYuanConfig{
		UserID:             userID,
		Enabled:            false,
		PathPrefix:         "/FeedWeir",
		AutoOnReadLater:    true,
		AutoOnArchiveMedia: true,
		AutoOnAnnotation:   true,
		UploadAssets:       true,
	}
}

// GetSiYuanConfig returns the user's SiYuan sync configuration merged with safe defaults.
func (s *Store) GetSiYuanConfig(ctx context.Context, userID int64) (*SiYuanConfig, error) {
	var cfg SiYuanConfig
	var enabled, onReadLater, onArchMedia, onAnn, uploadAssets int
	var lastSyncAt sql.NullTime
	err := s.readDB().QueryRowContext(ctx, `
		SELECT user_id, enabled, base_url, notebook_id, path_prefix,
		       auto_on_read_later, auto_on_archive_media, auto_on_annotation, auto_on_tag,
		       upload_assets, last_sync_at, last_error, updated_at
		FROM siyuan_configs
		WHERE user_id = ?
	`, userID).Scan(
		&cfg.UserID, &enabled, &cfg.BaseURL, &cfg.NotebookID, &cfg.PathPrefix,
		&onReadLater, &onArchMedia, &onAnn, &cfg.AutoOnTag,
		&uploadAssets, &lastSyncAt, &cfg.LastError, &cfg.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultSiYuanConfig(userID), nil
	}
	if err != nil {
		return nil, err
	}
	cfg.Enabled = enabled != 0
	cfg.AutoOnReadLater = onReadLater != 0
	cfg.AutoOnArchiveMedia = onArchMedia != 0
	cfg.AutoOnAnnotation = onAnn != 0
	cfg.UploadAssets = uploadAssets != 0
	if lastSyncAt.Valid {
		t := lastSyncAt.Time.UTC()
		cfg.LastSyncAt = &t
	}
	cfg.UpdatedAt = cfg.UpdatedAt.UTC()
	if strings.TrimSpace(cfg.PathPrefix) == "" {
		cfg.PathPrefix = "/FeedWeir"
	}
	return &cfg, nil
}

// SaveSiYuanConfig upserts the user's SiYuan sync configuration.
func (s *Store) SaveSiYuanConfig(ctx context.Context, userID int64, cfg SiYuanConfig) (*SiYuanConfig, error) {
	prefix := strings.TrimSpace(cfg.PathPrefix)
	if prefix == "" {
		prefix = "/FeedWeir"
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO siyuan_configs(
			user_id, enabled, base_url, notebook_id, path_prefix,
			auto_on_read_later, auto_on_archive_media, auto_on_annotation, auto_on_tag,
			upload_assets, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id) DO UPDATE SET
			enabled = excluded.enabled,
			base_url = excluded.base_url,
			notebook_id = excluded.notebook_id,
			path_prefix = excluded.path_prefix,
			auto_on_read_later = excluded.auto_on_read_later,
			auto_on_archive_media = excluded.auto_on_archive_media,
			auto_on_annotation = excluded.auto_on_annotation,
			auto_on_tag = excluded.auto_on_tag,
			upload_assets = excluded.upload_assets,
			updated_at = CURRENT_TIMESTAMP
	`, userID,
		boolToIntDB(cfg.Enabled),
		strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		strings.TrimSpace(cfg.NotebookID),
		prefix,
		boolToIntDB(cfg.AutoOnReadLater),
		boolToIntDB(cfg.AutoOnArchiveMedia),
		boolToIntDB(cfg.AutoOnAnnotation),
		strings.TrimSpace(cfg.AutoOnTag),
		boolToIntDB(cfg.UploadAssets),
	)
	if err != nil {
		return nil, err
	}
	return s.GetSiYuanConfig(ctx, userID)
}

// GetSiYuanStats returns synced and failed entry counts strictly scoped to userID.
func (s *Store) GetSiYuanStats(ctx context.Context, userID int64) (int, int, error) {
	var synced, failed int
	err := s.readDB().QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN siyuan_doc_id != '' AND last_error = '' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN last_error != '' THEN 1 ELSE 0 END), 0)
		FROM siyuan_sync_entries
		WHERE user_id = ?
	`, userID).Scan(&synced, &failed)
	return synced, failed, err
}

// RecordSiYuanLastStatus saves the latest sync timestamp (on success) and optional error message for userID.
func (s *Store) RecordSiYuanLastStatus(ctx context.Context, userID int64, lastErr string) error {
	if strings.TrimSpace(lastErr) == "" {
		_, err := s.DB.ExecContext(ctx, `
			UPDATE siyuan_configs
			SET last_sync_at = CURRENT_TIMESTAMP, last_error = '', updated_at = CURRENT_TIMESTAMP
			WHERE user_id = ?
		`, userID)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE siyuan_configs
		SET last_error = ?, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = ?
	`, strings.TrimSpace(lastErr), userID)
	return err
}

// GetSiYuanSyncEntry returns the sync mapping for (userID, entryID), or nil if not synced yet.
func (s *Store) GetSiYuanSyncEntry(ctx context.Context, userID, entryID int64) (*SiYuanSyncEntry, error) {
	var rec SiYuanSyncEntry
	var syncedAt sql.NullTime
	err := s.readDB().QueryRowContext(ctx, `
		SELECT user_id, entry_id, siyuan_doc_id, siyuan_path, content_hash, synced_at, last_error
		FROM siyuan_sync_entries
		WHERE user_id = ? AND entry_id = ?
	`, userID, entryID).Scan(
		&rec.UserID, &rec.EntryID, &rec.SiYuanDocID, &rec.SiYuanPath, &rec.ContentHash, &syncedAt, &rec.LastError,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if syncedAt.Valid {
		t := syncedAt.Time.UTC()
		rec.SyncedAt = &t
	}
	return &rec, nil
}

// UpsertSiYuanSyncEntry inserts or updates the mapping row for (userID, entryID).
func (s *Store) UpsertSiYuanSyncEntry(ctx context.Context, rec SiYuanSyncEntry) error {
	var syncedAt any
	if rec.SyncedAt != nil {
		syncedAt = rec.SyncedAt.UTC()
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO siyuan_sync_entries(
			user_id, entry_id, siyuan_doc_id, siyuan_path, content_hash, synced_at, last_error
		) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, entry_id) DO UPDATE SET
			siyuan_doc_id = CASE WHEN excluded.siyuan_doc_id != '' THEN excluded.siyuan_doc_id ELSE siyuan_sync_entries.siyuan_doc_id END,
			siyuan_path = CASE WHEN excluded.siyuan_path != '' THEN excluded.siyuan_path ELSE siyuan_sync_entries.siyuan_path END,
			content_hash = CASE WHEN excluded.content_hash != '' THEN excluded.content_hash ELSE siyuan_sync_entries.content_hash END,
			synced_at = COALESCE(excluded.synced_at, siyuan_sync_entries.synced_at),
			last_error = excluded.last_error
	`, rec.UserID, rec.EntryID, rec.SiYuanDocID, rec.SiYuanPath, rec.ContentHash, syncedAt, rec.LastError)
	return err
}

// ListUnsyncedProtectedEntryIDs returns protected entries owned by userID that are unsynced or failed.
func (s *Store) ListUnsyncedProtectedEntryIDs(ctx context.Context, userID int64, limit int) ([]int64, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT e.id
		FROM entries e
		LEFT JOIN siyuan_sync_entries se ON se.user_id = e.user_id AND se.entry_id = e.id
		WHERE e.user_id = ?
		  AND (
			e.is_read_later = 1
			OR e.is_media_pinned = 1
			OR EXISTS (SELECT 1 FROM entry_tags et WHERE et.entry_id = e.id)
			OR EXISTS (SELECT 1 FROM entry_annotations ea WHERE ea.entry_id = e.id AND ea.user_id = e.user_id)
			OR EXISTS (SELECT 1 FROM entry_links el WHERE el.user_id = e.user_id AND (el.source_entry_id = e.id OR el.target_entry_id = e.id))
		  )
		  AND (
			se.entry_id IS NULL
			OR se.siyuan_doc_id = ''
			OR se.last_error != ''
			OR (e.updated_at IS NOT NULL AND se.synced_at IS NOT NULL AND replace(substr(e.updated_at, 1, 19), 'T', ' ') > replace(substr(se.synced_at, 1, 19), 'T', ' '))
			OR EXISTS (
				SELECT 1 FROM entry_annotations ea
				WHERE ea.entry_id = e.id AND ea.user_id = e.user_id
				  AND se.synced_at IS NOT NULL
				  AND replace(substr(ea.updated_at, 1, 19), 'T', ' ') > replace(substr(se.synced_at, 1, 19), 'T', ' ')
			)
		  )
		ORDER BY e.published_at DESC, e.id DESC
		LIMIT ?
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if sErr := rows.Scan(&id); sErr != nil {
			return nil, sErr
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
