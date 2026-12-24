package api

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
)

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	settings, err := s.store.GetEffectiveSettings(r.Context(), user.ID, user.Role == auth.RoleAdmin)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Settings map[string]string `json:"settings"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(body.Settings) == 0 {
		writeErr(w, http.StatusBadRequest, "empty settings")
		return
	}
	isAdmin := user.Role == auth.RoleAdmin
	if err := s.store.UpdateSettingsForUser(r.Context(), user.ID, isAdmin, body.Settings); err != nil {
		if errors.Is(err, db.ErrForbiddenSetting) {
			writeErr(w, http.StatusForbidden, "仅管理员可修改全局系统设置")
			return
		}
		if errors.Is(err, db.ErrInvalidSetting) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	settings, _ := s.store.GetEffectiveSettings(r.Context(), user.ID, isAdmin)
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func (s *Server) handleMyStats(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	stats, err := s.store.GetUserStorageStats(r.Context(), user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	policy, _ := s.store.ResolveUserRetentionPolicy(r.Context(), user.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"stats":            stats,
		"retention_policy": policy,
	})
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	backups, err := s.store.ListBackups(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	stats, err := s.store.GetStorageStats(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	policy, _ := s.store.ResolveUserRetentionPolicy(r.Context(), user.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"backups":          backups,
		"stats":            stats,
		"retention_policy": policy,
	})
}

func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	keepCount, _ := strconv.Atoi(s.store.GetSetting(r.Context(), "backup_keep_count"))
	if keepCount <= 0 {
		keepCount = 14
	}
	rec, err := s.store.CreateBackup(r.Context(), "manual", keepCount)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	filename := r.PathValue("filename")
	path, err := s.store.GetBackupPath(filename)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		writeErr(w, http.StatusNotFound, "backup file not found")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	http.ServeFile(w, r, path)
}

func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	filename := r.PathValue("filename")
	if err := s.store.DeleteBackup(r.Context(), filename); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRunMaintenancePrune(w http.ResponseWriter, r *http.Request) {
	pruned, removedFromPrune, err := s.store.PruneOldEntriesForAllUsers(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sweptCount, _, err := s.store.SweepOrphanAssets(r.Context(), 15*time.Minute)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pruned_entries": pruned,
		"removed_assets": removedFromPrune + sweptCount,
	})
}

func (s *Server) handleRunMyPrune(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	policy, err := s.store.ResolveUserRetentionPolicy(r.Context(), user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	pruned, removedAssets, err := s.store.PruneOldEntriesForUser(
		r.Context(),
		user.ID,
		policy.EffectiveReadDays,
		policy.EffectiveUnreadDays,
	)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pruned_entries":   pruned,
		"removed_assets":   removedAssets,
		"retention_policy": policy,
	})
}

func sanitizeArchiveUsername(username string) string {
	var b strings.Builder
	for _, r := range username {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	clean := strings.Trim(b.String(), "._-")
	if clean == "" {
		return "user"
	}
	return clean
}

func (s *Server) handleExportArchive(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	rawScope := strings.TrimSpace(r.URL.Query().Get("assets"))
	if rawScope != "" && rawScope != "protected" && rawScope != "none" && rawScope != "all" {
		writeErr(w, http.StatusBadRequest, "assets 参数须为 protected、none 或 all")
		return
	}
	prep, err := exporter.PrepareArchiveWithOptions(r.Context(), s.store, user.ID, exporter.ArchiveOptions{
		AssetScope: exporter.NormalizeAssetScope(rawScope),
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "准备导出归档失败: "+err.Error())
		return
	}
	filename := fmt.Sprintf("feedweir-%s-archive-%s.zip", sanitizeArchiveUsername(user.Username), time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/zip")
	if disp := mime.FormatMediaType("attachment", map[string]string{"filename": filename}); disp != "" {
		w.Header().Set("Content-Disposition", disp)
	} else {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	}
	if err := prep.WriteZIP(w); err != nil {
		applog.L("api").Error("export archive zip write failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
	}
}

func (s *Server) handleMediaProxy(w http.ResponseWriter, r *http.Request) {
	initialProxy, fallbackProxy := s.resolveRequestProxy(r.Context(), false)
	s.media.ProxyImageWithFallback(w, r, initialProxy, fallbackProxy)
}

func (s *Server) handleMediaAsset(w http.ResponseWriter, r *http.Request) {
	prefix := r.PathValue("prefix")
	filename := r.PathValue("file")
	rel := prefix + "/" + filename
	if !db.IsValidAssetRelPath(rel) {
		http.Error(w, "invalid asset path", http.StatusBadRequest)
		return
	}
	uid := mediaUserIDFromContext(r.Context())
	if uid <= 0 || !s.store.UserCanAccessAsset(r.Context(), uid, rel) {
		applog.L("media").Warn("media asset access denied",
			"req_id", applog.RequestID(r.Context()),
			"user_id", uid,
		)
		setRecordedError(w, "asset not found")
		http.Error(w, "asset not found", http.StatusNotFound)
		return
	}
	s.media.ServeAsset(w, r, prefix, filename)
}
