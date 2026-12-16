package webdav

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
	"github.com/feedweir/feedweir/internal/opml"
)

var (
	validBackupFilename = regexp.MustCompile(`^feedweir-(profile|full)-[a-zA-Z0-9._-]+\.(json|zip)$`)
	safeUserSlugChars   = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)
	stampInFilenameRe   = regexp.MustCompile(`(\d{8}-\d{6})\.(?:json|zip)$`)
)

func extractBackupTimestamp(name string) string {
	if m := stampInFilenameRe.FindStringSubmatch(name); len(m) == 2 {
		return m[1]
	}
	return ""
}

const (
	maxProfileRestoreBytes = 32 * 1024 * 1024
	maxFullZipRestoreBytes = 256 * 1024 * 1024
	maxZIPInnerMetaBytes   = 64 * 1024 * 1024
	maxZIPInnerOPMLBytes   = 16 * 1024 * 1024
)

// IsValidBackupFilename verifies name matches the strict FeedWeir WebDAV backup naming convention.
func IsValidBackupFilename(name string) bool {
	if name == "" || filepath.Base(name) != name {
		return false
	}
	return validBackupFilename.MatchString(name)
}

func userFileSlug(username string, userID int64) string {
	cleaned := safeUserSlugChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(username)), "-")
	cleaned = strings.Trim(cleaned, "-_")
	if cleaned == "" {
		return fmt.Sprintf("u%d", userID)
	}
	if len(cleaned) > 24 {
		cleaned = cleaned[:24]
	}
	return fmt.Sprintf("%s-u%d", cleaned, userID)
}

// ConfigView exposes per-user WebDAV settings without ever returning the plaintext password.
type ConfigView struct {
	Enabled      bool   `json:"enabled"`
	URL          string `json:"url"`
	Username     string `json:"username"`
	HasPassword  bool   `json:"has_password"`
	Path         string `json:"path"`
	Mode         string `json:"mode"`
	KeepCount    int    `json:"keep_count"`
	LastBackupAt string `json:"last_backup_at,omitempty"`
	LastError    string `json:"last_error,omitempty"`
}

// ResolvedUserConfig holds full WebDAV execution parameters for a single user.
type ResolvedUserConfig struct {
	View      ConfigView
	ClientCfg ClientConfig
}

// BackupResult summarizes an uploaded WebDAV backup.
type BackupResult struct {
	Filename   string `json:"filename"`
	Mode       string `json:"mode"`
	SizeBytes  int64  `json:"size_bytes"`
	UploadedAt string `json:"uploaded_at"`
	Rotated    int    `json:"rotated"`
}

// RestoreSummary describes what was restored from a WebDAV backup file.
type RestoreSummary struct {
	Filename         string `json:"filename"`
	Mode             string `json:"mode"`
	RestoredSettings int    `json:"restored_settings"`
	ImportedFeeds    int    `json:"imported_feeds"`
	RestoredFeeds    int    `json:"restored_feeds"`
	SkippedFeeds     int    `json:"skipped_feeds"`
	CreatedFolders   int    `json:"created_folders"`
	RestoredTags     int    `json:"restored_tags"`
}

// ProfileSnapshot defines the lightweight JSON backup payload.
type ProfileSnapshot struct {
	Version     int                  `json:"version"`
	ExportedAt  string               `json:"exported_at"`
	App         string               `json:"app"`
	Username    string               `json:"username"`
	Settings    map[string]string    `json:"settings"`
	OPML        string               `json:"opml"`
	Folders     []db.Folder          `json:"folders"`
	Tags        []db.Tag             `json:"tags"`
	Annotations []db.EntryAnnotation `json:"annotations"`
}

