// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/sso"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// SSO / Feishu sign-ins of accounts with console TOTP go to the TOTP step
// instead of getting a session.
func TestFinishRedirectLoginRequiresTOTP(t *testing.T) {
	s := &Server{challenges: newMFAChallenges()}
	w := httptest.NewRecorder()
	s.finishRedirectLogin(w, httptest.NewRequest(http.MethodGet, "/api/auth/sso/callback", nil),
		&store.User{ID: "usr_totp", MFAEnabled: true}, "sso")
	loc, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusFound || loc.Path != "/login" {
		t.Fatalf("got %d %s", w.Code, w.Header().Get("Location"))
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("session cookie issued before the second factor")
	}
	if uid, ok := s.challenges.attempt(loc.Query().Get("mfa_token")); !ok || uid != "usr_totp" {
		t.Fatalf("challenge = %q %v", uid, ok)
	}
}

// The provider's error text never reaches the login page.
func TestSSOCallbackDoesNotReflectProviderError(t *testing.T) {
	s := &Server{}
	s.sso.provider.Store(sso.NewProvider(sso.Config{Enabled: true, Issuer: "https://idp.example", ClientID: "c"}))
	for _, withState := range []bool{false, true} {
		r := httptest.NewRequest(http.MethodGet, "/api/auth/sso/callback?state=st&error=%3Cb%3Ephish-me%3C%2Fb%3E", nil)
		if withState {
			r.AddCookie(&http.Cookie{Name: ssoStateCookie, Value: "st"})
		}
		w := httptest.NewRecorder()
		s.ssoCallback(w, r)
		loc := w.Header().Get("Location")
		if w.Code != http.StatusFound || strings.Contains(loc, "phish") || !strings.HasPrefix(loc, "/login?sso_error=") {
			t.Fatalf("state=%v: %d %s", withState, w.Code, loc)
		}
	}
}

func TestTightenOnlyIPAllowlist(t *testing.T) {
	old := &store.APIKey{IPAllowlist: []string{"10.0.0.0/8", "192.168.1.5"}}
	for _, c := range []struct {
		list []string
		ok   bool
	}{
		{[]string{"10.0.0.0/8", "192.168.1.5"}, true},
		{[]string{"192.168.1.5"}, true},
		{[]string{}, false},
		{nil, false},
		{[]string{"192.168.1.5", "0.0.0.0/0"}, false},
	} {
		k := &store.APIKey{IPAllowlist: c.list}
		if got := tightenOnly(old, k) == ""; got != c.ok {
			t.Errorf("%v: allowed = %v, want %v", c.list, got, c.ok)
		}
	}
	if msg := tightenOnly(&store.APIKey{}, &store.APIKey{IPAllowlist: []string{"1.2.3.4"}}); msg != "" {
		t.Errorf("adding a first allowlist: %s", msg)
	}
}

func TestKeepSecretFor(t *testing.T) {
	if !keepSecretFor("pw", "ldap://a", "ldap://a") || keepSecretFor("pw", "ldap://a", "ldap://evil") || !keepSecretFor("", "ldap://a", "ldap://b") {
		t.Fatal("keepSecretFor")
	}
}

func TestPutSSOMaskedSecretNewIssuer(t *testing.T) {
	s := &Server{}
	s.sso.provider.Store(sso.NewProvider(sso.Config{Issuer: "https://idp.corp", ClientID: "c", ClientSecret: "stored"}))
	body := `{"enabled":true,"issuer":"https://attacker.example","client_id":"c","client_secret":"****"}`
	r := httptest.NewRequest(http.MethodPut, "/api/sso", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.putSSO(w, r)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "secret_required") {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
}

func TestPasswordChangeBlocks(t *testing.T) {
	u := &store.User{MustChangePassword: true}
	for _, c := range []struct {
		method, path string
		blocked      bool
	}{
		{http.MethodGet, "/api/keys", false},
		{http.MethodPost, "/api/keys", true},
		{http.MethodPost, "/api/auth/mfa/setup", true},
		{http.MethodPost, "/api/auth/password", false},
	} {
		if got := passwordChangeBlocks(u, httptest.NewRequest(c.method, c.path, nil)); got != c.blocked {
			t.Errorf("%s %s: blocked = %v", c.method, c.path, got)
		}
	}
	if passwordChangeBlocks(&store.User{}, httptest.NewRequest(http.MethodPost, "/api/keys", nil)) {
		t.Error("user without the flag blocked")
	}
}
