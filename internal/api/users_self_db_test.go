// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/mfa"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// An admin cannot reset their own password or 2FA through the user admin
// endpoint: that would skip the current-password / TOTP proof required by
// the personal endpoints. Other users' resets still work.
func TestUpdateUserSelfResetDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	hash, _ := bcrypt.GenerateFromPassword([]byte("old-password"), bcrypt.MinCost)
	admin := &store.User{ID: "usr_admin", Username: "admin", PasswordHash: string(hash), Role: "admin"}
	other := &store.User{ID: "usr_other", Username: "other", PasswordHash: string(hash), Role: "viewer"}
	for _, u := range []*store.User{admin, other} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		if err := st.SetMFA(ctx, u.ID, mfa.NewSecret(), true); err != nil {
			t.Fatal(err)
		}
	}
	patch := func(id, body string) *httptest.ResponseRecorder {
		cur, _ := st.GetUser(ctx, admin.ID)
		r := httptest.NewRequest(http.MethodPatch, "/api/users/"+id, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		s.updateUser(w, r.WithContext(context.WithValue(r.Context(), userKey, cur)))
		return w
	}

	for _, body := range []string{`{"password":"a-new-password"}`, `{"mfa_reset":true}`} {
		if w := patch(admin.ID, body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "个人设置") {
			t.Fatalf("self %s: %d %s", body, w.Code, w.Body)
		}
	}
	got, _ := st.GetUser(ctx, admin.ID)
	if got.PasswordHash != admin.PasswordHash || !got.MFAEnabled {
		t.Fatal("own password or 2FA changed")
	}

	if w := patch(other.ID, `{"password":"a-new-password","mfa_reset":true}`); w.Code != http.StatusOK {
		t.Fatalf("reset other user: %d %s", w.Code, w.Body)
	}
	got, _ = st.GetUser(ctx, other.ID)
	if got.PasswordHash == other.PasswordHash || got.MFAEnabled {
		t.Fatal("other user's password or 2FA not reset")
	}
}
