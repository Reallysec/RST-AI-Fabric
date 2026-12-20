// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package sso implements OpenID Connect login (authorization code + PKCE)
// with ID-token verification against the provider's JWKS, using only the
// standard library. Works with Keycloak, Authing, Azure AD, Okta, etc.
package sso

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Config is the OIDC setting edited in the console.
type Config struct {
	Enabled       bool     `json:"enabled"`
	DisplayName   string   `json:"display_name"` // login button text, e.g. "企业账号登录"
	Issuer        string   `json:"issuer"`
	ClientID      string   `json:"client_id"`
	ClientSecret  string   `json:"client_secret"`
	Scopes        []string `json:"scopes"`         // default openid profile email
	UsernameClaim string   `json:"username_claim"` // default preferred_username, falls back to email, sub
	GroupsClaim   string   `json:"groups_claim"`   // default groups
	AdminGroups   []string `json:"admin_groups"`   // members become admin; others get DefaultRole
	DefaultRole   string   `json:"default_role"`   // "viewer" | "member" | "admin"; default viewer
	RedirectURL   string   `json:"redirect_url"`   // fixed callback URL; empty = derived from the request
	AutoCreate    bool     `json:"auto_create"`    // create unknown users on first login
}

type discovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

// Provider caches discovery and keys for one configuration.
type Provider struct {
	cfg  Config
	http *http.Client

	mu      sync.Mutex
	disc    *discovery
	keys    map[string]crypto.PublicKey
	keysAt  time.Time
	pending *PendingLogins
}

func NewProvider(cfg Config) *Provider {
	return &Provider{cfg: cfg, http: &http.Client{Timeout: 10 * time.Second}, pending: NewPendingLogins()}
}

func (p *Provider) Config() Config { return p.cfg }

func (p *Provider) getJSON(ctx context.Context, u string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d", u, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(dst)
}

func (p *Provider) discover(ctx context.Context) (*discovery, error) {
	p.mu.Lock()
	d := p.disc
	p.mu.Unlock()
	if d != nil {
		return d, nil
	}
	var nd discovery
	if err := p.getJSON(ctx, strings.TrimRight(p.cfg.Issuer, "/")+"/.well-known/openid-configuration", &nd); err != nil {
		return nil, fmt.Errorf("OIDC discovery: %w", err)
	}
	if strings.TrimRight(nd.Issuer, "/") != strings.TrimRight(p.cfg.Issuer, "/") {
		return nil, fmt.Errorf("issuer mismatch: discovery says %q", nd.Issuer)
	}
	p.mu.Lock()
	p.disc = &nd
	p.mu.Unlock()
	return &nd, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func random() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return b64(b)
}

