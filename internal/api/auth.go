// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"golang.org/x/crypto/bcrypt"
)

const (
	sessionCookie  = "fabric_session"
	sessionTTL     = 7 * 24 * time.Hour
	minPasswordLen = 8
)

// dummyHash makes failed logins for unknown users cost the same as real ones.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("timing-equaliser"), bcrypt.DefaultCost)

// EnsureAdmin creates the initial admin account when no users exist.
// If password is empty a random one is generated and logged once.
func EnsureAdmin(ctx context.Context, st *store.Store, password string) error {
	n, err := st.CountUsers(ctx)
	if err != nil || n > 0 {
		return err
	}
	generated := password == ""
	if generated {
		b := make([]byte, 12)
		_, _ = rand.Read(b)
		password = base64.RawURLEncoding.EncodeToString(b)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := st.CreateUser(ctx, &store.User{ID: newID("usr_"), Username: "admin", PasswordHash: string(hash), Role: "admin", MustChangePassword: generated}); err != nil {
		return err
	}
	if generated {
		slog.Warn("created initial admin account; change this password after first login", "username", "admin", "password", password)
	} else {
		slog.Info("created initial admin account", "username", "admin")
	}
	return nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if !decode(w, r, &in) {
		return
	}
	in.Username = truncateStr(in.Username, 255) // it is kept in the audit log and the throttle
	ip := s.ip(r)
	s.warnUntrustedProxy(r)
	failed := false
	endIP, okIP := s.logins.begin(r.Context(), ip, loginMaxFail)
	defer func() { endIP(failed) }()
	endUser, okUser := func(bool) {}, false
	if okIP {
		endUser, okUser = s.logins.begin(r.Context(), loginKey(in.Username), userMaxFail)
	}
	defer func() { endUser(failed) }()
	if !okUser {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "登录失败次数过多，请 15 分钟后再试")
		return
	}
	u, err := s.Store.UserByUsername(r.Context(), in.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		internalError(w, err)
		return
	}
	rejected := func() {
		failed = true
		s.audit(r, "auth.login_failed", "user", "", map[string]string{"username": in.Username})
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
	}
	// Directory users (and unknown names, when LDAP is on) are checked
	// against LDAP; local accounts keep their own password even if a
	// directory user has the same name.
	if s.Directory != nil && s.Directory.Enabled() && (errors.Is(err, store.ErrNotFound) || u.AuthSource == "ldap") {
		var refused *apiErr
		u, err = s.Directory.SignIn(r, in.Username, in.Password)
		switch {
		case errors.Is(err, ErrWrongPassword):
			rejected()
			return
		case errors.As(err, &refused):
			refused.write(w)
			return
		case err != nil:
			internalError(w, err)
			return
		}
	} else {
		// Only local accounts sign in with a console password; SSO, Feishu and
		// LDAP accounts authenticate at their identity provider.
		local := err == nil && u.AuthSource == "local"
		hash := dummyHash
		if local {
			hash = []byte(u.PasswordHash)
		}
		if bcrypt.CompareHashAndPassword(hash, []byte(in.Password)) != nil || !local {
			rejected()
			return
		}
	}
	if u.Disabled {
		s.audit(r, "auth.login_failed", "user", u.ID, map[string]string{"username": in.Username, "reason": "disabled"})
		writeError(w, http.StatusUnauthorized, "account_disabled", "账号已被禁用，请联系管理员")
		return
	}
	// Failure counters are not reset on success: a valid login must not let
	// the same IP keep guessing other accounts or TOTP codes.
	if u.MFAEnabled {
		writeJSON(w, http.StatusOK, map[string]any{"mfa_required": true, "mfa_token": s.challenges.issue(u.ID)})
		return
	}
	s.startSession(w, r, u, false)
}

// issueCookie creates a session for u and sets the cookie. via is "password",
// "mfa" or "sso". SSO redirects back to the console, so SameSite is Lax there.
func (s *Server) issueCookie(w http.ResponseWriter, r *http.Request, u *store.User, via string) error {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	expires := time.Now().Add(sessionTTL)
	if err := s.Store.CreateSession(r.Context(), gateway.HashKey(token), u.ID, expires); err != nil {
		return err
	}
	_ = s.Store.TouchLogin(r.Context(), u.ID)
	site := http.SameSiteStrictMode
	if via == "sso" {
		site = http.SameSiteLaxMode
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: s.CookieSecure, SameSite: site})
	s.audit(r.WithContext(context.WithValue(r.Context(), userKey, u)), "auth.login", "user", u.ID, map[string]string{"via": via})
	return nil
}

