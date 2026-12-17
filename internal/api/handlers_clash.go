package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/clash"
)

func clashErrorStatus(err error) int {
	switch {
	case errors.Is(err, clash.ErrInvalidConfig):
		return http.StatusBadRequest
	case errors.Is(err, clash.ErrNotRunning):
		return http.StatusConflict
	case errors.Is(err, clash.ErrUnsupportedPlatform):
		return http.StatusNotImplemented
	case errors.Is(err, clash.ErrServiceClosed):
		return http.StatusServiceUnavailable
	default:
		return http.StatusBadGateway
	}
}

func writeClashError(w http.ResponseWriter, code int, err error, status *clash.Status) {
	msg := applog.RedactError(err)
	if code >= http.StatusInternalServerError {
		setRecordedError(w, msg)
	}
	payload := map[string]any{"error": msg}
	if status != nil {
		payload["status"] = status
	}
	writeJSON(w, code, payload)
}

func (s *Server) handleAdminClashStatus(w http.ResponseWriter, r *http.Request) {
	if s.clash == nil {
		writeErr(w, http.StatusServiceUnavailable, "内置 Clash 服务未初始化")
		return
	}
	writeJSON(w, http.StatusOK, s.clash.GetStatus(r.Context()))
}

func (s *Server) handleAdminClashUpdateConfig(w http.ResponseWriter, r *http.Request) {
	if s.clash == nil {
		writeErr(w, http.StatusServiceUnavailable, "内置 Clash 服务未初始化")
		return
	}
	var body clash.ConfigPatch
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	status, err := s.clash.UpdateConfig(r.Context(), body)
	if err != nil {
		code := clashErrorStatus(err)
		if code == http.StatusBadRequest {
			writeClashError(w, code, err, nil)
			return
		}
		writeClashError(w, code, err, &status)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleAdminClashRefresh(w http.ResponseWriter, r *http.Request) {
	if s.clash == nil {
		writeErr(w, http.StatusServiceUnavailable, "内置 Clash 服务未初始化")
		return
	}
	status, err := s.clash.RefreshSubscription(r.Context())
	if err != nil {
		code := clashErrorStatus(err)
		var stPtr *clash.Status
		if code != http.StatusConflict {
			stPtr = &status
		}
		writeClashError(w, code, err, stPtr)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleAdminClashSelectNode(w http.ResponseWriter, r *http.Request) {
	if s.clash == nil {
		writeErr(w, http.StatusServiceUnavailable, "内置 Clash 服务未初始化")
		return
	}
	var body struct {
		Node string `json:"node"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(body.Node) == "" {
		writeErr(w, http.StatusBadRequest, "请选择节点")
		return
	}
	status, err := s.clash.SelectNode(r.Context(), body.Node)
	if err != nil {
		writeClashError(w, clashErrorStatus(err), err, nil)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleAdminClashTestDelays(w http.ResponseWriter, r *http.Request) {
	if s.clash == nil {
		writeErr(w, http.StatusServiceUnavailable, "内置 Clash 服务未初始化")
		return
	}
	status, err := s.clash.TestDelays(r.Context())
	if err != nil {
		code := clashErrorStatus(err)
		var stPtr *clash.Status
		if code != http.StatusConflict {
			stPtr = &status
		}
		writeClashError(w, code, err, stPtr)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleAdminClashInstallBinary(w http.ResponseWriter, r *http.Request) {
	if s.clash == nil {
		writeErr(w, http.StatusServiceUnavailable, "内置 Clash 服务未初始化")
		return
	}
	fallbackProxy := strings.TrimSpace(s.store.GetSetting(r.Context(), "proxy_url"))
	if fallbackProxy == "" {
		fallbackProxy = s.cfg.ProxyURL
	}
	status, err := s.clash.InstallBinary(r.Context(), fallbackProxy)
	if err != nil {
		code := clashErrorStatus(err)
		if r.Context().Err() != nil && errors.Is(err, r.Context().Err()) {
			code = http.StatusRequestTimeout
		}
		writeClashError(w, code, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, status)
}
