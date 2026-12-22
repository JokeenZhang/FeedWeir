package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const (
	SecretWebDAVPassword     = "webdav_password"
	SecretWebDAVLastBackupAt = "webdav_last_backup_at"
	SecretWebDAVLastError    = "webdav_last_error"
	SecretSettingsSyncSeq    = "settings_sync_seq"
	SecretSiYuanAPIToken     = "siyuan_api_token"
)

// SetUserSecret upserts a private per-user secret (never exposed through GetUserSettings or exports).
func (s *Store) SetUserSecret(ctx context.Context, userID int64, key, value string) error {
	if userID <= 0 {
		return fmt.Errorf("user_id is required")
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO user_secrets(user_id, key, value, updated_at)
		VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
	`, userID, key, value)
	return err
}

// GetUserSecret retrieves a per-user secret value; returns empty string and nil if absent.
func (s *Store) GetUserSecret(ctx context.Context, userID int64, key string) (string, error) {
	if userID <= 0 {
		return "", nil
	}
	var val string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM user_secrets WHERE user_id = ? AND key = ?`, userID, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

// HasUserSecret reports whether a non-empty per-user secret exists for key.
func (s *Store) HasUserSecret(ctx context.Context, userID int64, key string) (bool, error) {
	v, err := s.GetUserSecret(ctx, userID, key)
	if err != nil {
		return false, err
	}
	return v != "", nil
}

// DeleteUserSecret removes a per-user secret key.
func (s *Store) DeleteUserSecret(ctx context.Context, userID int64, key string) error {
	if userID <= 0 {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM user_secrets WHERE user_id = ? AND key = ?`, userID, key)
	return err
}

// RecordWebDAVBackupStatus saves the most recent WebDAV backup timestamp and optional error for userID.
func (s *Store) RecordWebDAVBackupStatus(ctx context.Context, userID int64, lastBackupAt, lastError string) error {
	if userID <= 0 {
		return nil
	}
	if lastBackupAt != "" {
		if err := s.SetUserSecret(ctx, userID, SecretWebDAVLastBackupAt, lastBackupAt); err != nil {
			return err
		}
	}
	if err := s.SetUserSecret(ctx, userID, SecretWebDAVLastError, lastError); err != nil {
		return err
	}
	return nil
}

// GetWebDAVBackupStatus returns the most recent WebDAV backup timestamp and error message for userID.
func (s *Store) GetWebDAVBackupStatus(ctx context.Context, userID int64) (string, string, error) {
	lastAt, err := s.GetUserSecret(ctx, userID, SecretWebDAVLastBackupAt)
	if err != nil {
		return "", "", err
	}
	lastErr, err := s.GetUserSecret(ctx, userID, SecretWebDAVLastError)
	if err != nil {
		return "", "", err
	}
	return lastAt, lastErr, nil
}
