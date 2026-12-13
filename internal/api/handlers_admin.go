package api

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/feedweir/feedweir/internal/auth"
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
