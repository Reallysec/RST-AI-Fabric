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

	"github.com/reallysec/rst-ai-fabric/internal/edition"
	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestModelInputCache(t *testing.T) {
	base := func() *store.Model {
		return &store.Model{Name: "a", Aliases: []string{}, FallbackModels: []string{},
			Upstreams: []store.Upstream{{ID: "u", URL: "http://h:8000/v1", UpstreamModel: "a", Weight: 1, Enabled: true}}}
	}
	input := func(body string) *modelInput {
		in := &modelInput{}
		if err := json.Unmarshal([]byte(body), in); err != nil {
			t.Fatal(err)
		}
		return in
	}
	// A new model has the cache off, with usable values for when it is turned on.
	m := base()
	if msg := input(`{}`).apply(m); msg != "" || m.CacheMode != "" || m.CacheTTL != gateway.DefaultCacheTTL {
		t.Fatalf("defaults: %q %+v", msg, m)
	}
	if msg := input(`{"cache_mode":"reworded","cache_ttl":600}`).apply(m); msg != "" ||
		m.CacheMode != "reworded" || m.CacheTTL != 600 {
		t.Fatalf("reworded: %q %+v", msg, m)
	}
	// Fields that are not sent stay.
	if msg := input(`{"cache_mode":"exact"}`).apply(m); msg != "" || m.CacheMode != "exact" || m.CacheTTL != 600 {
		t.Fatalf("exact: %q %+v", msg, m)
	}
	for _, body := range []string{`{"cache_mode":"fuzzy"}`, `{"cache_ttl":59}`, `{"cache_ttl":604801}`} {
		if msg := input(body).apply(base()); msg == "" {
			t.Errorf("%s accepted", body)
		}
	}
}

// Through the real handlers and gateway: the settings are stored, a repeated
// request is answered from the cache, and clearing or editing the model
// brings the upstream back.
func TestModelCacheDB(t *testing.T) {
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
	if _, err := st.DB.Exec(ctx, `DELETE FROM models WHERE name = 'cache-test'; DELETE FROM api_keys WHERE id = 'key_cache'`); err != nil {
		t.Fatal(err)
	}
	calls := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`))
	}))
	defer up.Close()

	g := gateway.New(gateway.NewCatalog(st), gateway.NewRecorder(st), st, time.Second, nil)
	s := &Server{Store: st, Catalog: g.Catalog, Gateway: g, License: edition.Community{}}
	admin := &store.User{ID: "usr_admin", Username: "admin", Role: "admin"}
	call := func(h http.HandlerFunc, method, id, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		h(w, r.WithContext(context.WithValue(ctx, userKey, admin)))
		return w
	}
	model := func(name, extra string) string {
		return `{"name":"` + name + `","upstreams":[{"url":"` + up.URL + `/v1","upstream_model":"x"}]` + extra + `}`
	}
	w := call(s.createModel, "POST", "", model("cache-test", `,"cache_mode":"exact","cache_ttl":120`))
	var created struct{ Model store.Model }
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || w.Code != 201 || created.Model.CacheMode != "exact" || created.Model.CacheTTL != 120 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	id := created.Model.ID

	if _, err := st.DB.Exec(ctx, `INSERT INTO api_keys (id, name, key_hash, prefix, created_by, project_id) VALUES ('key_cache', 'c', $1, 'sk', 'admin', 'prj_default')`,
		gateway.HashKey("cache-secret")); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	g.Register(mux)
	ask := func(want string) {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"cache-test","messages":[{"role":"user","content":"hi"}]}`))
		r.Header.Set("Authorization", "Bearer cache-secret")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("X-Fabric-Cache") != want {
			t.Fatalf("%d cache %q, want %q: %s", w.Code, w.Header().Get("X-Fabric-Cache"), want, w.Body)
		}
	}
	ask("miss")
	ask("hit")
	if w := call(s.clearModelCache, "DELETE", id, ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"cleared":1}` {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
	ask("miss")
	if w := call(s.updateModel, "PATCH", id, `{"cache_ttl":300}`); w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	ask("miss")
	ask("hit")
	if calls != 3 {
		t.Errorf("%d upstream calls, want 3", calls)
	}
	if w := call(s.clearModelCache, "DELETE", "mdl_none", ""); w.Code != 404 {
		t.Errorf("unknown model: %d", w.Code)
	}
	if _, err := st.DB.Exec(ctx, `DELETE FROM models WHERE name = 'cache-test'; DELETE FROM api_keys WHERE id = 'key_cache'`); err != nil {
		t.Fatal(err)
	}
}
