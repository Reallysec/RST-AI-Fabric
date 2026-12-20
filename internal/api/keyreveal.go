// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
	"golang.org/x/crypto/bcrypt"
)

const (
	// revealMaxFail wrong passwords or codes per user within loginWindow.
	revealMaxFail = 5
	// revealFreshLogin: accounts with neither a password checked here nor
	// MFA (OIDC, Feishu) confirm by having signed in this recently.
	revealFreshLogin = 10 * time.Minute
)

// keyRevealOn reports whether new keys keep an encrypted, viewable copy.
func (s *Server) keyRevealOn() bool {
	return s.Secrets != nil && !s.SystemSettings().DisableKeyReveal
}

// sealSecret returns the encrypted copy of a new key's secret ("" when
// viewing again is off or unavailable).
func (s *Server) sealSecret(keyID, secret string) string {
	if !s.keyRevealOn() {
		return ""
	}
	return s.Secrets.Seal(secret, keyID)
}

// revealKey returns a key's secret again to its creator or an admin after
// they confirm their identity. Console sessions only: an API token cannot
// read secrets.
func (s *Server) revealKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	if currentSessionHash(r) == "" {
		writeError(w, http.StatusForbidden, "session_required", "查看 Key 只能在控制台登录后操作，不接受 API 令牌")
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	k, err := s.Store.GetKey(r.Context(), r.PathValue("id"), period())
	if errors.Is(err, store.ErrNotFound) || (err == nil && !sc.canManageKey(k)) {
		writeError(w, http.StatusNotFound, "not_found", "记录不存在")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	u := sc.user
	if u.Role != "admin" && k.CreatedBy != u.ID {
		writeError(w, http.StatusForbidden, "not_creator", "只有 Key 的创建者和管理员可以查看")
		return
	}
	if s.SystemSettings().DisableKeyReveal {
		writeError(w, http.StatusConflict, "reveal_disabled", "管理员已关闭再次查看 Key，Key 只在创建时显示一次")
		return
	}
	if !k.Revealable {
		writeError(w, http.StatusConflict, "not_revealable", "这个 Key 创建时没有保存，无法再次查看；如已遗失，请删除后重新创建")
		return
	}
	if s.Secrets == nil {
		writeError(w, http.StatusServiceUnavailable, "vault_unavailable", "Key 加密密钥不可用，暂时无法查看，请联系管理员检查服务日志")
		return
	}
	failed := false
	end, ok := s.logins.begin(r.Context(), confirmKey(u), revealMaxFail)
	defer func() { end(failed) }()
	if !ok {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "验证失败次数过多，请 15 分钟后再试")
		return
	}
	if aerr := s.confirmIdentity(r, u, in.Password, in.Code); aerr != nil {
		if aerr.code == "wrong_password" || aerr.code == "invalid_code" {
			failed = true
			s.audit(r, "key.reveal_failed", "key", k.ID, map[string]string{"prefix": k.Prefix, "reason": aerr.code})
		}
		aerr.write(w)
		return
	}
	enc, err := s.Store.KeySecretEnc(r.Context(), k.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	secret, err := s.Secrets.Open(enc, k.ID)
	if enc == "" || err != nil {
		slog.Error("reveal key", "key", k.ID, "err", err)
		writeError(w, http.StatusConflict, "undecryptable", "无法解密这个 Key：加密密钥已更换，或与创建它的网关不一致。如已遗失，请删除后重新创建")
		return
	}
	s.audit(r, "key.reveal", "key", k.ID, map[string]string{"name": k.Name, "prefix": k.Prefix})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret})
}

// confirmIdentity re-checks the signed-in user: the console password for
// local accounts, the directory password for LDAP, otherwise the MFA code,
// or for SSO accounts without MFA a sign-in within revealFreshLogin.
func (s *Server) confirmIdentity(r *http.Request, u *store.User, password, code string) *apiErr {
	switch u.AuthSource {
	case "local":
		if password == "" {
			return &apiErr{http.StatusBadRequest, "password_required", "请输入登录密码"}
		}
		if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
			return &apiErr{http.StatusBadRequest, "wrong_password", "密码不正确"}
		}
		return nil
	case "ldap":
		if password == "" {
			return &apiErr{http.StatusBadRequest, "password_required", "请输入目录账号（LDAP）密码"}
		}
		if s.Directory == nil {
			return &apiErr{http.StatusServiceUnavailable, "ldap_unavailable", "目录服务暂时不可用，请稍后重试"}
		}
		var refused *apiErr
		switch err := s.Directory.Confirm(u, password); {
		case err == nil:
			return nil
		case errors.As(err, &refused):
			return refused
		case errors.Is(err, ErrWrongPassword):
			return &apiErr{http.StatusBadRequest, "wrong_password", "密码不正确"}
		default:
			slog.Error("confirm identity: directory", "err", err)
			return &apiErr{status: http.StatusInternalServerError}
		}
	}
	if u.MFAEnabled {
		code = strings.TrimSpace(code)
		if code == "" {
			return &apiErr{http.StatusBadRequest, "code_required", "请输入两步验证码"}
		}
		if !s.totp.Verify(u.ID, u.MFASecret, code, time.Now()) {
			return &apiErr{http.StatusBadRequest, "invalid_code", "验证码不正确，请确认手机时间准确"}
		}
		return nil
	}
	started, err := s.Store.SessionCreatedAt(r.Context(), currentSessionHash(r))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		slog.Error("reveal key: session", "err", err)
		return &apiErr{status: http.StatusInternalServerError}
	}
	if err != nil || time.Since(started) > revealFreshLogin {
		return &apiErr{http.StatusForbidden, "reauth_required", "你的账号通过单点登录，请退出后重新登录，登录后 10 分钟内可以查看 Key"}
	}
	return nil
}