// LoadUserConfig loads a user's WebDAV settings, write-only password, and last run status.
func LoadUserConfig(ctx context.Context, store *db.Store, userID int64, proxyURL string, allowPrivate bool) (*ResolvedUserConfig, error) {
	settings, err := store.GetUserSettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	pwd, err := store.GetUserSecret(ctx, userID, db.SecretWebDAVPassword)
	if err != nil {
		return nil, err
	}
	lastAt, lastErr, err := store.GetWebDAVBackupStatus(ctx, userID)
	if err != nil {
		return nil, err
	}
	keepCount, _ := strconv.Atoi(settings["webdav_keep_count"])
	if keepCount < 1 || keepCount > 100 {
		keepCount = 10
	}
	mode := settings["webdav_mode"]
	if mode != "full" {
		mode = "profile"
	}
	view := ConfigView{
		Enabled:      settings["webdav_enabled"] == "true",
		URL:          strings.TrimSpace(settings["webdav_url"]),
		Username:     strings.TrimSpace(settings["webdav_username"]),
		HasPassword:  pwd != "",
		Path:         strings.TrimSpace(settings["webdav_path"]),
		Mode:         mode,
		KeepCount:    keepCount,
		LastBackupAt: lastAt,
		LastError:    lastErr,
	}
	if view.Path == "" {
		view.Path = "/FeedWeir"
	}
	return &ResolvedUserConfig{
		View: view,
		ClientCfg: ClientConfig{
			URL:          view.URL,
			Username:     view.Username,
			Password:     pwd,
			Path:         view.Path,
			ProxyURL:     proxyURL,
			AllowPrivate: allowPrivate,
		},
	}, nil
}