// startSession issues the session cookie after all login factors passed.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User, viaMFA bool) {
	via := "password"
	if viaMFA {
		via = "mfa"
	}
	if err := s.issueCookie(w, r, u, via); err != nil {
		internalError(w, err)
		return
	}
	u.MFASetupRequired = s.mfaSetupRequired(u)
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		hash := gateway.HashKey(c.Value)
		if u, err := s.Store.SessionUser(r.Context(), hash); err == nil {
			s.audit(r.WithContext(context.WithValue(r.Context(), userKey, u)), "auth.logout", "user", u.ID, nil)
		}
		_ = s.Store.DeleteSession(r.Context(), hash)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.CookieSecure, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": currentUser(r)})
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if !decode(w, r, &in) {
		return
	}
	u := currentUser(r)
	if u.AuthSource != "local" {
		writeError(w, http.StatusBadRequest, "external_account", "你的账号由单点登录 / 飞书 / LDAP 管理，请在对应的身份系统中修改密码")
		return
	}
	failed := false
	end, ok := s.logins.begin(r.Context(), confirmKey(u), revealMaxFail)
	defer func() { end(failed) }()
	if !ok {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "验证失败次数过多，请 15 分钟后再试")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.OldPassword)) != nil {
		failed = true
		s.audit(r, "auth.confirm_failed", "user", u.ID, map[string]string{"for": "password_change"})
		writeError(w, http.StatusBadRequest, "wrong_password", "当前密码不正确")
		return
	}
	if len(in.NewPassword) < minPasswordLen {
		writeError(w, http.StatusBadRequest, "weak_password", "新密码至少 8 位")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		internalError(w, err)
		return
	}
	// Only the password: the account read at the start of the request may have
	// been disabled, demoted or given a new password since.
	err = s.Store.ChangeOwnPassword(r.Context(), u.ID, u.PasswordHash, string(hash))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "会话已过期，请重新登录")
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	_ = s.Store.DeleteUserSessions(r.Context(), u.ID, currentSessionHash(r))
	s.audit(r, "auth.password_change", "user", u.ID, nil)
	w.WriteHeader(http.StatusNoContent)
}

// loginThrottle refuses a key (client IP, username, account) for 15 minutes
// after too many failures. Checks in progress count as failures until they
// end, so requests sent at once cannot all pass before the first one fails.
type loginThrottle struct {
	mu    sync.Mutex
	keys  map[string]*throttled
	sweep time.Time
}

type throttled struct {
	fails   []time.Time
	running int
	ended   chan struct{} // closed when a running check ends
}

func newLoginThrottle() *loginThrottle { return &loginThrottle{keys: map[string]*throttled{}} }

const (
	loginWindow  = 15 * time.Minute
	loginMaxFail = 10 // per client IP
	userMaxFail  = 20 // per username (password and TOTP failures)
)

// loginKey counts wrong passwords and codes for a username.
func loginKey(username string) string { return "u:" + strings.ToLower(strings.TrimSpace(username)) }

// confirmKey counts wrong passwords of a signed-in user confirming who they
// are, so a stolen session cannot be used to guess the password.
func confirmKey(u *store.User) string { return "reveal:" + u.ID }

func (t *throttled) trim(now time.Time) {
	t.fails = slices.DeleteFunc(t.fails, func(f time.Time) bool { return now.Sub(f) >= loginWindow })
}

// begin takes one of key's max attempts. It waits while the attempts left are
// all in use and returns false once max have failed. end must always be called
// (it does nothing after a refusal); failed keeps the attempt counted.
func (t *loginThrottle) begin(ctx context.Context, key string, max int) (end func(failed bool), ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if now.Sub(t.sweep) > time.Minute {
		t.sweep = now
		for k, v := range t.keys {
			if v.trim(now); len(v.fails) == 0 && v.running == 0 {
				delete(t.keys, k)
			}
		}
	}
	for {
		e := t.keys[key]
		if e == nil {
			e = &throttled{ended: make(chan struct{})}
			t.keys[key] = e
		}
		e.trim(time.Now())
		if len(e.fails) >= max {
			return func(bool) {}, false
		}
		if len(e.fails)+e.running < max {
			e.running++
			return func(failed bool) {
				t.mu.Lock()
				defer t.mu.Unlock()
				e.running--
				if failed {
					e.fails = append(e.fails, time.Now())
				}
				close(e.ended)
				e.ended = make(chan struct{})
			}, true
		}
		ended := e.ended
		t.mu.Unlock()
		select {
		case <-ended:
		case <-ctx.Done():
		}
		t.mu.Lock()
		if ctx.Err() != nil {
			return func(bool) {}, false
		}
	}
}

var proxyWarning sync.Once

// warnUntrustedProxy logs once that sign-ins arrive through a proxy that is
// not trusted: everyone then shares the proxy's address, and one person's
// wrong passwords lock out all password sign-ins.
func (s *Server) warnUntrustedProxy(r *http.Request) {
	if r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Real-IP") == "" {
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || s.ip(r) != host { // a trusted proxy: the header was used
		return
	}
	proxyWarning.Do(func() {
		slog.Warn("sign-in through a proxy that is not in RST_FABRIC_TRUSTED_PROXIES: all users share its address for sign-in limits and IP allowlists", "proxy", host)
	})
}