// AuthURL starts a login; redirectURI is our callback URL. The returned cookie
// value binds it to the browser and must be presented back to Exchange.
func (p *Provider) AuthURL(ctx context.Context, redirectURI string) (string, string, error) {
	d, err := p.discover(ctx)
	if err != nil {
		return "", "", err
	}
	login, cookie := p.pending.Start(redirectURI)
	sum := sha256.Sum256([]byte(login.Verifier))
	scopes := p.cfg.Scopes
	if len(scopes) == 0 {
		scopes = []string{"openid", "profile", "email"}
	}
	if !slices.Contains(scopes, "openid") {
		scopes = append([]string{"openid"}, scopes...)
	}
	q := url.Values{"response_type": {"code"}, "client_id": {p.cfg.ClientID}, "redirect_uri": {redirectURI},
		"scope": {strings.Join(scopes, " ")}, "state": {login.State}, "nonce": {login.Nonce},
		"code_challenge": {b64(sum[:])}, "code_challenge_method": {"S256"}}
	sep := "?"
	if strings.Contains(d.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return d.AuthorizationEndpoint + sep + q.Encode(), cookie, nil
}

// Identity is the verified user from the ID token.
type Identity struct {
	Subject, Username, Email string
	// Issuer is the verified issuer; account links store "<issuer>|<sub>".
	Issuer string
	Groups []string
}

// Exchange completes the login cookie and state belong to: it redeems the code and
// verifies the ID token (signature, iss, aud, exp, nonce).
func (p *Provider) Exchange(ctx context.Context, cookie, state, code string) (*Identity, error) {
	login, err := p.pending.Finish(cookie, state)
	if err != nil {
		return nil, err
	}
	d, err := p.discover(ctx)
	if err != nil {
		return nil, err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {login.Redirect},
		"client_id": {p.cfg.ClientID}, "code_verifier": {login.Verifier}}
	if p.cfg.ClientSecret != "" {
		form.Set("client_secret", p.cfg.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("token endpoint: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token endpoint HTTP %d: %.200s", resp.StatusCode, body)
	}
	var tok struct {
		IDToken string `json:"id_token"`
	}
	if err := json.Unmarshal(body, &tok); err != nil || tok.IDToken == "" {
		return nil, errors.New("token response has no id_token")
	}
	claims, err := p.verify(ctx, tok.IDToken)
	if err != nil {
		return nil, err
	}
	if n, _ := claims["nonce"].(string); subtle.ConstantTimeCompare([]byte(n), []byte(login.Nonce)) != 1 {
		return nil, errors.New("id_token nonce mismatch")
	}
	return p.identity(claims), nil
}

func (p *Provider) identity(c map[string]any) *Identity {
	str := func(k string) string { s, _ := c[k].(string); return s }
	// verify checked iss against the configured issuer (up to a trailing slash).
	id := &Identity{Subject: str("sub"), Email: str("email"), Issuer: strings.TrimRight(p.cfg.Issuer, "/")}
	uc := p.cfg.UsernameClaim
	if uc == "" {
		uc = "preferred_username"
	}
	for _, k := range []string{uc, "preferred_username", "email", "sub"} {
		if v := str(k); v != "" {
			id.Username = v
			break
		}
	}
	gc := p.cfg.GroupsClaim
	if gc == "" {
		gc = "groups"
	}
	switch g := c[gc].(type) {
	case []any:
		for _, x := range g {
			if s, ok := x.(string); ok {
				id.Groups = append(id.Groups, s)
			}
		}
	case string:
		id.Groups = []string{g}
	}
	return id
}

// Role maps the identity's groups to a console role.
func (p *Provider) Role(id *Identity) string {
	for _, g := range id.Groups {
		if slices.Contains(p.cfg.AdminGroups, g) {
			return "admin"
		}
	}
	switch p.cfg.DefaultRole {
	case "admin", "member":
		return p.cfg.DefaultRole
	}
	return "viewer"
}

// verify checks the JWT signature against JWKS and the standard claims.
func (p *Provider) verify(ctx context.Context, jwt string) (map[string]any, error) {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return nil, errors.New("malformed id_token")
	}
	var hdr struct {
		Alg, Kid string
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(hb, &hdr) != nil {
		return nil, errors.New("malformed id_token header")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("malformed id_token signature")
	}
	key, err := p.key(ctx, hdr.Kid)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	switch hdr.Alg {
	case "RS256":
		rk, ok := key.(*rsa.PublicKey)
		if !ok || rsa.VerifyPKCS1v15(rk, crypto.SHA256, digest[:], sig) != nil {
			return nil, errors.New("id_token signature invalid")
		}
	case "ES256":
		ek, ok := key.(*ecdsa.PublicKey)
		if !ok || len(sig) != 64 || !ecdsa.Verify(ek, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			return nil, errors.New("id_token signature invalid")
		}
	default:
		return nil, fmt.Errorf("unsupported id_token alg %q", hdr.Alg)
	}
	pb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("malformed id_token payload")
	}
	var c map[string]any
	if err := json.Unmarshal(pb, &c); err != nil {
		return nil, errors.New("malformed id_token payload")
	}
	now := float64(time.Now().Unix())
	if iss, _ := c["iss"].(string); strings.TrimRight(iss, "/") != strings.TrimRight(p.cfg.Issuer, "/") {
		return nil, errors.New("id_token issuer mismatch")
	}
	audOK := false
	switch a := c["aud"].(type) {
	case string:
		audOK = a == p.cfg.ClientID
	case []any:
		for _, x := range a {
			if x == p.cfg.ClientID {
				audOK = true
			}
		}
	}
	if !audOK {
		return nil, errors.New("id_token audience mismatch")
	}
	if exp, _ := c["exp"].(float64); exp == 0 || now > exp+60 {
		return nil, errors.New("id_token expired")
	}
	if iat, _ := c["iat"].(float64); iat > now+300 {
		return nil, errors.New("id_token issued in the future")
	}
	return c, nil
}

type jwk struct {
	Kty, Kid, Use, Alg, N, E, Crv, X, Y string
}

func (p *Provider) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	p.mu.Lock()
	k, ok := p.keys[kid]
	fresh := time.Since(p.keysAt) < time.Hour
	p.mu.Unlock()
	if ok && fresh {
		return k, nil
	}
	d, err := p.discover(ctx)
	if err != nil {
		return nil, err
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := p.getJSON(ctx, d.JWKSURI, &set); err != nil {
		return nil, fmt.Errorf("JWKS: %w", err)
	}
	keys := map[string]crypto.PublicKey{}
	for _, j := range set.Keys {
		if j.Use != "" && j.Use != "sig" {
			continue
		}
		switch j.Kty {
		case "RSA":
			n, err1 := base64.RawURLEncoding.DecodeString(j.N)
			e, err2 := base64.RawURLEncoding.DecodeString(j.E)
			if err1 == nil && err2 == nil {
				keys[j.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
			}
		case "EC":
			x, err1 := base64.RawURLEncoding.DecodeString(j.X)
			y, err2 := base64.RawURLEncoding.DecodeString(j.Y)
			if err1 == nil && err2 == nil && j.Crv == "P-256" {
				keys[j.Kid] = &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
			}
		}
	}
	p.mu.Lock()
	p.keys, p.keysAt = keys, time.Now()
	p.mu.Unlock()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	if kid == "" && len(keys) == 1 {
		for _, k := range keys {
			return k, nil
		}
	}
	return nil, fmt.Errorf("no JWKS key for kid %q", kid)
}