// RunBackupForUser executes a lightweight or full WebDAV backup and rotates old snapshots for userID.
func RunBackupForUser(ctx context.Context, store *db.Store, userID int64, username, modeOverride, proxyURL string, allowPrivate bool) (*BackupResult, error) {
	cfg, err := LoadUserConfig(ctx, store, userID, proxyURL, allowPrivate)
	if err != nil {
		return nil, err
	}
	mode := cfg.View.Mode
	if modeOverride == "profile" || modeOverride == "full" {
		mode = modeOverride
	}

	client, err := NewClient(cfg.ClientCfg)
	if err != nil {
		_ = store.RecordWebDAVBackupStatus(ctx, userID, "", err.Error())
		return nil, err
	}

	stamp := time.Now().UTC().Format("20060102-150405")
	slug := userFileSlug(username, userID)

	var filename string
	var sizeBytes int64
	if mode == "full" {
		filename = fmt.Sprintf("feedweir-full-%s-%s.zip", slug, stamp)
		prep, prepErr := exporter.PrepareArchive(ctx, store, userID)
		if prepErr != nil {
			_ = store.RecordWebDAVBackupStatus(ctx, userID, "", prepErr.Error())
			return nil, prepErr
		}
		tmpFile, tmpErr := os.CreateTemp("", "feedweir-webdav-*.zip")
		if tmpErr != nil {
			_ = store.RecordWebDAVBackupStatus(ctx, userID, "", tmpErr.Error())
			return nil, tmpErr
		}
		tmpPath := tmpFile.Name()
		defer func() {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}()
		if writeErr := prep.WriteZIP(tmpFile); writeErr != nil {
			_ = store.RecordWebDAVBackupStatus(ctx, userID, "", writeErr.Error())
			return nil, writeErr
		}
		if _, seekErr := tmpFile.Seek(0, io.SeekStart); seekErr != nil {
			return nil, seekErr
		}
		info, statErr := tmpFile.Stat()
		if statErr != nil {
			return nil, statErr
		}
		sizeBytes = info.Size()
		if upErr := client.Upload(ctx, filename, "application/zip", tmpFile, sizeBytes); upErr != nil {
			_ = store.RecordWebDAVBackupStatus(ctx, userID, "", upErr.Error())
			return nil, upErr
		}
	} else {
		mode = "profile"
		filename = fmt.Sprintf("feedweir-profile-%s-%s.json", slug, stamp)
		payload, buildErr := buildProfileSnapshotBytes(ctx, store, userID, username)
		if buildErr != nil {
			_ = store.RecordWebDAVBackupStatus(ctx, userID, "", buildErr.Error())
			return nil, buildErr
		}
		sizeBytes = int64(len(payload))
		if upErr := client.Upload(ctx, filename, "application/json; charset=utf-8", bytes.NewReader(payload), sizeBytes); upErr != nil {
			_ = store.RecordWebDAVBackupStatus(ctx, userID, "", upErr.Error())
			return nil, upErr
		}
	}

	rotated := 0
	if files, listErr := client.ListFiles(ctx); listErr == nil {
		profilePrefix := "feedweir-profile-" + slug + "-"
		fullPrefix := "feedweir-full-" + slug + "-"
		var userFiles []RemoteFile
		for _, f := range files {
			if strings.HasPrefix(f.Name, profilePrefix) || strings.HasPrefix(f.Name, fullPrefix) {
				userFiles = append(userFiles, f)
			}
		}
		sort.Slice(userFiles, func(i, j int) bool {
			if !userFiles[i].ModifiedAt.Equal(userFiles[j].ModifiedAt) {
				return userFiles[i].ModifiedAt.After(userFiles[j].ModifiedAt)
			}
			si, sj := extractBackupTimestamp(userFiles[i].Name), extractBackupTimestamp(userFiles[j].Name)
			if si != sj {
				return si > sj
			}
			return userFiles[i].Name > userFiles[j].Name
		})
		if len(userFiles) > cfg.View.KeepCount {
			for _, old := range userFiles[cfg.View.KeepCount:] {
				if delErr := client.Delete(ctx, old.Name); delErr == nil {
					rotated++
				}
			}
		}
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	_ = store.RecordWebDAVBackupStatus(ctx, userID, nowStr, "")
	return &BackupResult{
		Filename:   filename,
		Mode:       mode,
		SizeBytes:  sizeBytes,
		UploadedAt: nowStr,
		Rotated:    rotated,
	}, nil
}

func buildProfileSnapshotBytes(ctx context.Context, store *db.Store, userID int64, username string) ([]byte, error) {
	opmlBytes, err := opml.Export(ctx, store, userID)
	if err != nil {
		return nil, fmt.Errorf("export opml: %w", err)
	}
	settings, err := store.GetUserSettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	delete(settings, "webdav_password")

	folders, err := loadUserFolders(ctx, store, userID)
	if err != nil {
		return nil, err
	}
	tags, err := loadUserTags(ctx, store, userID)
	if err != nil {
		return nil, err
	}
	annotations, err := store.ListAllAnnotationsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	snap := ProfileSnapshot{
		Version:     1,
		ExportedAt:  time.Now().UTC().Format(time.RFC3339),
		App:         "FeedWeir (讯堰)",
		Username:    username,
		Settings:    settings,
		OPML:        string(opmlBytes),
		Folders:     folders,
		Tags:        tags,
		Annotations: annotations,
	}
	return json.MarshalIndent(snap, "", "  ")
}

// ListBackupsForUser lists remote WebDAV backup files owned by userID.
func ListBackupsForUser(ctx context.Context, store *db.Store, userID int64, username, proxyURL string, allowPrivate bool) ([]RemoteFile, error) {
	cfg, err := LoadUserConfig(ctx, store, userID, proxyURL, allowPrivate)
	if err != nil {
		return nil, err
	}
	client, err := NewClient(cfg.ClientCfg)
	if err != nil {
		return nil, err
	}
	files, err := client.ListFiles(ctx)
	if err != nil {
		return nil, err
	}
	slug := userFileSlug(username, userID)
	profilePrefix := "feedweir-profile-" + slug + "-"
	fullPrefix := "feedweir-full-" + slug + "-"
	out := []RemoteFile{}
	for _, f := range files {
		// Scope to this user's own backups (plus legacy archives created without u-suffix if matching filename pattern).
		if strings.HasPrefix(f.Name, profilePrefix) || strings.HasPrefix(f.Name, fullPrefix) {
			out = append(out, f)
		}
	}
	return out, nil
}

// RestoreBackupForUser downloads filename from WebDAV and restores personal settings, OPML subscriptions/folders, and tags.
func RestoreBackupForUser(ctx context.Context, store *db.Store, userID int64, username, filename, proxyURL string, allowPrivate bool) (*RestoreSummary, error) {
	if !IsValidBackupFilename(filename) {
		return nil, fmt.Errorf("非法的备份文件名")
	}
	slug := userFileSlug(username, userID)
	if !strings.HasPrefix(filename, "feedweir-profile-"+slug+"-") && !strings.HasPrefix(filename, "feedweir-full-"+slug+"-") {
		return nil, errors.New("只能恢复当前账号名下的云端备份文件")
	}

	cfg, err := LoadUserConfig(ctx, store, userID, proxyURL, allowPrivate)
	if err != nil {
		return nil, err
	}
	client, err := NewClient(cfg.ClientCfg)
	if err != nil {
		return nil, err
	}

	isZip := strings.HasSuffix(strings.ToLower(filename), ".zip")
	maxBytes := int64(maxProfileRestoreBytes)
	if isZip {
		maxBytes = maxFullZipRestoreBytes
	}
	raw, err := client.Download(ctx, filename, maxBytes)
	if err != nil {
		return nil, err
	}

	var restoredSettingsMap map[string]string
	var opmlBytes []byte
	var restoredTagList []db.Tag
	mode := "profile"

	if isZip {
		mode = "full"
		settings, xmlBytes, tags, parseErr := extractFromFullZIP(raw)
		if parseErr != nil {
			return nil, parseErr
		}
		restoredSettingsMap = settings
		opmlBytes = xmlBytes
		restoredTagList = tags
	} else {
		var snap ProfileSnapshot
		if uErr := json.Unmarshal(raw, &snap); uErr != nil {
			return nil, fmt.Errorf("解析轻量备份 JSON 失败: %w", uErr)
		}
		restoredSettingsMap = snap.Settings
		opmlBytes = []byte(snap.OPML)
		restoredTagList = snap.Tags
	}

	summary := &RestoreSummary{
		Filename: filename,
		Mode:     mode,
	}

	_, hasThemeMode := restoredSettingsMap["theme_mode"]
	restoreKeys := make([]string, 0, len(restoredSettingsMap))
	for k := range restoredSettingsMap {
		if !db.IsUserSettingKey(k) || strings.HasPrefix(k, "webdav_") {
			continue
		}
		if k == "theme" && hasThemeMode {
			continue
		}
		restoreKeys = append(restoreKeys, k)
	}
	sort.Strings(restoreKeys)
	for _, k := range restoreKeys {
		v := restoredSettingsMap[k]
		if err := store.UpdateSettingsForUser(ctx, userID, false, map[string]string{k: v}); err != nil {
			if errors.Is(err, db.ErrInvalidSetting) {
				continue
			}
			return nil, err
		}
		summary.RestoredSettings++
	}

	if len(bytes.TrimSpace(opmlBytes)) > 0 {
		impRes, impErr := opml.Import(ctx, store, userID, bytes.NewReader(opmlBytes))
		if impErr != nil {
			return nil, fmt.Errorf("恢复订阅 OPML 失败: %w", impErr)
		}
		summary.ImportedFeeds = impRes.ImportedFeeds
		summary.RestoredFeeds = impRes.RestoredFeeds
		summary.SkippedFeeds = impRes.SkippedFeeds
		summary.CreatedFolders = impRes.CreatedFolders
	}

	for _, tg := range restoredTagList {
		name := strings.TrimSpace(tg.Name)
		if name == "" {
			continue
		}
		color := strings.TrimSpace(tg.Color)
		if color == "" {
			color = "#0ea5e9"
		}
		res, tagErr := store.DB.ExecContext(ctx,
			`INSERT OR IGNORE INTO tags(user_id, name, color) VALUES (?, ?, ?)`,
			userID, name, color,
		)
		if tagErr != nil {
			return nil, tagErr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			summary.RestoredTags++
		}
	}

	return summary, nil
}

func extractFromFullZIP(raw []byte) (map[string]string, []byte, []db.Tag, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("解析全量归档 ZIP 失败: %w", err)
	}
	var opmlBytes []byte
	var metaSettings map[string]string
	var metaTags []db.Tag

	for _, f := range zr.File {
		switch f.Name {
		case "subscriptions.opml":
			rc, oErr := f.Open()
			if oErr != nil {
				return nil, nil, nil, oErr
			}
			b, rErr := io.ReadAll(io.LimitReader(rc, maxZIPInnerOPMLBytes+1))
			rc.Close()
			if rErr != nil {
				return nil, nil, nil, rErr
			}
			if int64(len(b)) > maxZIPInnerOPMLBytes {
				return nil, nil, nil, errors.New("ZIP 内 subscriptions.opml 超出大小限制")
			}
			opmlBytes = b
		case "metadata.json":
			rc, oErr := f.Open()
			if oErr != nil {
				return nil, nil, nil, oErr
			}
			b, rErr := io.ReadAll(io.LimitReader(rc, maxZIPInnerMetaBytes+1))
			rc.Close()
			if rErr != nil {
				return nil, nil, nil, rErr
			}
			if int64(len(b)) > maxZIPInnerMetaBytes {
				return nil, nil, nil, errors.New("ZIP 内 metadata.json 超出大小限制")
			}
			var meta struct {
				Settings map[string]string `json:"settings"`
				Tags     []db.Tag          `json:"tags"`
			}
			if jErr := json.Unmarshal(b, &meta); jErr != nil {
				return nil, nil, nil, fmt.Errorf("解析 metadata.json 失败: %w", jErr)
			}
			metaSettings = meta.Settings
			metaTags = meta.Tags
		}
	}
	return metaSettings, opmlBytes, metaTags, nil
}

