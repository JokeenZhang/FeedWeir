package api

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/webdav"
)

func (s *Server) handleGetWebDAVConfig(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	cfg, err := webdav.LoadUserConfig(r.Context(), s.store, user.ID, s.effectiveProxy(r.Context()), s.cfg.AllowPrivateFeeds)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg.View})
}

func (s *Server) handleUpdateWebDAVConfig(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Enabled       *bool   `json:"enabled"`
		URL           *string `json:"url"`
		Username      *string `json:"username"`
		Password      *string `json:"password"`
		ClearPassword bool    `json:"clear_password"`
		Path          *string `json:"path"`
		Mode          *string `json:"mode"`
		AssetScope    *string `json:"asset_scope"`
		KeepCount     *int    `json:"keep_count"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	if body.Password != nil {
		if len(*body.Password) > 512 || strings.ContainsAny(*body.Password, "\r\n\x00") {
			writeErr(w, http.StatusBadRequest, "WebDAV 密码格式无效或过长")
			return
		}
	}

	updates := make(map[string]string)
	if body.Enabled != nil {
		if *body.Enabled {
			updates["webdav_enabled"] = "true"
		} else {
			updates["webdav_enabled"] = "false"
		}
	}
	if body.URL != nil {
		updates["webdav_url"] = strings.TrimSpace(*body.URL)
	}
	if body.Username != nil {
		updates["webdav_username"] = strings.TrimSpace(*body.Username)
	}
	if body.Path != nil {
		normPath, err := webdav.NormalizeRemotePath(*body.Path)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if normPath == "" {
			normPath = "/FeedWeir"
		}
		updates["webdav_path"] = normPath
	}
	isAdmin := user.Role == auth.RoleAdmin
	if body.Mode != nil {
		mode := strings.TrimSpace(*body.Mode)
		if mode == "db" && !isAdmin {
			writeErr(w, http.StatusForbidden, "仅管理员可开启整库 SQLite 快照备份")
			return
		}
		updates["webdav_mode"] = mode
	}
	if body.AssetScope != nil {
		updates["webdav_asset_scope"] = strings.TrimSpace(*body.AssetScope)
	}
	if body.KeepCount != nil {
		updates["webdav_keep_count"] = strconv.Itoa(*body.KeepCount)
	}

	if len(updates) > 0 {
		if err := s.store.UpdateSettingsForUser(r.Context(), user.ID, isAdmin, updates); err != nil {
			if errors.Is(err, db.ErrForbiddenSetting) {
				writeErr(w, http.StatusForbidden, err.Error())
				return
			}
			if errors.Is(err, db.ErrInvalidSetting) {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	if body.ClearPassword {
		if err := s.store.DeleteUserSecret(r.Context(), user.ID, db.SecretWebDAVPassword); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else if body.Password != nil && *body.Password != "" {
		if err := s.store.SetUserSecret(r.Context(), user.ID, db.SecretWebDAVPassword, *body.Password); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	cfg, err := webdav.LoadUserConfig(r.Context(), s.store, user.ID, s.effectiveProxy(r.Context()), s.cfg.AllowPrivateFeeds)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg.View})
}

func (s *Server) handleTestWebDAV(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		URL           *string `json:"url"`
		Username      *string `json:"username"`
		Password      *string `json:"password"`
		ClearPassword bool    `json:"clear_password"`
		Path          *string `json:"path"`
	}
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	cfg, err := webdav.LoadUserConfig(r.Context(), s.store, user.ID, s.effectiveProxy(r.Context()), s.cfg.AllowPrivateFeeds)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cc := cfg.ClientCfg
	if body.URL != nil {
		cc.URL = strings.TrimSpace(*body.URL)
	}
	if body.Username != nil {
		cc.Username = strings.TrimSpace(*body.Username)
	}
	if body.Path != nil {
		cc.Path = strings.TrimSpace(*body.Path)
	}
	if body.ClearPassword {
		cc.Password = ""
	} else if body.Password != nil && *body.Password != "" {
		cc.Password = *body.Password
	}

	client, err := webdav.NewClient(cc)
	if err != nil {
		writeErr(w, http.StatusBadRequest, applog.RedactError(err))
		return
	}
	if err := client.TestConnection(r.Context()); err != nil {
		writeErr(w, http.StatusBadGateway, applog.RedactError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRunWebDAVBackup(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Mode       string `json:"mode"`
		AssetScope string `json:"asset_scope"`
	}
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	mode := strings.TrimSpace(body.Mode)
	if mode != "" && mode != "profile" && mode != "full" && mode != "db" {
		writeErr(w, http.StatusBadRequest, "mode 须为 profile、full 或 db")
		return
	}
	isAdmin := user.Role == auth.RoleAdmin
	if mode == "db" && !isAdmin {
		writeErr(w, http.StatusForbidden, "仅管理员可执行整库 SQLite 快照备份")
		return
	}
	assetScope := strings.TrimSpace(body.AssetScope)
	if assetScope != "" && assetScope != "protected" && assetScope != "none" && assetScope != "all" {
		writeErr(w, http.StatusBadRequest, "asset_scope 须为 protected、none 或 all")
		return
	}

	res, err := webdav.RunBackupForUserWithOptions(
		r.Context(),
		s.store,
		user.ID,
		user.Username,
		webdav.BackupOptions{
			ModeOverride:       mode,
			AssetScopeOverride: assetScope,
			IsAdmin:            isAdmin,
		},
		s.effectiveProxy(r.Context()),
		s.cfg.AllowPrivateFeeds,
	)
	if err != nil {
		writeErr(w, http.StatusBadGateway, applog.RedactError(err))
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListWebDAVBackups(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	files, err := webdav.ListBackupsForUserWithRole(
		r.Context(),
		s.store,
		user.ID,
		user.Username,
		user.Role == auth.RoleAdmin,
		s.effectiveProxy(r.Context()),
		s.cfg.AllowPrivateFeeds,
	)
	if err != nil {
		writeErr(w, http.StatusBadGateway, applog.RedactError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleRestoreWebDAVBackup(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Filename string `json:"filename"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	filename := strings.TrimSpace(body.Filename)
	if !webdav.IsValidBackupFilename(filename) {
		writeErr(w, http.StatusBadRequest, "无效的备份文件名")
		return
	}
	isAdmin := user.Role == auth.RoleAdmin
	if strings.HasPrefix(filename, "feedweir-db-") && !isAdmin {
		writeErr(w, http.StatusForbidden, "仅管理员可恢复整库 SQLite 快照")
		return
	}

	summary, err := webdav.RestoreBackupForUserWithRole(
		r.Context(),
		s.store,
		user.ID,
		user.Username,
		filename,
		isAdmin,
		s.effectiveProxy(r.Context()),
		s.cfg.AllowPrivateFeeds,
	)
	if err != nil {
		writeErr(w, http.StatusBadGateway, applog.RedactError(err))
		return
	}
	writeJSON(w, http.StatusOK, summary)
}
