// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package sso

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type mockIdP struct {
	srv      *httptest.Server
	key      *rsa.PrivateKey
	aud      string
	nonce    string
	verifier string
	tamper   bool
}

func newMockIdP(t *testing.T) *mockIdP {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	m := &mockIdP{key: k, aud: "fabric"}
	mux := http.NewServeMux()
	m.srv = httptest.NewServer(mux)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": m.srv.URL, "authorization_endpoint": m.srv.URL + "/auth",
			"token_endpoint": m.srv.URL + "/token", "jwks_uri": m.srv.URL + "/jwks"})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes())}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("code_verifier") != m.verifier || r.Form.Get("code") != "the-code" {
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": m.sign(t, map[string]any{"iss": m.srv.URL, "aud": m.aud,
			"sub": "u-1", "preferred_username": "zhang.san", "email": "zs@acme.cn", "groups": []string{"ai-admins"},
			"nonce": m.nonce, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()})})
	})
	return m
}

func (m *mockIdP) sign(t *testing.T, claims map[string]any) string {
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	c, _ := json.Marshal(claims)
	in := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	d := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, m.key, crypto.SHA256, d[:])
	if err != nil {
		t.Fatal(err)
	}
	if m.tamper {
		sig[0] ^= 0xff
	}
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// begin starts a login and captures what the IdP would see.
func (m *mockIdP) begin(t *testing.T, p *Provider) string {
	u, cookie, err := p.AuthURL(context.Background(), "https://fabric.local/api/auth/sso/callback")
	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.Parse(u)
	if q.Query().Get("code_challenge_method") != "S256" || !strings.Contains(q.Query().Get("scope"), "openid") {
		t.Fatalf("auth url = %s", u)
	}
	m.nonce = q.Query().Get("nonce")
	login, err := p.pending.Finish(cookie, q.Query().Get("state"))
	if err != nil {
		t.Fatal(err)
	}
	m.verifier = login.Verifier
	return cookie
}

func TestOIDCFlow(t *testing.T) {
	m := newMockIdP(t)
	defer m.srv.Close()
	p := NewProvider(Config{Enabled: true, Issuer: m.srv.URL, ClientID: "fabric", AdminGroups: []string{"ai-admins"}})

	state := m.begin(t, p)
	id, err := exchange(p, state)
	if err != nil {
		t.Fatal(err)
	}
	if id.Username != "zhang.san" || id.Email != "zs@acme.cn" || p.Role(id) != "admin" {
		t.Fatalf("identity = %+v role=%s", id, p.Role(id))
	}
	if _, err := p.Exchange(context.Background(), state, "another-state", "the-code"); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("state of another login: %v", err)
	}
	// A cookie sealed by someone else, or for another state, is refused.
	forged, cookie := NewPendingLogins().Start("https://fabric.local/api/auth/sso/callback")
	if _, err := p.Exchange(context.Background(), cookie, forged.State, "the-code"); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("foreign cookie: %v", err)
	}
	// Starting any number of logins keeps nobody out.
	for range 20000 {
		p.pending.Start("https://fabric.local/")
	}

	m.tamper = true
	if _, err := exchange(p, m.begin(t, p)); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("tampered token: %v", err)
	}
	m.tamper = false

	m.aud = "someone-else"
	if _, err := exchange(p, m.begin(t, p)); err == nil || !strings.Contains(err.Error(), "audience") {
		t.Fatalf("wrong audience: %v", err)
	}
	m.aud = "fabric"

	state = m.begin(t, p)
	m.nonce = "forged"
	if _, err := exchange(p, state); err == nil || !strings.Contains(err.Error(), "nonce") {
		t.Fatalf("nonce mismatch: %v", err)
	}

	viewer := NewProvider(Config{Issuer: m.srv.URL, ClientID: "fabric"})
	if viewer.Role(&Identity{Groups: []string{"staff"}}) != "viewer" {
		t.Fatal("default role should be viewer")
	}
}

// exchange finishes the login bound to cookie.
func exchange(p *Provider, cookie string) (*Identity, error) {
	state, _, _ := strings.Cut(cookie, ".")
	return p.Exchange(context.Background(), cookie, state, "the-code")
}
