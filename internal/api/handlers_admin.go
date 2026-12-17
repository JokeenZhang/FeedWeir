package api

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/httputil"
)

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.auth.ListUsers(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	u, err := s.auth.CreateUser(r.Context(), body.Username, body.Password, body.Role)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, "用户名需 2-64 位，密码需 6-72 字节，角色仅限 admin/user")
		case errors.Is(err, auth.ErrUsernameExists):
			writeErr(w, http.StatusConflict, "用户名已存在")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	actor, ok := mustUser(w, r)
	if !ok {
		return
	}
	targetID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var input auth.UpdateUserInput
	if err := decodeJSON(r, &input); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	u, err := s.auth.UpdateUser(r.Context(), targetID, actor.ID, input)
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "用户不存在")
		case errors.Is(err, auth.ErrProtectedAdmin):
			writeErr(w, http.StatusBadRequest, "不能禁用或降级自己或最后一个活跃管理员")
		case errors.Is(err, auth.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, "参数或密码格式无效（密码需 6-72 字节）")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	actor, ok := mustUser(w, r)
	if !ok {
		return
	}
	targetID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	if err := s.auth.DeleteUser(r.Context(), targetID, actor.ID); err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "用户不存在")
		case errors.Is(err, auth.ErrProtectedAdmin):
			writeErr(w, http.StatusBadRequest, "不能删除自己或管理员账号，请先降级为普通用户")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminTestProxy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProxyURL string `json:"proxy_url"`
		TestURL  string `json:"test_url"`
	}
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	rawProxy := strings.TrimSpace(body.ProxyURL)
	if rawProxy == "" {
		rawProxy = s.effectiveProxy(r.Context())
	}
	if rawProxy == "" {
		writeErr(w, http.StatusBadRequest, "请先填写全局代理地址")
		return
	}
	normProxy, err := httputil.NormalizeProxyURL(rawProxy)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("代理地址格式无效: %v", err))
		return
	}

	testURL := strings.TrimSpace(body.TestURL)
	if testURL == "" {
		testURL = "https://cp.cloudflare.com/generate_204"
	}
	parsedTarget, err := httputil.ValidateURLForProxy(testURL, s.cfg.AllowPrivateFeeds)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("测试目标地址无效: %v", err))
		return
	}

	client, err := httputil.NewClient(httputil.ClientOptions{
		ProxyURL:       normProxy,
		Timeout:        10 * time.Second,
		AllowPrivateIP: s.cfg.AllowPrivateFeeds,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("构造代理客户端失败: %v", err))
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, parsedTarget.String(), nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Header.Set("User-Agent", "FeedWeir-Proxy-Test/1.0")

	start := time.Now()
	resp, err := client.Do(req)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Sprintf("代理连接失败: %s", applog.RedactError(err)))
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()

	if resp.StatusCode == http.StatusProxyAuthRequired || resp.StatusCode >= 500 {
		writeErr(w, http.StatusBadGateway, fmt.Sprintf("代理返回异常状态 HTTP %d", resp.StatusCode))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"status_code": resp.StatusCode,
		"latency_ms":  latencyMs,
		"test_url":    parsedTarget.String(),
		"proxy_url":   applog.RedactURL(normProxy),
	})
}
