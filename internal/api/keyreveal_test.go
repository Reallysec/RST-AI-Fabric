// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/keyvault"
	"github.com/reallysec/rst-ai-fabric/internal/mfa"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func TestSealSecretFollowsSetting(t *testing.T) {
	s := &Server{}
	if s.sealSecret("key_1", "sk-rst-x") != "" {
		t.Fatal("sealed without an encryption key")
	}
	box, _ := keyvault.New(make([]byte, 32))
	s.Secrets = box
	enc := s.sealSecret("key_1", "sk-rst-x")
	if got, err := box.Open(enc, "key_1"); err != nil || got != "sk-rst-x" {
		t.Fatalf("sealed copy: %q %v", got, err)
	}
	s.settings.system.DisableKeyReveal = true
	if s.sealSecret("key_1", "sk-rst-x") != "" {
		t.Fatal("sealed while viewing is turned off")
	}
}

func TestConfirmIdentity(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("right-pass"), bcrypt.MinCost)
	s := &Server{totp: mfa.NewVerifier()}
	r := httptest.NewRequest(http.MethodPost, "/api/keys/key_1/reveal", nil)

	local := &store.User{ID: "u1", AuthSource: "local", PasswordHash: string(hash)}
	for pw, want := range map[string]string{"": "password_required", "wrong": "wrong_password", "right-pass": ""} {
		e := s.confirmIdentity(r, local, pw, "")
		if (e == nil) != (want == "") || (e != nil && e.code != want) {
			t.Errorf("local %q: %+v, want %q", pw, e, want)
		}
	}
	// A TOTP code does not stand in for the password of a local account.
	if e := s.confirmIdentity(r, local, "", "123456"); e == nil || e.code != "password_required" {
		t.Errorf("local with code only: %+v", e)
	}

	secret := mfa.NewSecret()
	sso := &store.User{ID: "u2", AuthSource: "oidc", MFAEnabled: true, MFASecret: secret}
	if e := s.confirmIdentity(r, sso, "", ""); e == nil || e.code != "code_required" {
		t.Errorf("sso without code: %+v", e)
	}
	if e := s.confirmIdentity(r, sso, "", "000000x"); e == nil || e.code != "invalid_code" {
		t.Errorf("sso wrong code: %+v", e)
	}
	code, _ := mfa.Code(secret, time.Now())
	if e := s.confirmIdentity(r, sso, "", code); e != nil {
		t.Errorf("sso right code: %+v", e)
	}
}

func TestRevealKeyNeedsSession(t *testing.T) {
	s := &Server{}
	r := httptest.NewRequest(http.MethodPost, "/api/keys/key_1/reveal", strings.NewReader(`{"password":"x"}`))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(context.WithValue(r.Context(), userKey, &store.User{ID: "u1", Role: "admin"}))
	w := httptest.NewRecorder()
	s.revealKey(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "session_required") {
		t.Fatalf("API token: %d %s", w.Code, w.Body)
	}
}
