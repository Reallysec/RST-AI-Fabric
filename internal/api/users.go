// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"net/http"
	"regexp"

	"github.com/reallysec/rst-ai-fabric/internal/store"
	"golang.org/x/crypto/bcrypt"
)

var usernameRE = regexp.MustCompile(`^[A-Za-z0-9._-]{3,64}$`)

func validRole(r string) bool {
	return r == "admin" || r == "viewer" || r == "member" || r == "auditor"
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users})
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password, Role string }
	if !decode(w, r, &in) {
		return
	}
	switch {
	case !usernameRE.MatchString(in.Username):
		writeError(w, http.StatusBadRequest, "invalid", "用户名为 3–64 位字母、数字或 . _ -")
		return
	case len(in.Password) < minPasswordLen:
		writeError(w, http.StatusBadRequest, "weak_password", "密码至少 8 位")
		return
	case !validRole(in.Role):
		writeError(w, http.StatusBadRequest, "invalid", "角色只能是 admin、viewer、auditor 或 member")
		return
	}
	if !s.assignable(w, in.Role) {
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		internalError(w, err)
		return
	}
	u := &store.User{ID: newID("usr_"), Username: in.Username, PasswordHash: string(hash), Role: in.Role}
	if err := s.Store.CreateUser(r.Context(), u); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "user.create", "user", u.ID, map[string]string{"username": u.Username, "role": u.Role})
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Role     *string `json:"role"`
		Disabled *bool   `json:"disabled"`
		Password *string `json:"password"`
		MFAReset bool    `json:"mfa_reset"`
	}
	if !decode(w, r, &in) {
		return
	}
	u, err := s.Store.GetUser(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	self := u.ID == currentUser(r).ID
	// Resetting your own password or 2FA here would skip the current-password /
	// TOTP proof the personal endpoints require, so a hijacked admin session could
	// lock the real owner out. Send admins to their personal settings instead.
	if self && (in.Password != nil || in.MFAReset) {
		writeError(w, http.StatusBadRequest, "self", "请在个人设置中修改自己的密码或双因素认证")
		return
	}
	changes, change := map[string]any{}, store.UserChange{}
	if in.Role != nil && *in.Role != u.Role {
		if !validRole(*in.Role) {
			writeError(w, http.StatusBadRequest, "invalid", "角色只能是 admin、viewer、auditor 或 member")
			return
		}
		if self {
			writeError(w, http.StatusBadRequest, "self", "不能修改自己的角色")
			return
		}
		if !s.assignable(w, *in.Role) {
			return
		}
		u.Role, change.Role, changes["role"] = *in.Role, in.Role, *in.Role
	}
	if in.Disabled != nil && *in.Disabled != u.Disabled {
		if self {
			writeError(w, http.StatusBadRequest, "self", "不能禁用自己")
			return
		}
		u.Disabled, change.Disabled, changes["disabled"] = *in.Disabled, in.Disabled, *in.Disabled
	}
	revoke := u.Disabled
	if in.Password != nil && u.AuthSource != "local" {
		writeError(w, http.StatusBadRequest, "external_account", "该账号由单点登录 / 飞书 / LDAP 管理，密码请在对应的身份系统中修改")
		return
	}
	if in.Password != nil {
		if len(*in.Password) < minPasswordLen {
			writeError(w, http.StatusBadRequest, "weak_password", "密码至少 8 位")
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(*in.Password), bcrypt.DefaultCost)
		if err != nil {
			internalError(w, err)
			return
		}
		newHash := string(hash)
		change.PasswordHash, changes["password_reset"], revoke = &newHash, true, true
	}
	if in.MFAReset && (u.MFAEnabled || u.MFASecret != "") {
		u.MFASecret, u.MFAEnabled, changes["mfa_reset"], revoke = "", false, true, true
	}
	if u.Role != "admin" || u.Disabled {
		n, err := s.Store.CountActiveAdmins(r.Context(), u.ID)
		if err != nil {
			internalError(w, err)
			return
		}
		if n == 0 {
			writeError(w, http.StatusConflict, "last_admin", "系统至少需要一个可用的管理员")
			return
		}
	}
	if err := s.Store.UpdateUser(r.Context(), u.ID, change); err != nil {
		storeError(w, err)
		return
	}
	if in.MFAReset {
		if err := s.Store.SetMFA(r.Context(), u.ID, "", false); err != nil {
			internalError(w, err)
			return
		}
	}
	if revoke {
		keep := ""
		if self {
			keep = currentSessionHash(r)
		}
		_ = s.Store.DeleteUserSessions(r.Context(), u.ID, keep)
	}
	if len(changes) > 0 {
		changes["username"] = u.Username
		s.audit(r, "user.update", "user", u.ID, changes)
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == currentUser(r).ID {
		writeError(w, http.StatusBadRequest, "self", "不能删除自己")
		return
	}
	u, err := s.Store.GetUser(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	if u.Role == "admin" && !u.Disabled {
		n, err := s.Store.CountActiveAdmins(r.Context(), u.ID)
		if err != nil {
			internalError(w, err)
			return
		}
		if n == 0 {
			writeError(w, http.StatusConflict, "last_admin", "系统至少需要一个可用的管理员")
			return
		}
	}
	if err := s.Store.DeleteUser(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "user.delete", "user", id, map[string]string{"username": u.Username})
	w.WriteHeader(http.StatusNoContent)
}
