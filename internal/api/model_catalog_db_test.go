// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/modelcatalog"
	"github.com/reallysec/rst-ai-fabric/internal/release"
)

// A newer signed catalog replaces the built-in one, an older one does not,
// and the administrators' own models come on top of either.
func TestModelCatalogDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	clean := func() { _, _ = st.DB.Exec(ctx, `DELETE FROM settings WHERE key LIKE 'model_catalog%'`) }
	clean()
	t.Cleanup(clean)

	pub, privPEM, _ := release.GenerateKey()
	priv, err := release.ParsePrivateKey(privPEM)
	if err != nil {
		t.Fatal(err)
	}
	v, err := release.NewVerifier(pub)
	if err != nil {
		t.Fatal(err)
	}
	const model = `{"id":"new/model","served_model_name":"new","kind":"chat","dtype":"BF16","weight_gb":1,"native_context":8192,"kv_layers":0,"tp":[1]}`
	published := `{"revision":20200101,"models":[` + model + `]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".sig") {
			sig, _ := release.Sign(priv, release.PurposeCatalog, strings.NewReader(published))
			_, _ = w.Write(sig)
			return
		}
		_, _ = w.Write([]byte(published))
	}))
	defer srv.Close()

	call := func(h http.HandlerFunc, want int, body string) (c modelCatalogResponse) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body)
		}
		_ = json.Unmarshal(w.Body.Bytes(), &c)
		return c
	}
	builtin := modelcatalog.Builtin()
	if c := call(s.getModelCatalog, 200, ""); c.Revision != builtin.Revision || len(c.Models) != len(builtin.Models) || c.Online {
		t.Fatalf("offline: %+v", c)
	}
	call(s.refreshModelCatalog, 409, "")

	s.Updates = &release.Checker{URL: srv.URL + "/latest.json", Current: "1.0.0", Client: srv.Client(), Verifier: v}
	if c := call(s.refreshModelCatalog, 200, ""); c.Revision != builtin.Revision {
		t.Fatalf("an older catalog was used: %+v", c)
	}
	published = strings.Replace(published, "20200101", "29991231", 1)
	if c := call(s.refreshModelCatalog, 200, ""); c.Revision != 29991231 || len(c.Models) != 1 {
		t.Fatalf("the newer catalog was not used: %+v", c)
	}
	s.Updates.URL = srv.URL + "/nowhere\x7f"
	call(s.refreshModelCatalog, 502, "")

	// Uploading the vendor's entry unchanged keeps nothing of it.
	own := strings.Replace(model, "new/model", "/models/own", 1)
	if c := call(s.putCustomCatalog, 200, `{"models":[`+model+`,`+own+`]}`); c.Custom != 1 || len(c.Models) != 2 || c.Models[1].ID != "/models/own" {
		t.Fatalf("custom: %+v", c)
	}
	call(s.putCustomCatalog, 400, `{"models":[{"id":"x"}]}`)
	call(s.putCustomCatalog, 400, `{"models":[]}`)
	if c := call(s.deleteCustomCatalog, 200, ""); c.Custom != 0 || len(c.Models) != 1 {
		t.Fatalf("cleared: %+v", c)
	}
}