// RunScheduledBackups runs automatic WebDAV backups for every active user with webdav_enabled=true.
func RunScheduledBackups(ctx context.Context, store *db.Store, defaultProxy string, allowPrivate bool) {
	rows, err := store.DB.QueryContext(ctx, `
		SELECT u.id, u.username
		FROM users u
		JOIN user_settings us ON us.user_id = u.id AND us.key = 'webdav_enabled' AND us.value = 'true'
		WHERE u.disabled = 0
		ORDER BY u.id ASC
	`)
	if err != nil {
		applog.L("webdav").Error("scheduled webdav backup query failed", "error", applog.RedactError(err))
		return
	}
	type targetUser struct {
		id       int64
		username string
	}
	var users []targetUser
	for rows.Next() {
		var u targetUser
		if scanErr := rows.Scan(&u.id, &u.username); scanErr == nil {
			users = append(users, u)
		}
	}
	rows.Close()

	for _, u := range users {
		if ctx.Err() != nil {
			return
		}
		if res, bErr := RunBackupForUser(ctx, store, u.id, u.username, "", defaultProxy, allowPrivate); bErr != nil {
			applog.L("webdav").Error("webdav auto backup failed", "user_id", u.id, "error", applog.RedactError(bErr))
		} else if res != nil {
			applog.L("webdav").Info("webdav auto backup completed", "user_id", u.id, "mode", res.Mode, "size_bytes", res.SizeBytes, "rotated", res.Rotated)
		}
	}
}

func loadUserFolders(ctx context.Context, store *db.Store, userID int64) ([]db.Folder, error) {
	rows, err := store.DB.QueryContext(ctx, `SELECT id, user_id, name, sort_order, created_at FROM folders WHERE user_id = ? ORDER BY sort_order ASC, id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []db.Folder{}
	for rows.Next() {
		var f db.Folder
		if err := rows.Scan(&f.ID, &f.UserID, &f.Name, &f.SortOrder, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func loadUserTags(ctx context.Context, store *db.Store, userID int64) ([]db.Tag, error) {
	rows, err := store.DB.QueryContext(ctx, `SELECT id, user_id, name, color, created_at FROM tags WHERE user_id = ? ORDER BY id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []db.Tag{}
	for rows.Next() {
		var t db.Tag
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
