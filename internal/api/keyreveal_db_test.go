// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/keyvault"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// TestKeyRevealDB runs against a real, disposable PostgreSQL database:
// RST_FABRIC_TEST_DATABASE_URL=postgres://... go test ./internal/api -run KeyRevealDB
func TestKeyRevealDB(t *testing.T) {
	url := os.Getenv("RST_FABRIC_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RST_FABRIC_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, _ = st.DB.Exec(ctx, `DELETE FROM api_keys; DELETE FROM sessions; DELETE FROM users; DELETE FROM settings`)

	hash, _ := bcrypt.GenerateFromPassword([]byte("admin-pass"), bcrypt.MinCost)
	admin := &store.User{ID: "usr_admin", Username: "admin", PasswordHash: string(hash), Role: "admin", AuthSource: "local"}
	member := &store.User{ID: "usr_member", Username: "member", PasswordHash: string(hash), Role: "admin", AuthSource: "local"}
	for _, u := range []*store.User{admin, member} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	box, _ := keyvault.New(make([]byte, 32))
	s := &Server{Store: st, Secrets: box, logins: newLoginThrottle()}
	if err := s.LoadSettings(ctx); err != nil {
		t.Fatal(err)
	}

	name := "reveal-test"
	k, secret, kerr := s.newKey(ctx, scope{user: admin, all: true}, keyInput{Name: &name})
	if kerr != nil {
		t.Fatal(kerr.message)
	}
	if !k.Revealable {
		t.Fatal("new key not revealable")
	}
	enc, _ := st.KeySecretEnc(ctx, k.ID)
	if enc == "" || strings.Contains(enc, secret) {
		t.Fatalf("stored copy %q", enc)
	}

	reveal := func(u *store.User, session bool, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/keys/"+k.ID+"/reveal", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", k.ID)
		c := context.WithValue(r.Context(), userKey, u)
		if session {
			c = context.WithValue(c, sessionKey, "sess-"+u.ID)
		}
		w := httptest.NewRecorder()
		s.revealKey(w, r.WithContext(c))
		return w
	}

	w := reveal(admin, true, `{"password":"admin-pass"}`)
	var got struct{ Secret string }
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Secret != secret || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("reveal: %d %s", w.Code, w.Body)
	}
	// Another admin may view it; a member who did not create it may not.
	nonCreator := *member
	nonCreator.Role = "member"
	if w := reveal(&nonCreator, true, `{"password":"admin-pass"}`); w.Code != http.StatusNotFound {
		t.Fatalf("non-creator member: %d %s", w.Code, w.Body)
	}
	if w := reveal(admin, false, `{"password":"admin-pass"}`); w.Code != http.StatusForbidden {
		t.Fatalf("API token: %d", w.Code)
	}

	// Wrong passwords are audited and throttled.
	for i := 0; i < revealMaxFail; i++ {
		if w := reveal(member, true, `{"password":"nope"}`); w.Code != http.StatusBadRequest {
			t.Fatalf("wrong password %d: %d %s", i, w.Code, w.Body)
		}
	}
	if w := reveal(member, true, `{"password":"admin-pass"}`); w.Code != http.StatusTooManyRequests {
		t.Fatalf("after %d failures: %d", revealMaxFail, w.Code)
	}
	var fails int
	_ = st.DB.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE action='key.reveal_failed' AND target_id=$1`, k.ID).Scan(&fails)
	if fails != revealMaxFail {
		t.Fatalf("audited failures = %d", fails)
	}

	// SSO accounts without 2FA: only within 10 minutes of signing in.
	sso := &store.User{ID: "usr_admin", Role: "admin", AuthSource: "oidc"}
	if err := st.CreateSession(ctx, "sess-usr_admin", admin.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if w := reveal(sso, true, `{}`); w.Code != http.StatusOK {
		t.Fatalf("fresh SSO session: %d %s", w.Code, w.Body)
	}
	_, _ = st.DB.Exec(ctx, `UPDATE sessions SET created_at = now() - interval '11 minutes'`)
	if w := reveal(sso, true, `{}`); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "reauth_required") {
		t.Fatalf("stale SSO session: %d %s", w.Code, w.Body)
	}

	// A ciphertext made with another encryption key is reported, not returned.
	other, _ := keyvault.New(append(make([]byte, 31), 9))
	s.Secrets = other
	if w := reveal(admin, true, `{"password":"admin-pass"}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "undecryptable") {
		t.Fatalf("other key: %d %s", w.Code, w.Body)
	}
	s.Secrets = box

	// Turning viewing off clears the stored copies; new keys keep none.
	r := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"key_reveal_enabled":false}`))
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	s.putSettings(w, r.WithContext(context.WithValue(r.Context(), userKey, admin)))
	if w.Code != http.StatusOK {
		t.Fatalf("settings: %d %s", w.Code, w.Body)
	}
	if enc, _ := st.KeySecretEnc(ctx, k.ID); enc != "" {
		t.Fatal("copy kept after turning off")
	}
	name2 := "reveal-test-2"
	k2, _, kerr := s.newKey(ctx, scope{user: admin, all: true}, keyInput{Name: &name2})
	if kerr != nil || k2.Revealable {
		t.Fatalf("key created while off: %+v %v", k2, kerr)
	}
}
