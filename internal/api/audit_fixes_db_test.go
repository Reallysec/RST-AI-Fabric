// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/mfa"
	"github.com/reallysec/rst-ai-fabric/internal/sso"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// auditDB opens the disposable test database with an empty users table:
// RST_FABRIC_TEST_DATABASE_URL=postgres://... go test ./internal/api -run DB
func auditDB(t *testing.T) (*store.Store, *Server) {
	t.Helper()
	url := os.Getenv("RST_FABRIC_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RST_FABRIC_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, _ = st.DB.Exec(ctx, `DELETE FROM api_keys; DELETE FROM sessions; DELETE FROM users; DELETE FROM settings`)
	s := &Server{Store: st, logins: newLoginThrottle(), challenges: newMFAChallenges(), totp: mfa.NewVerifier()}
	if err := s.LoadSettings(ctx); err != nil {
		t.Fatal(err)
	}
	return st, s
}

// OIDC links are issuer-qualified; a legacy bare-sub link is accepted once
// and upgraded, and other sources' subjects never match.
func TestOIDCSubjectQualifiedDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	legacy := &store.User{ID: "usr_legacy", Username: "alice", Role: "viewer"}
	if err := st.CreateSSOUser(ctx, legacy, "oidc", "sub-1"); err != nil {
		t.Fatal(err)
	}
	feishu := &store.User{ID: "usr_feishu", Username: "bob", Role: "viewer"}
	if err := st.CreateSSOUser(ctx, feishu, "feishu", "sub-2"); err != nil {
		t.Fatal(err)
	}
	idp := &sso.Identity{Issuer: "https://idp.corp", Subject: "sub-1"}

	u, err := s.oidcUser(ctx, idp)
	if err != nil || u.ID != legacy.ID {
		t.Fatalf("legacy login: %v %v", u, err)
	}
	got, _ := st.GetUser(ctx, legacy.ID)
	if got.SSOSubject == nil || *got.SSOSubject != "https://idp.corp|sub-1" {
		t.Fatalf("subject not upgraded: %v", got.SSOSubject)
	}
	if u, err := s.oidcUser(ctx, idp); err != nil || u.ID != legacy.ID {
		t.Fatalf("qualified login: %v %v", u, err)
	}
	// Same sub from another issuer is a different person.
	if _, err := s.oidcUser(ctx, &sso.Identity{Issuer: "https://other.example", Subject: "sub-1"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("other issuer matched: %v", err)
	}
	// A Feishu account's subject is not an OIDC link.
	if _, err := s.oidcUser(ctx, &sso.Identity{Issuer: "https://idp.corp", Subject: "sub-2"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("feishu subject matched: %v", err)
	}
}

// Accounts without a console password turn TOTP off with a current code.
func TestMFADisableExternalDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	u := &store.User{ID: "usr_sso", Username: "carol", Role: "viewer"}
	if err := st.CreateSSOUser(ctx, u, "oidc", "https://idp.corp|sub-3"); err != nil {
		t.Fatal(err)
	}
	secret := mfa.NewSecret()
	if err := st.SetMFA(ctx, u.ID, secret, true); err != nil {
		t.Fatal(err)
	}
	disable := func(body string) int {
		cur, _ := st.GetUser(ctx, u.ID)
		r := httptest.NewRequest(http.MethodPost, "/api/auth/mfa/disable", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.mfaDisable(w, r.WithContext(context.WithValue(r.Context(), userKey, cur)))
		return w.Code
	}
	if c := disable(`{"password":"!"}`); c != http.StatusBadRequest {
		t.Fatalf("placeholder password accepted: %d", c)
	}
	if c := disable(`{"code":"000000"}`); c != http.StatusBadRequest {
		t.Fatalf("wrong code accepted: %d", c)
	}
	code, _ := mfa.Code(secret, time.Now())
	if c := disable(`{"code":"` + code + `"}`); c != http.StatusNoContent {
		t.Fatalf("valid code rejected: %d", c)
	}
	if got, _ := st.GetUser(ctx, u.ID); got.MFAEnabled {
		t.Fatal("TOTP still on")
	}
}

// The generated bootstrap password must be changed before anything else.
func TestBootstrapPasswordChangeDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	if err := EnsureAdmin(ctx, st, ""); err != nil {
		t.Fatal(err)
	}
	admin, err := st.UserByUsername(ctx, "admin")
	if err != nil || !admin.MustChangePassword {
		t.Fatalf("generated admin not flagged: %v %v", admin, err)
	}
	known, _ := bcrypt.GenerateFromPassword([]byte("bootstrap-pw"), bcrypt.MinCost)
	hash := string(known)
	if err := st.UpdateUser(ctx, admin.ID, store.UserChange{PasswordHash: &hash}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession(ctx, gateway.HashKey("sess-token"), admin.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, h http.HandlerFunc) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "sess-token"})
		w := httptest.NewRecorder()
		s.user(h)(w, r)
		return w
	}
	ok := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }
	if w := call(http.MethodPost, "/api/keys", `{}`, ok); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "password_change_required") {
		t.Fatalf("write allowed before password change: %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodGet, "/api/auth/me", "", s.me); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"must_change_password":true`) {
		t.Fatalf("me: %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodPost, "/api/auth/password", `{"old_password":"bootstrap-pw","new_password":"a-new-password"}`, s.changePassword); w.Code != http.StatusNoContent {
		t.Fatalf("change password: %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodPost, "/api/keys", `{}`, ok); w.Code != http.StatusNoContent {
		t.Fatalf("still blocked after change: %d %s", w.Code, w.Body)
	}

	// A password supplied through RST_FABRIC_ADMIN_PASSWORD is not flagged.
	_, _ = st.DB.Exec(ctx, `DELETE FROM sessions; DELETE FROM users`)
	if err := EnsureAdmin(ctx, st, "supplied-password"); err != nil {
		t.Fatal(err)
	}
	if admin, _ := st.UserByUsername(ctx, "admin"); admin.MustChangePassword {
		t.Fatal("supplied admin password flagged")
	}
}
