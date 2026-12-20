// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/mfa"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"golang.org/x/crypto/bcrypt"
)

const (
	mfaChallengeTTL      = 5 * time.Minute
	mfaChallengeAttempts = 5
)

// mfaChallenges holds password-verified logins waiting for a TOTP code.
type mfaChallenges struct {
	mu sync.Mutex
	m  map[string]*mfaChallenge
}

type mfaChallenge struct {
	userID   string
	expires  time.Time
	attempts int
}

func newMFAChallenges() *mfaChallenges { return &mfaChallenges{m: map[string]*mfaChallenge{}} }

func (c *mfaChallenges) issue(userID string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	tok := base64.RawURLEncoding.EncodeToString(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, v := range c.m {
		if now.After(v.expires) {
			delete(c.m, k)
		}
	}
	c.m[tok] = &mfaChallenge{userID: userID, expires: now.Add(mfaChallengeTTL)}
	return tok
}

// attempt returns the user id for a live challenge and counts the attempt;
// the challenge is burnt after too many tries.
func (c *mfaChallenges) attempt(tok string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := c.m[tok]
	if ch == nil || time.Now().After(ch.expires) {
		delete(c.m, tok)
		return "", false
	}
	ch.attempts++
	if ch.attempts > mfaChallengeAttempts {
		delete(c.m, tok)
		return "", false
	}
	return ch.userID, true
}

func (c *mfaChallenges) done(tok string) {
	c.mu.Lock()
	delete(c.m, tok)
	c.mu.Unlock()
}

func (s *Server) mfaVerify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		MFAToken string `json:"mfa_token"`
		Code     string `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	uid, ok := s.challenges.attempt(in.MFAToken)
	if !ok {
		writeError(w, http.StatusUnauthorized, "mfa_expired", "验证已过期，请重新登录")
		return
	}
	u, err := s.Store.GetUser(r.Context(), uid)
	if err != nil || u.Disabled || !u.MFAEnabled {
		writeError(w, http.StatusUnauthorized, "mfa_expired", "验证已过期，请重新登录")
		return
	}
	failed := false
	end, ok := s.logins.begin(r.Context(), loginKey(u.Username), userMaxFail)
	defer func() { end(failed) }()
	if !ok {
		s.challenges.done(in.MFAToken)
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "验证失败次数过多，请 15 分钟后再试")
		return
	}
	if !s.totp.Verify(u.ID, u.MFASecret, in.Code, time.Now()) {
		failed = true
		s.audit(r, "auth.login_failed", "user", u.ID, map[string]string{"username": u.Username, "reason": "mfa"})
		writeError(w, http.StatusUnauthorized, "invalid_code", "验证码不正确")
		return
	}
	s.challenges.done(in.MFAToken)
	s.startSession(w, r, u, true)
}

func (s *Server) mfaSetup(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if u.MFAEnabled {
		writeError(w, http.StatusConflict, "mfa_already_enabled", "已开启双因素认证，如需更换请先关闭")
		return
	}
	secret := mfa.NewSecret()
	if err := s.Store.SetMFA(r.Context(), u.ID, secret, false); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "otpauth_url": mfa.URL(s.currentBranding().ProductName, u.Username, secret)})
}

func (s *Server) mfaEnable(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	if !decode(w, r, &in) {
		return
	}
	u := currentUser(r)
	if u.MFAEnabled {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if u.MFASecret == "" {
		writeError(w, http.StatusBadRequest, "mfa_not_setup", "请先生成密钥")
		return
	}
	if !s.totp.Verify(u.ID, u.MFASecret, in.Code, time.Now()) {
		writeError(w, http.StatusBadRequest, "invalid_code", "验证码不正确，请确认手机时间准确")
		return
	}
	if err := s.Store.SetMFA(r.Context(), u.ID, u.MFASecret, true); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "auth.mfa_enable", "user", u.ID, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) mfaDisable(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password, Code string }
	if !decode(w, r, &in) {
		return
	}
	u := currentUser(r)
	key, limit := loginKey(u.Username), userMaxFail
	if u.AuthSource == "local" {
		key, limit = confirmKey(u), revealMaxFail
	}
	failed := false
	end, ok := s.logins.begin(r.Context(), key, limit)
	defer func() {
		if failed {
			s.audit(r, "auth.confirm_failed", "user", u.ID, map[string]string{"for": "mfa_disable"})
		}
		end(failed)
	}()
	if !ok {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "验证失败次数过多，请 15 分钟后再试")
		return
	}
	if u.AuthSource == "local" {
		if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Password)) != nil {
			failed = true
			writeError(w, http.StatusBadRequest, "wrong_password", "密码不正确")
			return
		}
	} else {
		// SSO, Feishu and LDAP accounts have no console password (the stored
		// hash is a placeholder): they confirm with a current TOTP code.
		if !u.MFAEnabled || !s.totp.Verify(u.ID, u.MFASecret, in.Code, time.Now()) {
			failed = true
			writeError(w, http.StatusBadRequest, "invalid_code", "验证码不正确")
			return
		}
	}
	if err := s.Store.SetMFA(r.Context(), u.ID, "", false); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "auth.mfa_disable", "user", u.ID, nil)
	w.WriteHeader(http.StatusNoContent)
}

// mfaSetupRequired applies the require_mfa_for_admins policy to u. Local and
// LDAP accounts sign in with a password on the console's own form, so both
// need the second factor; OIDC and Feishu leave MFA to the identity provider.
func (s *Server) mfaSetupRequired(u *store.User) bool {
	return u.Role == "admin" && !u.MFAEnabled && (u.AuthSource == "local" || u.AuthSource == "ldap") &&
		s.SystemSettings().RequireMFAForAdmins
}
