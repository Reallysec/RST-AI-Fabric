// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/reallysec/rst-ai-fabric/internal/sso"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	settingSSO     = "sso_oidc"
	ssoStateCookie = "fabric_sso_state"
)

type ssoState struct {
	provider atomic.Pointer[sso.Provider]
}

// LoadSSO reads the OIDC configuration at startup.
func (s *Server) LoadSSO(ctx context.Context) error {
	var c sso.Config
	if err := s.Store.GetSetting(ctx, settingSSO, &c); err != nil {
		return err
	}
	s.sso.provider.Store(sso.NewProvider(c))
	return nil
}

func (s *Server) ssoConfig() sso.Config {
	if p := s.sso.provider.Load(); p != nil {
		return p.Config()
	}
	return sso.Config{}
}

func (s *Server) ssoInfo(w http.ResponseWriter, r *http.Request) {
	c := s.ssoConfig()
	name := c.DisplayName
	if name == "" {
		name = localize(w, "企业账号登录")
	}
	feishu, fname := false, ""
	if s.FeishuButton != nil {
		feishu, fname = s.FeishuButton()
	}
	if fname == "" {
		fname = localize(w, "飞书登录")
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": c.Enabled && c.Issuer != "" && c.ClientID != "", "display_name": name,
		"feishu":    map[string]any{"enabled": feishu, "display_name": fname},
		"first_run": s.Store.FirstRun(r.Context())})
}

