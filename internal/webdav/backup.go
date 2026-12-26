package webdav

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/opml"
	"github.com/feedweir/feedweir/internal/readability"
)

var (
	validBackupFilename = regexp.MustCompile(`^feedweir-(profile|full|db)-[a-zA-Z0-9._-]+\.(json|zip)$`)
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
	maxProfileRestoreBytes     = 32 * 1024 * 1024
	maxFullZipRestoreBytes     = 256 * 1024 * 1024
	maxDBZipRestoreBytes       = 512 * 1024 * 1024
	maxZIPInnerMetaBytes       = 64 * 1024 * 1024
	maxZIPInnerOPMLBytes       = 16 * 1024 * 1024
	maxSingleAssetRestoreBytes = 20 * 1024 * 1024
	maxRestoreAssetFiles       = 10000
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
	AssetScope   string `json:"asset_scope"`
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

// BackupOptions controls optional overrides and role checks for a WebDAV backup run.
type BackupOptions struct {
	ModeOverride       string
	AssetScopeOverride string
	IsAdmin            bool
}

// RestoreSummary describes what was restored from a WebDAV backup file.
type RestoreSummary struct {
	Filename            string `json:"filename"`
	Mode                string `json:"mode"`
	RestoredSettings    int    `json:"restored_settings"`
	ImportedFeeds       int    `json:"imported_feeds"`
	RestoredFeeds       int    `json:"restored_feeds"`
	SkippedFeeds        int    `json:"skipped_feeds"`
	CreatedFolders      int    `json:"created_folders"`
	RestoredTags        int    `json:"restored_tags"`
	RestoredEntries     int    `json:"restored_entries"`
	RestoredAnnotations int    `json:"restored_annotations"`
	RestoredLinks       int    `json:"restored_links,omitempty"`
	RestoredAssets      int    `json:"restored_assets"`
	RestartRequired     bool   `json:"restart_required,omitempty"`
	StagedPath          string `json:"staged_path,omitempty"`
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
	mode := strings.TrimSpace(settings["webdav_mode"])
	if mode != "full" && mode != "db" {
		mode = "profile"
	}
	assetScope := string(exporter.NormalizeAssetScope(settings["webdav_asset_scope"]))
	view := ConfigView{
		Enabled:      settings["webdav_enabled"] == "true",
		URL:          strings.TrimSpace(settings["webdav_url"]),
		Username:     strings.TrimSpace(settings["webdav_username"]),
		HasPassword:  pwd != "",
		Path:         strings.TrimSpace(settings["webdav_path"]),
		Mode:         mode,
		AssetScope:   assetScope,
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
	return RunBackupForUserWithOptions(ctx, store, userID, username, BackupOptions{ModeOverride: modeOverride}, proxyURL, allowPrivate)
}

// RunBackupForUserWithOptions executes a profile, full-archive, or admin-only db snapshot backup to WebDAV.
func RunBackupForUserWithOptions(ctx context.Context, store *db.Store, userID int64, username string, opts BackupOptions, proxyURL string, allowPrivate bool) (*BackupResult, error) {
	cfg, err := LoadUserConfig(ctx, store, userID, proxyURL, allowPrivate)
	if err != nil {
		return nil, err
	}
	mode := cfg.View.Mode
	if opts.ModeOverride == "profile" || opts.ModeOverride == "full" || opts.ModeOverride == "db" {
		mode = opts.ModeOverride
	}
	if mode == "db" && !opts.IsAdmin {
		return nil, errors.New("仅管理员可执行整库 SQLite 快照备份")
	}

	recordFailure := func(e error) error {
		if e != nil {
			_ = store.RecordWebDAVBackupStatus(ctx, userID, "", applog.RedactError(e))
		}
		return e
	}

	client, err := NewClient(cfg.ClientCfg)
	if err != nil {
		return nil, recordFailure(err)
	}

	stamp := time.Now().UTC().Format("20060102-150405")
	slug := userFileSlug(username, userID)

	var filename string
	var sizeBytes int64
	switch mode {
	case "db":
		filename = fmt.Sprintf("feedweir-db-%s-%s.zip", slug, stamp)
		snapTmp, sErr := os.CreateTemp(webdavTempDir(store), "feedweir-dbsnap-*.db")
		if sErr != nil {
			return nil, recordFailure(sErr)
		}
		snapPath := snapTmp.Name()
		_ = snapTmp.Close()
		defer os.Remove(snapPath)

		if expErr := store.ExportSnapshotTo(ctx, snapPath); expErr != nil {
			return nil, recordFailure(expErr)
		}

		zipTmp, zErr := os.CreateTemp(webdavTempDir(store), "feedweir-webdav-db-*.zip")
		if zErr != nil {
			return nil, recordFailure(zErr)
		}
		zipPath := zipTmp.Name()
		defer func() {
			_ = zipTmp.Close()
			_ = os.Remove(zipPath)
		}()

		if packErr := writeDBSnapshotZIP(zipTmp, snapPath); packErr != nil {
			return nil, recordFailure(packErr)
		}
		if _, seekErr := zipTmp.Seek(0, io.SeekStart); seekErr != nil {
			return nil, seekErr
		}
		info, statErr := zipTmp.Stat()
		if statErr != nil {
			return nil, statErr
		}
		sizeBytes = info.Size()
		if upErr := client.Upload(ctx, filename, "application/zip", zipTmp, sizeBytes); upErr != nil {
			return nil, recordFailure(upErr)
		}
	case "full":
		filename = fmt.Sprintf("feedweir-full-%s-%s.zip", slug, stamp)
		scope := exporter.NormalizeAssetScope(firstNonEmpty(opts.AssetScopeOverride, cfg.View.AssetScope))
		prep, prepErr := exporter.PrepareArchiveWithOptions(ctx, store, userID, exporter.ArchiveOptions{AssetScope: scope})
		if prepErr != nil {
			return nil, recordFailure(prepErr)
		}
		tmpFile, tmpErr := os.CreateTemp(webdavTempDir(store), "feedweir-webdav-*.zip")
		if tmpErr != nil {
			return nil, recordFailure(tmpErr)
		}
		tmpPath := tmpFile.Name()
		defer func() {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}()
		if writeErr := prep.WriteZIP(tmpFile); writeErr != nil {
			return nil, recordFailure(writeErr)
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
			return nil, recordFailure(upErr)
		}
	default:
		mode = "profile"
		filename = fmt.Sprintf("feedweir-profile-%s-%s.json", slug, stamp)
		payload, buildErr := buildProfileSnapshotBytes(ctx, store, userID, username)
		if buildErr != nil {
			return nil, recordFailure(buildErr)
		}
		sizeBytes = int64(len(payload))
		if upErr := client.Upload(ctx, filename, "application/json; charset=utf-8", bytes.NewReader(payload), sizeBytes); upErr != nil {
			return nil, recordFailure(upErr)
		}
	}

	rotated := 0
	if files, listErr := client.ListFiles(ctx); listErr == nil {
		profilePrefix := "feedweir-profile-" + slug + "-"
		fullPrefix := "feedweir-full-" + slug + "-"
		dbPrefix := "feedweir-db-" + slug + "-"
		var userFiles []RemoteFile
		for _, f := range files {
			if strings.HasPrefix(f.Name, profilePrefix) || strings.HasPrefix(f.Name, fullPrefix) || (opts.IsAdmin && strings.HasPrefix(f.Name, dbPrefix)) {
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

// ListBackupsForUser lists non-admin remote WebDAV backup files owned by userID.
func ListBackupsForUser(ctx context.Context, store *db.Store, userID int64, username, proxyURL string, allowPrivate bool) ([]RemoteFile, error) {
	return ListBackupsForUserWithRole(ctx, store, userID, username, false, proxyURL, allowPrivate)
}

// ListBackupsForUserWithRole lists remote WebDAV backup files owned by userID, including admin DB snapshots when isAdmin is true.
func ListBackupsForUserWithRole(ctx context.Context, store *db.Store, userID int64, username string, isAdmin bool, proxyURL string, allowPrivate bool) ([]RemoteFile, error) {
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
	dbPrefix := "feedweir-db-" + slug + "-"
	out := []RemoteFile{}
	for _, f := range files {
		if strings.HasPrefix(f.Name, profilePrefix) || strings.HasPrefix(f.Name, fullPrefix) || (isAdmin && strings.HasPrefix(f.Name, dbPrefix)) {
			out = append(out, f)
		}
	}
	return out, nil
}

// RestoreBackupForUser downloads filename from WebDAV and restores personal data for a standard user.
func RestoreBackupForUser(ctx context.Context, store *db.Store, userID int64, username, filename, proxyURL string, allowPrivate bool) (*RestoreSummary, error) {
	return RestoreBackupForUserWithRole(ctx, store, userID, username, filename, false, proxyURL, allowPrivate)
}

// RestoreBackupForUserWithRole downloads filename from WebDAV and performs Track A (full/profile user restore)
// or Track B (admin-only SQLite DB staged snapshot restore).
func RestoreBackupForUserWithRole(ctx context.Context, store *db.Store, userID int64, username, filename string, isAdmin bool, proxyURL string, allowPrivate bool) (*RestoreSummary, error) {
	if !IsValidBackupFilename(filename) {
		return nil, fmt.Errorf("非法的备份文件名")
	}
	slug := userFileSlug(username, userID)
	isDB := strings.HasPrefix(filename, "feedweir-db-"+slug+"-")
	isFull := strings.HasPrefix(filename, "feedweir-full-"+slug+"-")
	isProfile := strings.HasPrefix(filename, "feedweir-profile-"+slug+"-")
	if !isDB && !isFull && !isProfile {
		return nil, errors.New("只能恢复当前账号名下的云端备份文件")
	}
	if isDB && !isAdmin {
		return nil, errors.New("仅管理员可恢复整库 SQLite 快照")
	}

	cfg, err := LoadUserConfig(ctx, store, userID, proxyURL, allowPrivate)
	if err != nil {
		return nil, err
	}
	client, err := NewClient(cfg.ClientCfg)
	if err != nil {
		return nil, err
	}

	if isDB {
		return restoreDBSnapshotZIP(ctx, store, client, filename)
	}
	if isFull || strings.HasSuffix(strings.ToLower(filename), ".zip") {
		return restoreFullZIPArchive(ctx, store, userID, client, filename)
	}

	raw, err := client.Download(ctx, filename, maxProfileRestoreBytes)
	if err != nil {
		return nil, err
	}
	var snap ProfileSnapshot
	if uErr := json.Unmarshal(raw, &snap); uErr != nil {
		return nil, fmt.Errorf("解析轻量备份 JSON 失败: %w", uErr)
	}

	summary := &RestoreSummary{
		Filename: filename,
		Mode:     "profile",
	}
	if err := restoreUserSettings(ctx, store, userID, snap.Settings, summary); err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace([]byte(snap.OPML))) > 0 {
		impRes, impErr := opml.Import(ctx, store, userID, strings.NewReader(snap.OPML))
		if impErr != nil {
			return nil, fmt.Errorf("恢复订阅 OPML 失败: %w", impErr)
		}
		summary.ImportedFeeds = impRes.ImportedFeeds
		summary.RestoredFeeds = impRes.RestoredFeeds
		summary.SkippedFeeds = impRes.SkippedFeeds
		summary.CreatedFolders = impRes.CreatedFolders
	}
	if err := restoreUserTags(ctx, store, userID, snap.Tags, summary); err != nil {
		return nil, err
	}
	return summary, nil
}

type fullArchiveMeta struct {
	Settings    map[string]string    `json:"settings"`
	Folders     []db.Folder          `json:"folders"`
	Feeds       []db.Feed            `json:"feeds"`
	Tags        []db.Tag             `json:"tags"`
	Entries     []db.Entry           `json:"entries"`
	Annotations []db.EntryAnnotation `json:"annotations"`
	EntryLinks  []db.EntryLink       `json:"entry_links,omitempty"`
}

func webdavTempDir(store *db.Store) string {
	if store == nil || strings.TrimSpace(store.ExportsDir) == "" {
		return ""
	}
	if err := os.MkdirAll(store.ExportsDir, 0o755); err != nil {
		applog.L("webdav").Warn("exports dir unavailable; falling back to default temp dir",
			"dir", store.ExportsDir,
			"error", applog.RedactError(err),
		)
		return ""
	}
	return store.ExportsDir
}

func writeDBSnapshotZIP(dst io.Writer, snapPath string) error {
	zw := zip.NewWriter(dst)
	if err := copyFileToZip(zw, "feedweir.db", snapPath); err != nil {
		return err
	}
	manifest, err := json.MarshalIndent(map[string]any{
		"version":     1,
		"app":         "FeedWeir (讯堰)",
		"kind":        "sqlite_full_db",
		"exported_at": time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := writeZipFile(zw, "manifest.json", manifest); err != nil {
		return err
	}
	return zw.Close()
}

func copyFileToZip(zw *zip.Writer, zipPath, diskPath string) error {
	f, err := os.Open(diskPath)
	if err != nil {
		return err
	}
	defer f.Close()
	wEntry, err := zw.Create(zipPath)
	if err != nil {
		return err
	}
	_, err = io.Copy(wEntry, f)
	return err
}

func writeZipFile(zw *zip.Writer, name string, data []byte) error {
	f, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return err
}

func restoreDBSnapshotZIP(ctx context.Context, store *db.Store, client *Client, filename string) (*RestoreSummary, error) {
	tmpZip, err := os.CreateTemp(webdavTempDir(store), "feedweir-db-restore-*.zip")
	if err != nil {
		return nil, err
	}
	tmpZipPath := tmpZip.Name()
	defer func() {
		_ = tmpZip.Close()
		_ = os.Remove(tmpZipPath)
	}()

	size, err := client.DownloadToFile(ctx, filename, tmpZip, maxDBZipRestoreBytes)
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(tmpZip, size)
	if err != nil {
		return nil, fmt.Errorf("解析整库快照 ZIP 失败: %w", err)
	}

	var dbFile *zip.File
	for _, f := range zr.File {
		if f.Name == "feedweir.db" {
			dbFile = f
			break
		}
	}
	if dbFile == nil {
		return nil, errors.New("整库快照 ZIP 缺少 feedweir.db")
	}
	if dbFile.FileInfo().IsDir() || dbFile.Mode()&os.ModeSymlink != 0 || !dbFile.Mode().IsRegular() {
		return nil, errors.New("整库快照 ZIP 内 feedweir.db 文件类型非法")
	}

	rc, err := dbFile.Open()
	if err != nil {
		return nil, err
	}
	tmpDB, err := os.CreateTemp(webdavTempDir(store), "feedweir-db-extract-*.db")
	if err != nil {
		_ = rc.Close()
		return nil, err
	}
	tmpDBPath := tmpDB.Name()
	defer os.Remove(tmpDBPath)

	written, copyErr := io.Copy(tmpDB, io.LimitReader(rc, maxDBZipRestoreBytes+1))
	_ = rc.Close()
	if closeErr := tmpDB.Close(); copyErr == nil && closeErr != nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return nil, copyErr
	}
	if written > maxDBZipRestoreBytes {
		return nil, fmt.Errorf("解压后的数据库超过最大限制 (%d MB)", maxDBZipRestoreBytes/(1024*1024))
	}

	stagedName, err := store.StagePendingDBRestore(ctx, tmpDBPath)
	if err != nil {
		return nil, err
	}
	return &RestoreSummary{
		Filename:        filename,
		Mode:            "db",
		RestartRequired: true,
		StagedPath:      stagedName,
	}, nil
}

func restoreFullZIPArchive(ctx context.Context, store *db.Store, userID int64, client *Client, filename string) (*RestoreSummary, error) {
	tmpZip, err := os.CreateTemp(webdavTempDir(store), "feedweir-full-restore-*.zip")
	if err != nil {
		return nil, err
	}
	tmpZipPath := tmpZip.Name()
	defer func() {
		_ = tmpZip.Close()
		_ = os.Remove(tmpZipPath)
	}()

	size, err := client.DownloadToFile(ctx, filename, tmpZip, maxFullZipRestoreBytes)
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(tmpZip, size)
	if err != nil {
		return nil, fmt.Errorf("解析全量归档 ZIP 失败: %w", err)
	}

	opmlBytes, meta, err := extractMetadataFromZIPReader(zr)
	if err != nil {
		return nil, err
	}

	summary := &RestoreSummary{
		Filename: filename,
		Mode:     "full",
	}

	if err := restoreUserSettings(ctx, store, userID, meta.Settings, summary); err != nil {
		return nil, err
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
	if err := restoreUserTags(ctx, store, userID, meta.Tags, summary); err != nil {
		return nil, err
	}

	feedIDMap, feedTitleByNewID, err := restoreFeedsFromArchive(ctx, store, userID, meta.Folders, meta.Feeds, summary)
	if err != nil {
		return nil, err
	}
	zipAssetSet := make(map[string]bool)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 || !f.Mode().IsRegular() {
			continue
		}
		if !strings.HasPrefix(f.Name, "assets/") {
			continue
		}
		rel := strings.TrimPrefix(f.Name, "assets/")
		if db.IsValidAssetRelPath(rel) {
			zipAssetSet[rel] = true
		}
	}
	entryIDMap, assetRewriteMap, err := restoreEntriesFromArchive(ctx, store, userID, meta.Entries, feedIDMap, feedTitleByNewID, zipAssetSet, summary)
	if err != nil {
		return nil, err
	}
	if err := restoreAnnotationsFromArchive(ctx, store, userID, meta.Annotations, entryIDMap, summary); err != nil {
		return nil, err
	}
	if err := restoreEntryLinksFromArchive(ctx, store, userID, meta.EntryLinks, entryIDMap, summary); err != nil {
		return nil, err
	}
	if err := restoreAssetsFromZIP(ctx, store.AssetsDir, zr, assetRewriteMap, summary); err != nil {
		return nil, err
	}
	return summary, nil
}

func extractMetadataFromZIPReader(zr *zip.Reader) ([]byte, *fullArchiveMeta, error) {
	var opmlBytes []byte
	var foundOPML, foundMeta bool
	meta := &fullArchiveMeta{}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 || !f.Mode().IsRegular() {
			continue
		}
		switch f.Name {
		case "subscriptions.opml":
			rc, oErr := f.Open()
			if oErr != nil {
				return nil, nil, oErr
			}
			b, rErr := io.ReadAll(io.LimitReader(rc, maxZIPInnerOPMLBytes+1))
			_ = rc.Close()
			if rErr != nil {
				return nil, nil, rErr
			}
			if int64(len(b)) > maxZIPInnerOPMLBytes {
				return nil, nil, errors.New("ZIP 内 subscriptions.opml 超出大小限制")
			}
			opmlBytes = b
			foundOPML = true
		case "metadata.json":
			rc, oErr := f.Open()
			if oErr != nil {
				return nil, nil, oErr
			}
			b, rErr := io.ReadAll(io.LimitReader(rc, maxZIPInnerMetaBytes+1))
			_ = rc.Close()
			if rErr != nil {
				return nil, nil, rErr
			}
			if int64(len(b)) > maxZIPInnerMetaBytes {
				return nil, nil, errors.New("ZIP 内 metadata.json 超出大小限制")
			}
			if jErr := json.Unmarshal(b, meta); jErr != nil {
				return nil, nil, fmt.Errorf("解析 metadata.json 失败: %w", jErr)
			}
			foundMeta = true
		}
	}
	if !foundOPML && !foundMeta {
		return nil, nil, errors.New("全量归档 ZIP 缺少 metadata.json 或 subscriptions.opml")
	}
	return opmlBytes, meta, nil
}

func restoreUserSettings(ctx context.Context, store *db.Store, userID int64, settingsMap map[string]string, summary *RestoreSummary) error {
	if len(settingsMap) == 0 {
		return nil
	}
	_, hasThemeMode := settingsMap["theme_mode"]
	restoreKeys := make([]string, 0, len(settingsMap))
	for k := range settingsMap {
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
		v := settingsMap[k]
		if err := store.UpdateSettingsForUser(ctx, userID, false, map[string]string{k: v}); err != nil {
			if errors.Is(err, db.ErrInvalidSetting) {
				continue
			}
			return err
		}
		summary.RestoredSettings++
	}
	return nil
}

func restoreUserTags(ctx context.Context, store *db.Store, userID int64, tags []db.Tag, summary *RestoreSummary) error {
	for _, tg := range tags {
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
			return tagErr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			summary.RestoredTags++
		}
	}
	return nil
}

func sanitizeFeedDefaultView(v string) string {
	switch strings.TrimSpace(v) {
	case "feed", "fulltext", "embed":
		return strings.TrimSpace(v)
	default:
		return "global"
	}
}

func sanitizeFeedMarginNotesMode(v string) string {
	switch strings.TrimSpace(v) {
	case "on", "off":
		return strings.TrimSpace(v)
	default:
		return "global"
	}
}

func restoreFeedsFromArchive(
	ctx context.Context,
	store *db.Store,
	userID int64,
	archiveFolders []db.Folder,
	archiveFeeds []db.Feed,
	summary *RestoreSummary,
) (map[int64]int64, map[int64]string, error) {
	feedIDMap := make(map[int64]int64, len(archiveFeeds))
	feedTitleByNewID := make(map[int64]string, len(archiveFeeds))
	if len(archiveFeeds) == 0 {
		return feedIDMap, feedTitleByNewID, nil
	}

	archiveFolderNameByID := make(map[int64]string, len(archiveFolders))
	for _, f := range archiveFolders {
		if name := strings.TrimSpace(f.Name); f.ID > 0 && name != "" {
			archiveFolderNameByID[f.ID] = name
		}
	}

	localFolders, err := loadUserFolders(ctx, store, userID)
	if err != nil {
		return nil, nil, err
	}
	folderIDByName := make(map[string]int64, len(localFolders))
	for _, f := range localFolders {
		folderIDByName[f.Name] = f.ID
	}

	type localFeedRow struct {
		id           int64
		folderID     sql.NullInt64
		title        string
		unsubscribed bool
	}
	existingByCanon := make(map[string]localFeedRow)
	rows, err := store.DB.QueryContext(ctx,
		`SELECT id, folder_id, title, feed_url, unsubscribed_at IS NOT NULL FROM feeds WHERE user_id = ? ORDER BY id ASC`,
		userID,
	)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var r localFeedRow
		var fURL string
		if scanErr := rows.Scan(&r.id, &r.folderID, &r.title, &fURL, &r.unsubscribed); scanErr == nil {
			if canon := db.CanonicalFeedURLKey(fURL); canon != "" {
				existingByCanon[canon] = r
			}
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	for _, mf := range archiveFeeds {
		rawFeedURL := strings.TrimSpace(mf.FeedURL)
		if strings.EqualFold(rawFeedURL, db.ClipperFeedURL) {
			clipperID, cErr := store.EnsureClipperFeed(ctx, userID)
			if cErr != nil {
				return nil, nil, cErr
			}
			if mf.ID > 0 {
				feedIDMap[mf.ID] = clipperID
			}
			feedTitleByNewID[clipperID] = db.ClipperFeedTitle
			continue
		}
		safeFeedURL := httputil.SafeExternalURL(rawFeedURL)
		if safeFeedURL == "" {
			continue
		}
		canon := db.CanonicalFeedURLKey(safeFeedURL)
		if canon == "" {
			continue
		}

		var targetFolderID sql.NullInt64
		if mf.FolderID != nil {
			if fname := archiveFolderNameByID[*mf.FolderID]; fname != "" {
				if localFID, ok := folderIDByName[fname]; ok {
					targetFolderID = sql.NullInt64{Int64: localFID, Valid: true}
				} else {
					res, fErr := store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO folders(user_id, name) VALUES (?, ?)`, userID, fname)
					if fErr != nil {
						return nil, nil, fErr
					}
					if n, _ := res.RowsAffected(); n > 0 {
						summary.CreatedFolders++
					}
					var createdID int64
					if qErr := store.DB.QueryRowContext(ctx, `SELECT id FROM folders WHERE user_id = ? AND name = ?`, userID, fname).Scan(&createdID); qErr == nil && createdID > 0 {
						folderIDByName[fname] = createdID
						targetFolderID = sql.NullInt64{Int64: createdID, Valid: true}
					}
				}
			}
		}

		title := strings.TrimSpace(mf.Title)
		if title == "" {
			title = safeFeedURL
		}
		siteURL := httputil.SafeExternalURL(mf.SiteURL)
		iconURL := httputil.SafeExternalURL(mf.IconURL)
		defaultView := sanitizeFeedDefaultView(mf.DefaultView)
		marginMode := sanitizeFeedMarginNotesMode(mf.MarginNotesMode)
		refreshMin := mf.RefreshIntervalMin
		if refreshMin < 5 || refreshMin > 1440 {
			refreshMin = 30
		}
		selector := strings.TrimSpace(mf.ScraperSelector)
		if readability.ValidateSelector(selector) != nil {
			selector = ""
		}
		userAgent := strings.TrimSpace(mf.UserAgent)
		if readability.ValidateHeaderValue(userAgent, 512) != nil {
			userAgent = ""
		}
		var archivedAt any
		isArchived := mf.IsArchived || mf.ArchivedAt != nil
		if isArchived {
			if mf.ArchivedAt != nil {
				archivedAt = mf.ArchivedAt.UTC()
			} else {
				archivedAt = time.Now().UTC()
			}
		}
		isPinnedVal := mf.IsPinned && !isArchived

		if cur, ok := existingByCanon[canon]; ok {
			nextFolder := cur.folderID
			if !nextFolder.Valid && targetFolderID.Valid {
				nextFolder = targetFolderID
			}
			if _, uErr := store.DB.ExecContext(ctx, `
				UPDATE feeds
				SET folder_id = ?,
				    site_url = CASE WHEN site_url = '' THEN ? ELSE site_url END,
				    description = CASE WHEN description = '' THEN ? ELSE description END,
				    icon_url = CASE WHEN icon_url = '' THEN ? ELSE icon_url END,
				    auto_fulltext = ?,
				    use_proxy = ?,
				    default_view = ?,
				    margin_notes_mode = ?,
				    is_pinned = ?,
				    archived_at = ?,
				    refresh_interval_min = ?,
				    scraper_selector = ?,
				    user_agent = ?,
				    unsubscribed_at = NULL,
				    updated_at = CURRENT_TIMESTAMP
				WHERE id = ? AND user_id = ?
			`, nextFolder, siteURL, mf.Description, iconURL,
				boolToInt(mf.AutoFulltext), boolToInt(mf.UseProxy), defaultView, marginMode,
				boolToInt(isPinnedVal), archivedAt, refreshMin, selector, userAgent, cur.id, userID,
			); uErr != nil {
				return nil, nil, uErr
			}
			if cur.unsubscribed {
				summary.RestoredFeeds++
			}
			_ = store.ClearUnsubscribedFeedHistory(ctx, userID, safeFeedURL)
			if mf.ID > 0 {
				feedIDMap[mf.ID] = cur.id
			}
			feedTitleByNewID[cur.id] = firstNonEmpty(cur.title, title)
			continue
		}

		res, iErr := store.DB.ExecContext(ctx, `
			INSERT INTO feeds(
				user_id, folder_id, title, feed_url, site_url, description, icon_url,
				auto_fulltext, use_proxy, default_view, margin_notes_mode, is_pinned, archived_at,
				refresh_interval_min, scraper_selector, user_agent
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, userID, targetFolderID, title, safeFeedURL, siteURL, mf.Description, iconURL,
			boolToInt(mf.AutoFulltext), boolToInt(mf.UseProxy), defaultView, marginMode,
			boolToInt(isPinnedVal), archivedAt, refreshMin, selector, userAgent,
		)
		if iErr != nil {
			return nil, nil, iErr
		}
		newID, _ := res.LastInsertId()
		_ = store.ClearUnsubscribedFeedHistory(ctx, userID, safeFeedURL)
		existingByCanon[canon] = localFeedRow{id: newID, folderID: targetFolderID, title: title}
		summary.ImportedFeeds++
		if mf.ID > 0 {
			feedIDMap[mf.ID] = newID
		}
		feedTitleByNewID[newID] = title
	}
	return feedIDMap, feedTitleByNewID, nil
}

func sanitizeArchiveThumbURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "/api/media/asset/") {
		rel := strings.TrimPrefix(trimmed, "/api/media/asset/")
		if db.IsValidAssetRelPath(rel) {
			return trimmed
		}
		return ""
	}
	return httputil.SafeExternalURL(trimmed)
}

func restoreEntriesFromArchive(
	ctx context.Context,
	store *db.Store,
	userID int64,
	entries []db.Entry,
	feedIDMap map[int64]int64,
	feedTitleByNewID map[int64]string,
	zipAssetSet map[string]bool,
	summary *RestoreSummary,
) (map[int64]int64, map[string]map[string]struct{}, error) {
	entryIDMap := make(map[int64]int64, len(entries))
	assetRewriteMap := make(map[string]map[string]struct{})
	recordAssetDest := func(oldRel, destRel string) {
		if !db.IsValidAssetRelPath(oldRel) || !db.IsValidAssetRelPath(destRel) {
			return
		}
		dests := assetRewriteMap[oldRel]
		if dests == nil {
			dests = make(map[string]struct{})
			assetRewriteMap[oldRel] = dests
		}
		dests[destRel] = struct{}{}
	}
	if len(entries) == 0 {
		return entryIDMap, assetRewriteMap, nil
	}

	tagCache := make(map[string]int64)
	if existingTags, tErr := loadUserTags(ctx, store, userID); tErr == nil {
		for _, tg := range existingTags {
			tagCache[tg.Name] = tg.ID
		}
	}
	feedAssetDirCache := make(map[int64]string)

	const batchSize = 100
	for start := 0; start < len(entries); start += batchSize {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		end := start + batchSize
		if end > len(entries) {
			end = len(entries)
		}
		tx, err := store.DB.BeginTx(ctx, nil)
		if err != nil {
			return nil, nil, err
		}

		for _, me := range entries[start:end] {
			newFeedID := feedIDMap[me.FeedID]
			feedIDArg := sql.NullInt64{Int64: newFeedID, Valid: newFeedID > 0}
			entryURL := httputil.SafeExternalURL(me.URL)
			enclosureURL := httputil.SafeExternalURL(me.EnclosureURL)
			thumbURL := sanitizeArchiveThumbURL(me.ThumbnailURL)
			contentHTML := readability.SanitizeHTML(me.ContentHTML)
			fulltextHTML := readability.SanitizeHTML(me.FulltextHTML)
			hasFulltext := me.HasFulltext && strings.TrimSpace(fulltextHTML) != ""

			var destFeedDir string
			if newFeedID > 0 {
				if cachedDir, ok := feedAssetDirCache[newFeedID]; ok {
					destFeedDir = cachedDir
				} else {
					destFeedDir = db.ResolveFeedAssetDir(store.AssetsDir, newFeedID, firstNonEmpty(feedTitleByNewID[newFeedID], me.FeedTitle))
					feedAssetDirCache[newFeedID] = destFeedDir
				}
			} else {
				destFeedDir = db.BuildFeedAssetDir(0, me.FeedTitle)
			}

			// Re-home assets present in the ZIP to the destination user's feed directory and strip unauthorized external-to-ZIP asset references.
			type assetMapping struct {
				oldRel  string
				destRel string
			}
			var contentMappings, fulltextMappings, thumbMappings []assetMapping
			var replPairs []string
			seenRel := make(map[string]struct{})
			contentRels := db.ExtractAssetRelPaths(contentHTML)
			fulltextRels := db.ExtractAssetRelPaths(fulltextHTML)
			thumbRels := db.ExtractAssetRelPaths(thumbURL)
			allRels := make([]string, 0, len(contentRels)+len(fulltextRels)+len(thumbRels))
			allRels = append(allRels, contentRels...)
			allRels = append(allRels, fulltextRels...)
			allRels = append(allRels, thumbRels...)
			relToDest := make(map[string]string, len(allRels))
			for _, oldRel := range allRels {
				if _, seen := seenRel[oldRel]; seen {
					continue
				}
				seenRel[oldRel] = struct{}{}
				oldURL := "/api/media/asset/" + oldRel
				if zipAssetSet[oldRel] {
					filename := path.Base(oldRel)
					destRel := destFeedDir + "/" + filename
					if db.IsValidAssetRelPath(destRel) {
						relToDest[oldRel] = destRel
						if destRel != oldRel {
							newURL := "/api/media/asset/" + destRel
							replPairs = append(replPairs, oldURL, newURL)
							if thumbURL == oldURL {
								thumbURL = newURL
							}
						}
					}
				} else if !store.UserCanAccessAssetTx(ctx, tx, userID, oldRel) {
					replPairs = append(replPairs, oldURL, "")
					if thumbURL == oldURL {
						thumbURL = ""
					}
				}
			}
			for _, oldRel := range contentRels {
				if destRel, ok := relToDest[oldRel]; ok {
					contentMappings = append(contentMappings, assetMapping{oldRel: oldRel, destRel: destRel})
				}
			}
			for _, oldRel := range fulltextRels {
				if destRel, ok := relToDest[oldRel]; ok {
					fulltextMappings = append(fulltextMappings, assetMapping{oldRel: oldRel, destRel: destRel})
				}
			}
			for _, oldRel := range thumbRels {
				if destRel, ok := relToDest[oldRel]; ok {
					thumbMappings = append(thumbMappings, assetMapping{oldRel: oldRel, destRel: destRel})
				}
			}
			if len(replPairs) > 0 {
				replacer := strings.NewReplacer(replPairs...)
				contentHTML = replacer.Replace(contentHTML)
				fulltextHTML = replacer.Replace(fulltextHTML)
			}

			guid := strings.TrimSpace(me.GUID)
			if guid == "" {
				guid = fmt.Sprintf("restored:%s:%d", firstNonEmpty(entryURL, me.Title), me.PublishedAt.Unix())
			}
			publishedAt := me.PublishedAt
			if publishedAt.IsZero() {
				publishedAt = time.Now().UTC()
			}
			createdAt := me.CreatedAt
			if createdAt.IsZero() {
				createdAt = publishedAt
			}
			updatedAt := me.UpdatedAt
			if updatedAt.IsZero() {
				updatedAt = time.Now().UTC()
			}

			var localEntryID int64
			var curRL, curArch, curPin, curHasFT int
			var curContentHTML, curFulltextHTML, curThumbURL string
			var lookupErr error
			if newFeedID > 0 {
				lookupErr = tx.QueryRowContext(ctx, `
					SELECT id, is_read_later, is_media_archived, is_media_pinned, has_fulltext,
					       content_html, fulltext_html, thumbnail_url
					FROM entries
					WHERE user_id = ? AND feed_id = ? AND guid = ?
					LIMIT 1
				`, userID, newFeedID, guid).Scan(&localEntryID, &curRL, &curArch, &curPin, &curHasFT, &curContentHTML, &curFulltextHTML, &curThumbURL)
			} else {
				lookupErr = tx.QueryRowContext(ctx, `
					SELECT id, is_read_later, is_media_archived, is_media_pinned, has_fulltext,
					       content_html, fulltext_html, thumbnail_url
					FROM entries
					WHERE user_id = ? AND feed_id IS NULL AND guid = ? AND url = ? AND title = ?
					LIMIT 1
				`, userID, guid, entryURL, me.Title).Scan(&localEntryID, &curRL, &curArch, &curPin, &curHasFT, &curContentHTML, &curFulltextHTML, &curThumbURL)
			}

			if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
				_ = tx.Rollback()
				return nil, nil, lookupErr
			}

			entrySeqBumped := false
			if errors.Is(lookupErr, sql.ErrNoRows) {
				seq, seqErr := db.NextSyncSeqTx(ctx, tx, 1)
				if seqErr != nil {
					_ = tx.Rollback()
					return nil, nil, seqErr
				}
				entrySeqBumped = true
				isMediaArch := me.IsMediaArchived && (strings.Contains(contentHTML, "/api/media/asset/") || strings.Contains(fulltextHTML, "/api/media/asset/") || strings.HasPrefix(thumbURL, "/api/media/asset/"))
				res, insErr := tx.ExecContext(ctx, `
					INSERT INTO entries(
						user_id, feed_id, feed_title_snapshot, guid, title, url, author, summary,
						content_html, fulltext_html, has_fulltext, thumbnail_url,
						enclosure_url, enclosure_type, enclosure_length,
						published_at, is_read, is_read_later, is_media_archived, is_media_pinned,
						canonical_url_hash, sync_seq, updated_at, created_at
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				`, userID, feedIDArg, strings.TrimSpace(me.FeedTitle), guid, me.Title, entryURL, me.Author, me.Summary,
					contentHTML, fulltextHTML, boolToInt(hasFulltext), thumbURL,
					enclosureURL, me.EnclosureType, me.EnclosureLength,
					publishedAt.UTC(), boolToInt(me.IsRead), boolToInt(me.IsReadLater),
					boolToInt(isMediaArch), boolToInt(me.IsMediaPinned),
					db.CanonicalEntryDedupHash(entryURL), seq, updatedAt.UTC(), createdAt.UTC(),
				)
				if insErr != nil {
					_ = tx.Rollback()
					return nil, nil, insErr
				}
				localEntryID, _ = res.LastInsertId()
				if ftsErr := db.SyncEntryFTSTx(ctx, tx, localEntryID, me.Title, me.Summary,
					readability.ExtractPlainText(contentHTML), readability.ExtractPlainText(fulltextHTML),
				); ftsErr != nil {
					_ = tx.Rollback()
					return nil, nil, ftsErr
				}
				// Register all assets written by this newly inserted entry.
				for _, m := range contentMappings {
					recordAssetDest(m.oldRel, m.destRel)
				}
				for _, m := range fulltextMappings {
					recordAssetDest(m.oldRel, m.destRel)
				}
				for _, m := range thumbMappings {
					recordAssetDest(m.oldRel, m.destRel)
				}
				summary.RestoredEntries++
			} else {
				newRL := curRL != 0 || me.IsReadLater
				newPin := curPin != 0 || me.IsMediaPinned
				fillFT := curHasFT == 0 && hasFulltext
				fillContentMedia := !strings.Contains(curContentHTML, "/api/media/asset/") && strings.Contains(contentHTML, "/api/media/asset/")
				fillFulltextMedia := curHasFT != 0 && !strings.Contains(curFulltextHTML, "/api/media/asset/") && strings.Contains(fulltextHTML, "/api/media/asset/")
				fillThumbMedia := !strings.HasPrefix(curThumbURL, "/api/media/asset/") && strings.HasPrefix(thumbURL, "/api/media/asset/")
				newArch := curArch != 0 || fillContentMedia || fillFulltextMedia || fillThumbMedia || (fillFT && strings.Contains(fulltextHTML, "/api/media/asset/"))

				if newRL != (curRL != 0) || newPin != (curPin != 0) || newArch != (curArch != 0) || fillFT || fillContentMedia || fillFulltextMedia || fillThumbMedia {
					seq, seqErr := db.NextSyncSeqTx(ctx, tx, 1)
					if seqErr != nil {
						_ = tx.Rollback()
						return nil, nil, seqErr
					}
					entrySeqBumped = true
					nextContent := curContentHTML
					if fillContentMedia {
						nextContent = contentHTML
						for _, m := range contentMappings {
							recordAssetDest(m.oldRel, m.destRel)
						}
					}
					nextFulltext := curFulltextHTML
					nextHasFT := curHasFT
					if fillFT || fillFulltextMedia {
						nextFulltext = fulltextHTML
						nextHasFT = 1
						for _, m := range fulltextMappings {
							recordAssetDest(m.oldRel, m.destRel)
						}
					}
					nextThumb := curThumbURL
					if fillThumbMedia {
						nextThumb = thumbURL
						for _, m := range thumbMappings {
							recordAssetDest(m.oldRel, m.destRel)
						}
					}
					if _, uErr := tx.ExecContext(ctx, `
						UPDATE entries
						SET is_read_later = ?, is_media_pinned = ?, is_media_archived = ?,
						    content_html = ?, fulltext_html = ?, has_fulltext = ?, thumbnail_url = ?,
						    sync_seq = ?, updated_at = CURRENT_TIMESTAMP
						WHERE id = ? AND user_id = ?
					`, boolToInt(newRL), boolToInt(newPin), boolToInt(newArch),
						nextContent, nextFulltext, nextHasFT, nextThumb,
						seq, localEntryID, userID,
					); uErr != nil {
						_ = tx.Rollback()
						return nil, nil, uErr
					}
					if fillFT || fillContentMedia || fillFulltextMedia {
						if ftsErr := db.SyncEntryFTSTx(ctx, tx, localEntryID, me.Title, me.Summary,
							readability.ExtractPlainText(nextContent), readability.ExtractPlainText(nextFulltext),
						); ftsErr != nil {
							_ = tx.Rollback()
							return nil, nil, ftsErr
						}
					}
				}
				// Even when existing DB rows already contain asset references, recover any missing disk files from the ZIP
				// (e.g. SSD /data intact while HDD /storage/assets was wiped or partially lost).
				curByBase := make(map[string][]string)
				curSeen := make(map[string]struct{})
				for _, curRel := range db.ExtractAssetRelPaths(curContentHTML, curFulltextHTML, curThumbURL) {
					if _, dup := curSeen[curRel]; dup {
						continue
					}
					curSeen[curRel] = struct{}{}
					base := path.Base(curRel)
					curByBase[base] = append(curByBase[base], curRel)
				}
				recoverExisting := func(mappings []assetMapping) {
					for _, m := range mappings {
						for _, curRel := range curByBase[path.Base(m.oldRel)] {
							recordAssetDest(m.oldRel, curRel)
						}
					}
				}
				if !fillContentMedia {
					recoverExisting(contentMappings)
				}
				if !(fillFT || fillFulltextMedia) {
					recoverExisting(fulltextMappings)
				}
				if !fillThumbMedia {
					recoverExisting(thumbMappings)
				}
			}

			tagsAttached := false
			for _, tg := range me.Tags {
				tName := strings.TrimSpace(tg.Name)
				if tName == "" {
					continue
				}
				tagID, known := tagCache[tName]
				if !known {
					tColor := strings.TrimSpace(tg.Color)
					if tColor == "" {
						tColor = "#0ea5e9"
					}
					tRes, tErr := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tags(user_id, name, color) VALUES (?, ?, ?)`, userID, tName, tColor)
					if tErr != nil {
						_ = tx.Rollback()
						return nil, nil, tErr
					}
					if n, _ := tRes.RowsAffected(); n > 0 {
						summary.RestoredTags++
					}
					if qErr := tx.QueryRowContext(ctx, `SELECT id FROM tags WHERE user_id = ? AND name = ?`, userID, tName).Scan(&tagID); qErr != nil {
						_ = tx.Rollback()
						return nil, nil, qErr
					}
					tagCache[tName] = tagID
				}
				etRes, etErr := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, localEntryID, tagID)
				if etErr != nil {
					_ = tx.Rollback()
					return nil, nil, etErr
				}
				if n, _ := etRes.RowsAffected(); n > 0 {
					tagsAttached = true
				}
			}
			if tagsAttached && !entrySeqBumped {
				if _, seqErr := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{localEntryID}); seqErr != nil {
					_ = tx.Rollback()
					return nil, nil, seqErr
				}
			}

			entryIDMap[me.ID] = localEntryID
		}

		if err := tx.Commit(); err != nil {
			return nil, nil, err
		}
	}

	return entryIDMap, assetRewriteMap, nil
}

func restoreAnnotationsFromArchive(
	ctx context.Context,
	store *db.Store,
	userID int64,
	annotations []db.EntryAnnotation,
	entryIDMap map[int64]int64,
	summary *RestoreSummary,
) error {
	if len(annotations) == 0 {
		return nil
	}
	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	touchedEntries := make(map[int64]struct{})
	for _, ann := range annotations {
		newEntryID := entryIDMap[ann.EntryID]
		if newEntryID <= 0 {
			continue
		}
		quote := strings.TrimSpace(ann.QuoteText)
		if quote == "" {
			continue
		}
		viewMode := strings.TrimSpace(ann.ViewMode)
		if !db.IsValidAnnotationViewMode(viewMode) {
			viewMode = "feed"
		}
		color := strings.TrimSpace(ann.Color)
		if !db.IsValidAnnotationColor(color) {
			color = "yellow"
		}
		prefix := truncateRunes(ann.PrefixContext, 200)
		suffix := truncateRunes(ann.SuffixContext, 200)
		note := db.RemapEntryMentions(strings.TrimSpace(ann.Note), entryIDMap)

		var localAnnID int64
		var currentNote string
		err := tx.QueryRowContext(ctx, `
			SELECT id, note FROM entry_annotations
			WHERE user_id = ? AND entry_id = ? AND view_mode = ? AND quote_text = ? AND prefix_context = ? AND suffix_context = ?
			LIMIT 1
		`, userID, newEntryID, viewMode, quote, prefix, suffix).Scan(&localAnnID, &currentNote)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if errors.Is(err, sql.ErrNoRows) {
			annSeq, seqErr := db.NextSyncSeqTx(ctx, tx, 1)
			if seqErr != nil {
				return seqErr
			}
			createdAt := ann.CreatedAt
			if createdAt.IsZero() {
				createdAt = time.Now().UTC()
			}
			updatedAt := ann.UpdatedAt
			if updatedAt.IsZero() {
				updatedAt = createdAt
			}
			res, insErr := tx.ExecContext(ctx, `
				INSERT INTO entry_annotations(user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context, color, note, sync_seq, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`, userID, newEntryID, viewMode, quote, prefix, suffix, color, note, annSeq, createdAt.UTC(), updatedAt.UTC())
			if insErr != nil {
				return insErr
			}
			localAnnID, _ = res.LastInsertId()
			summary.RestoredAnnotations++
			touchedEntries[newEntryID] = struct{}{}
		}

		// Load existing comments on this annotation to restore timeline idempotently
		existingComments := make(map[string]bool)
		cRows, cErr := tx.QueryContext(ctx, `SELECT content FROM entry_annotation_comments WHERE annotation_id = ? ORDER BY id ASC`, localAnnID)
		if cErr != nil {
			return cErr
		}
		existingCount := 0
		for cRows.Next() {
			var cTxt string
			if scanErr := cRows.Scan(&cTxt); scanErr == nil {
				existingComments[strings.TrimSpace(cTxt)] = true
				existingCount++
			}
		}
		_ = cRows.Close()
		if err := cRows.Err(); err != nil {
			return err
		}

		latestComment := currentNote
		commentsChanged := false
		for _, c := range ann.Comments {
			cTxt := db.RemapEntryMentions(strings.TrimSpace(c.Content), entryIDMap)
			if cTxt == "" || existingComments[cTxt] {
				continue
			}
			cCreated := c.CreatedAt
			if cCreated.IsZero() {
				cCreated = time.Now().UTC()
			}
			cUpdated := c.UpdatedAt
			if cUpdated.IsZero() {
				cUpdated = cCreated
			}
			cRes, insErr := tx.ExecContext(ctx, `
				INSERT INTO entry_annotation_comments(user_id, annotation_id, content, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?)
			`, userID, localAnnID, cTxt, cCreated.UTC(), cUpdated.UTC())
			if insErr != nil {
				return insErr
			}
			if commentID, idErr := cRes.LastInsertId(); idErr == nil && commentID > 0 {
				if syncErr := db.SyncCommentEntryMentionsTx(ctx, tx, userID, newEntryID, localAnnID, commentID, cTxt); syncErr != nil {
					return syncErr
				}
			}
			existingComments[cTxt] = true
			existingCount++
			latestComment = cTxt
			commentsChanged = true
		}
		if len(ann.Comments) == 0 && note != "" && existingCount == 0 {
			cRes, insErr := tx.ExecContext(ctx, `
				INSERT INTO entry_annotation_comments(user_id, annotation_id, content)
				VALUES (?, ?, ?)
			`, userID, localAnnID, note)
			if insErr != nil {
				return insErr
			}
			if commentID, idErr := cRes.LastInsertId(); idErr == nil && commentID > 0 {
				if syncErr := db.SyncCommentEntryMentionsTx(ctx, tx, userID, newEntryID, localAnnID, commentID, note); syncErr != nil {
					return syncErr
				}
			}
			latestComment = note
			commentsChanged = true
		}
		if commentsChanged && latestComment != currentNote {
			annSeq, seqErr := db.NextSyncSeqTx(ctx, tx, 1)
			if seqErr != nil {
				return seqErr
			}
			if _, uErr := tx.ExecContext(ctx, `
				UPDATE entry_annotations SET note = ?, sync_seq = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?
			`, latestComment, annSeq, localAnnID, userID); uErr != nil {
				return uErr
			}
			touchedEntries[newEntryID] = struct{}{}
		}
	}

	if len(touchedEntries) > 0 {
		ids := make([]int64, 0, len(touchedEntries))
		for id := range touchedEntries {
			ids = append(ids, id)
		}
		if _, err := db.TouchEntriesSyncSeqTx(ctx, tx, ids); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func restoreEntryLinksFromArchive(
	ctx context.Context,
	store *db.Store,
	userID int64,
	links []db.EntryLink,
	entryIDMap map[int64]int64,
	summary *RestoreSummary,
) error {
	if len(links) == 0 {
		return nil
	}
	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, l := range links {
		if l.RelationType != "" && l.RelationType != "manual" {
			continue
		}
		newSourceID := entryIDMap[l.SourceEntryID]
		newTargetID := entryIDMap[l.TargetEntryID]
		if newSourceID <= 0 || newTargetID <= 0 || newSourceID == newTargetID {
			continue
		}
		note := truncateRunes(strings.TrimSpace(l.Note), 500)
		createdAt := l.CreatedAt
		if createdAt.IsZero() {
			createdAt = time.Now().UTC()
		}
		// Idempotent merge: insert only if missing; never overwrite a user's locally edited note.
		res, insErr := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO entry_links(user_id, source_entry_id, target_entry_id, relation_type, note, created_at)
			SELECT ?, ?, ?, 'manual', ?, ?
			WHERE EXISTS (SELECT 1 FROM entries WHERE id = ? AND user_id = ?)
			  AND EXISTS (SELECT 1 FROM entries WHERE id = ? AND user_id = ?)
		`, userID, newSourceID, newTargetID, note, createdAt.UTC(), newSourceID, userID, newTargetID, userID)
		if insErr != nil {
			return insErr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			summary.RestoredLinks++
		} else if note != "" {
			if _, updErr := tx.ExecContext(ctx, `
				UPDATE entry_links
				SET note = ?
				WHERE user_id = ? AND source_entry_id = ? AND target_entry_id = ? AND relation_type = 'manual' AND note = ''
			`, note, userID, newSourceID, newTargetID); updErr != nil {
				return updErr
			}
		}
	}
	return tx.Commit()
}

func restoreAssetsFromZIP(ctx context.Context, assetsDir string, zr *zip.Reader, assetRewriteMap map[string]map[string]struct{}, summary *RestoreSummary) error {
	if strings.TrimSpace(assetsDir) == "" || zr == nil || len(assetRewriteMap) == 0 {
		return nil
	}
	absAssetsDir, err := filepath.Abs(assetsDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absAssetsDir, 0o755); err != nil {
		return err
	}

	copyBuf := make([]byte, 32*1024)
	var totalBytes int64
	var processedFiles int
	for _, f := range zr.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !strings.HasPrefix(f.Name, "assets/") || f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 || !f.Mode().IsRegular() {
			continue
		}
		rel := strings.TrimPrefix(f.Name, "assets/")
		if !db.IsValidAssetRelPath(rel) {
			continue
		}
		destSet, referenced := assetRewriteMap[rel]
		if !referenced || len(destSet) == 0 {
			continue
		}
		destRels := make([]string, 0, len(destSet))
		for destRel := range destSet {
			if db.IsValidAssetRelPath(destRel) {
				destRels = append(destRels, destRel)
			}
		}
		sort.Strings(destRels)
		for _, destRel := range destRels {
			dstPath := filepath.Join(absAssetsDir, filepath.FromSlash(destRel))
			relCheck, relErr := filepath.Rel(absAssetsDir, dstPath)
			if relErr != nil || strings.HasPrefix(relCheck, "..") {
				continue
			}
			if _, statErr := os.Stat(dstPath); statErr == nil {
				continue
			}

			processedFiles++
			if processedFiles > maxRestoreAssetFiles {
				return fmt.Errorf("归档资产文件数量超过上限 (%d)", maxRestoreAssetFiles)
			}

			parentDir := filepath.Dir(dstPath)
			if err := os.MkdirAll(parentDir, 0o755); err != nil {
				return err
			}
			tmpAsset, err := os.CreateTemp(parentDir, ".restore-asset-*")
			if err != nil {
				return err
			}
			tmpAssetPath := tmpAsset.Name()
			cleanupTmp := func() {
				_ = tmpAsset.Close()
				_ = os.Remove(tmpAssetPath)
			}

			rc, oErr := f.Open()
			if oErr != nil {
				cleanupTmp()
				return oErr
			}
			written, copyErr := io.CopyBuffer(tmpAsset, io.LimitReader(rc, maxSingleAssetRestoreBytes+1), copyBuf)
			_ = rc.Close()
			totalBytes += written
			if copyErr != nil {
				cleanupTmp()
				return copyErr
			}
			if totalBytes > maxFullZipRestoreBytes {
				cleanupTmp()
				return fmt.Errorf("归档资产解压总大小超过上限 (%d MB)", maxFullZipRestoreBytes/(1024*1024))
			}
			if written == 0 || written > maxSingleAssetRestoreBytes {
				cleanupTmp()
				continue
			}
			if cErr := tmpAsset.Close(); cErr != nil {
				_ = os.Remove(tmpAssetPath)
				return cErr
			}
			if rnErr := os.Rename(tmpAssetPath, dstPath); rnErr != nil {
				_ = os.Remove(tmpAssetPath)
				return rnErr
			}
			summary.RestoredAssets++
		}
	}
	return nil
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// RunScheduledBackupsWithOverride runs automatic WebDAV backups, honoring overrideProxy (e.g. built-in Clash)
// ahead of DB proxy_url, falling back to defaultProxy when proxy_url is empty, or direct when directOverride is true.
func RunScheduledBackupsWithOverride(ctx context.Context, store *db.Store, overrideProxy, defaultProxy string, directOverride, allowPrivate bool) {
	rows, err := store.DB.QueryContext(ctx, `
		SELECT u.id, u.username, u.role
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
		role     string
	}
	var users []targetUser
	for rows.Next() {
		var u targetUser
		if scanErr := rows.Scan(&u.id, &u.username, &u.role); scanErr == nil {
			users = append(users, u)
		}
	}
	rows.Close()

	var effectiveProxy string
	if !directOverride {
		effectiveProxy = strings.TrimSpace(overrideProxy)
		if effectiveProxy == "" {
			effectiveProxy = strings.TrimSpace(store.GetSetting(ctx, "proxy_url"))
		}
		if effectiveProxy == "" {
			effectiveProxy = defaultProxy
		}
	}

	for _, u := range users {
		if ctx.Err() != nil {
			return
		}
		res, bErr := RunBackupForUserWithOptions(ctx, store, u.id, u.username, BackupOptions{
			IsAdmin: u.role == "admin",
		}, effectiveProxy, allowPrivate)
		if bErr != nil {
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
