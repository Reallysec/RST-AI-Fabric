// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/keyvault"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// A regenerated key authenticates only with its new secret, keeps its ID
// and settings, and can be viewed again as the new secret. Only its creator
// or an admin may regenerate it.
// RST_FABRIC_TEST_DATABASE_URL=postgres://... go test ./internal/api -run KeyRegenerateDB
func TestKeyRegenerateDB(t *testing.T) {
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

	admin := &store.User{ID: "usr_admin", Username: "admin", Role: "admin", AuthSource: "local"}
	creator := &store.User{ID: "usr_creator", Username: "creator", Role: "member", AuthSource: "local"}
	other := &store.User{ID: "usr_other", Username: "other", Role: "member", AuthSource: "local"}
	for _, u := range []*store.User{admin, creator, other} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	// other owns the project: it manages every key there, but a working
	// secret for a key it did not create is not its to take.
	for u, role := range map[string]string{creator.ID: "member", other.ID: "owner"} {
		if err := st.PutMember(ctx, store.DefaultProjectID, u, role); err != nil {
			t.Fatal(err)
		}
	}
	box, _ := keyvault.New(make([]byte, 32))
	cat := gateway.NewCatalog(st)
	s := &Server{Store: st, Secrets: box, Catalog: cat, logins: newLoginThrottle()}
	if err := s.LoadSettings(ctx); err != nil {
		t.Fatal(err)
	}
	name, rpm := "regen-test", 7
	project := store.DefaultProjectID
	k, oldSecret, kerr := s.newKey(ctx, scope{user: creator, all: true}, keyInput{Name: &name, ProjectID: &project, RPMLimit: &rpm})
	if kerr != nil {
		t.Fatal(kerr.message)
	}
	if ck, err := cat.KeyByHash(ctx, gateway.HashKey(oldSecret)); err != nil || ck == nil { // cached now
		t.Fatal(err)
	}

	regen := func(u *store.User) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/keys/"+k.ID+"/regenerate", nil)
		r.SetPathValue("id", k.ID)
		w := httptest.NewRecorder()
		s.regenerateKey(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
		return w
	}

	if w := regen(other); w.Code != http.StatusForbidden {
		t.Fatalf("project owner, not the creator: %d %s", w.Code, w.Body)
	}
	for _, u := range []*store.User{creator, admin} {
		w := regen(u)
		var got struct {
			Key    store.APIKey `json:"key"`
			Secret string       `json:"secret"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != http.StatusOK || got.Secret == "" || got.Secret == oldSecret || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %s", u.Username, w.Code, w.Body)
		}
		if got.Key.ID != k.ID || got.Key.Prefix != got.Secret[:11] || got.Key.RPMLimit != 7 || got.Key.CreatedBy != creator.ID {
			t.Errorf("%s: key = %+v", u.Username, got.Key)
		}
		if stale, err := cat.KeyByHash(ctx, gateway.HashKey(oldSecret)); err != nil || stale != nil { // unknown: nil, nil
			t.Errorf("%s: the old secret still authenticates", u.Username)
		}
		if nk, err := cat.KeyByHash(ctx, gateway.HashKey(got.Secret)); err != nil || nk == nil || nk.ID != k.ID {
			t.Errorf("%s: new secret: %v", u.Username, err)
		}
		enc, _ := st.KeySecretEnc(ctx, k.ID)
		if open, err := box.Open(enc, k.ID); err != nil || open != got.Secret {
			t.Errorf("%s: stored copy is not the new secret", u.Username)
		}
		oldSecret = got.Secret
	}
}