func (s *Server) getSSO(w http.ResponseWriter, r *http.Request) {
	c := s.ssoConfig()
	if c.ClientSecret != "" {
		c.ClientSecret = maskedSecret
	}
	if c.Scopes == nil {
		c.Scopes = []string{}
	}
	if c.AdminGroups == nil {
		c.AdminGroups = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": c, "redirect_uri": s.ssoRedirectURI(r)})
}

func (s *Server) putSSO(w http.ResponseWriter, r *http.Request) {
	var in sso.Config
	if !decode(w, r, &in) {
		return
	}
	old := s.ssoConfig()
	in.Issuer = strings.TrimRight(strings.TrimSpace(in.Issuer), "/")
	if in.ClientSecret == maskedSecret {
		if !keepSecretFor(old.ClientSecret, old.Issuer, in.Issuer) {
			writeError(w, http.StatusBadRequest, "secret_required", "Issuer 已更改，请重新输入 Client Secret")
			return
		}
		in.ClientSecret = old.ClientSecret
	}
	in.ClientID = strings.TrimSpace(in.ClientID)
	if in.DefaultRole == "" {
		in.DefaultRole = "viewer"
	}
	if in.Enabled {
		u, err := url.Parse(in.Issuer)
		switch {
		case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "":
			writeError(w, http.StatusBadRequest, "invalid", "Issuer 必须是 http(s) URL")
			return
		case in.ClientID == "":
			writeError(w, http.StatusBadRequest, "invalid", "请填写 Client ID")
			return
		case !validDefaultRole(in.DefaultRole):
			writeError(w, http.StatusBadRequest, "invalid", "默认角色只能是 admin、viewer 或 member")
			return
		}
		// Fail early if discovery doesn't work.
		if _, _, err := sso.NewProvider(in).AuthURL(r.Context(), s.ssoRedirectURI(r)); err != nil {
			writeError(w, http.StatusBadRequest, "sso_discovery_failed", "无法连接身份提供方："+err.Error())
			return
		}
	}
	if err := s.Store.PutSetting(r.Context(), settingSSO, in); err != nil {
		internalError(w, err)
		return
	}
	s.sso.provider.Store(sso.NewProvider(in))
	s.audit(r, "sso.update", "settings", settingSSO, map[string]any{"enabled": in.Enabled, "issuer": in.Issuer, "client_id": in.ClientID})
	s.getSSO(w, r)
}

// ssoRedirectURI is the callback URL registered at the identity provider.
func (s *Server) ssoRedirectURI(r *http.Request) string {
	if u := s.ssoConfig().RedirectURL; u != "" {
		return u
	}
	scheme := "http"
	if r.TLS != nil || (s.ip(r) != stripPort(r.RemoteAddr) && r.Header.Get("X-Forwarded-Proto") == "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/api/auth/sso/callback"
}

func stripPort(addr string) string {
	if i := strings.LastIndex(addr, ":"); i > 0 {
		return strings.Trim(addr[:i], "[]")
	}
	return addr
}

func ssoFail(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/login?sso_error="+url.QueryEscape(localize(w, msg)), http.StatusFound)
}

func (s *Server) ssoStart(w http.ResponseWriter, r *http.Request) {
	p := s.sso.provider.Load()
	if p == nil || !p.Config().Enabled {
		ssoFail(w, r, "未启用单点登录")
		return
	}
	u, login, err := p.AuthURL(r.Context(), s.ssoRedirectURI(r))
	if err != nil {
		slog.Error("sso start", "err", err)
		ssoFail(w, r, "无法连接身份提供方")
		return
	}
	// Bind the login to this browser so a forged callback can't log the victim
	// into an attacker's account (login CSRF).
	http.SetCookie(w, &http.Cookie{Name: ssoStateCookie, Value: login, Path: "/api/auth/sso", MaxAge: 600,
		HttpOnly: true, Secure: s.CookieSecure, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, u, http.StatusFound)
}

var unsafeUsername = regexp.MustCompile(`[^A-Za-z0-9._@-]`)

// SafeUsername turns the name an identity source gave into a username.
func SafeUsername(name string) string {
	name = unsafeUsername.ReplaceAllString(name, "_")
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

func (s *Server) ssoCallback(w http.ResponseWriter, r *http.Request) {
	p := s.sso.provider.Load()
	if p == nil || !p.Config().Enabled {
		ssoFail(w, r, "未启用单点登录")
		return
	}
	state := r.URL.Query().Get("state")
	c, cerr := r.Cookie(ssoStateCookie)
	http.SetCookie(w, &http.Cookie{Name: ssoStateCookie, Value: "", Path: "/api/auth/sso", MaxAge: -1, HttpOnly: true, Secure: s.CookieSecure})
	if cerr != nil || state == "" || !strings.HasPrefix(c.Value, state+".") { // checked in full by Exchange
		ssoFail(w, r, "登录会话无效，请从登录页重新发起单点登录")
		return
	}
	// Provider error text is never echoed onto the login page; it goes to the log.
	if e := r.URL.Query().Get("error"); e != "" {
		slog.Warn("sso callback: provider error", "error", e, "description", r.URL.Query().Get("error_description"))
		ssoFail(w, r, "身份提供方拒绝登录")
		return
	}
	id, err := p.Exchange(r.Context(), c.Value, state, r.URL.Query().Get("code"))
	if errors.Is(err, sso.ErrNoLogin) {
		ssoFail(w, r, "登录会话无效，请从登录页重新发起单点登录")
		return
	}
	if err != nil {
		slog.Warn("sso callback", "err", err)
		s.audit(r, "auth.login_failed", "user", "", map[string]string{"via": "sso", "error": err.Error()})
		ssoFail(w, r, "单点登录失败，请联系管理员查看审计日志")
		return
	}
	cfg := p.Config()
	role := p.Role(id)
	subject := oidcSubject(id)
	u, err := s.oidcUser(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		username := SafeUsername(id.Username)
		existing, lerr := s.Store.UserByUsername(r.Context(), username)
		switch {
		case lerr == nil && existing.AuthSource == "oidc" && existing.SSOSubject == nil:
			u, err = existing, s.Store.LinkSSO(r.Context(), existing.ID, subject)
		case lerr == nil:
			// A local account with that name exists: never take it over silently.
			ssoFail(w, r, "已存在同名本地账号 "+username+"，请联系管理员处理")
			return
		case !cfg.AutoCreate:
			ssoFail(w, r, "账号 "+username+" 未开通，请联系管理员")
			return
		default:
			u = &store.User{ID: newID("usr_"), Username: username, Role: role}
			err = s.Store.CreateSSOUser(r.Context(), u, "oidc", subject)
			if err == nil {
				s.audit(r, "user.create", "user", u.ID, map[string]string{"username": username, "role": role, "via": "sso"})
			}
		}
	}
	if err != nil {
		internalError(w, err)
		return
	}
	if u.Disabled {
		ssoFail(w, r, "账号已被禁用，请联系管理员")
		return
	}
	// With group mapping, IdP groups decide admin vs non-admin on every login.
	// Roles set by hand among non-admins (viewer/member) are left alone.
	if len(cfg.AdminGroups) > 0 && (role == "admin") != (u.Role == "admin") {
		if u.Role == "admin" {
			if n, err := s.Store.CountActiveAdmins(r.Context(), u.ID); err != nil || n == 0 {
				role = "admin" // never demote the last admin
			}
		}
		if role != u.Role {
			_ = s.Store.SetRole(r.Context(), u.ID, role)
			u.Role = role
		}
	}
	s.finishRedirectLogin(w, r, u, "sso")
}

// finishRedirectLogin completes an SSO / Feishu sign-in. Accounts with console
// TOTP still need the second factor: the browser goes back to the login page
// with a challenge token, which the console's TOTP step posts to /mfa/verify.
func (s *Server) finishRedirectLogin(w http.ResponseWriter, r *http.Request, u *store.User, via string) {
	if u.MFAEnabled {
		http.Redirect(w, r, "/login?mfa_token="+url.QueryEscape(s.challenges.issue(u.ID)), http.StatusFound)
		return
	}
	if err := s.issueCookie(w, r, u, via); err != nil {
		internalError(w, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

// oidcSubject is the stored link for an OIDC identity: "sub" is only unique
// per issuer, so it is qualified with the issuer it came from.
func oidcSubject(id *sso.Identity) string {
	return id.Issuer + "|" + id.Subject
}

// oidcUser finds the account linked to id. Links made before subjects were
// issuer-qualified hold the bare sub: such an OIDC account is accepted once
// and rewritten to the qualified form, after which only that form matches.
func (s *Server) oidcUser(ctx context.Context, id *sso.Identity) (*store.User, error) {
	subject := oidcSubject(id)
	u, err := s.Store.UserBySSOSubject(ctx, subject)
	if !errors.Is(err, store.ErrNotFound) || id.Subject == "" {
		return u, err
	}
	legacy, lerr := s.Store.UserBySSOSubject(ctx, id.Subject)
	if lerr != nil && !errors.Is(lerr, store.ErrNotFound) {
		return nil, lerr
	}
	if lerr != nil || legacy.AuthSource != "oidc" {
		return u, err // Feishu / LDAP links share the column: never match those
	}
	if err := s.Store.LinkSSO(ctx, legacy.ID, subject); err != nil {
		return nil, err
	}
	legacy.SSOSubject = &subject
	return legacy, nil
}
