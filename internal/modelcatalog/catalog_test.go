// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package modelcatalog

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/release"
)

const one = `{"revision": 2, "future": 1, "models": [{"id": "a/b", "served_model_name": "b", "kind": "chat", "dtype": "BF16",
	"weight_gb": 1, "native_context": 8192, "kv_layers": 2, "kv_heads": 2, "head_dim": 64, "tp": [1, 2]}]}`

func TestParse(t *testing.T) {
	if c := Builtin(); len(c.Models) < 10 || c.Revision < 20261211 {
		t.Fatalf("built-in catalog: revision %d, %d models", c.Revision, len(c.Models))
	}
	if _, err := Parse([]byte(one)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ old, new, field string }{
		{`"a/b"`, `"--flag"`, "id"},
		{`"weight_gb": 1`, `"weight_gb": 0`, "weight_gb"},
		{`"kv_heads": 2`, `"kv_heads": 0`, "kv_heads"},
		{`[1, 2]`, `[2, 1]`, "tp"},
		{`[1, 2]`, `[]`, "tp"},
	} {
		var fe *FieldError
		if _, err := Parse([]byte(strings.Replace(one, c.old, c.new, 1))); !errors.As(err, &fe) || fe.Field != c.field || fe.Index != 1 {
			t.Errorf("%s: err = %v", c.new, err)
		}
	}
	for _, bad := range []string{``, `[]`, `{"models": []}`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if len(Builtin().Engines) == 0 {
		t.Error("built-in catalog offers no engine versions")
	}
	withEngines := func(e string) string { return strings.Replace(one, `"models"`, `"engines": [`+e+`], "models"`, 1) }
	c, err := Parse([]byte(withEngines(`{"engine": "vllm", "vendor": "amd", "image": "vllm/vllm-openai-rocm:v0.35.0"}`)))
	if err != nil || len(c.Engines) != 1 || c.Engines[0].Vendor != "amd" {
		t.Fatalf("engines: %+v %v", c, err)
	}
	for _, bad := range []string{
		`{"engine": "vllm", "image": "--privileged"}`,
		`{"engine": "vllm", "image": "Vllm/Upper:1"}`,
		`{"engine": "", "image": "vllm/vllm-openai:v1"}`,
		`{"engine": "vllm", "vendor": "a b", "image": "vllm/vllm-openai:v1"}`,
	} {
		if _, err := Parse([]byte(withEngines(bad))); err == nil {
			t.Errorf("engine %s was accepted", bad)
		}
	}
}

func TestMerge(t *testing.T) {
	base := []Model{{ID: "a", WeightGB: 1}, {ID: "b", WeightGB: 1}}
	got := Merge(base, []Model{{ID: "b", WeightGB: 2}, {ID: "c"}})
	if len(got) != 3 || got[0].WeightGB != 1 || got[1].WeightGB != 2 || got[2].ID != "c" || base[1].WeightGB != 1 {
		t.Fatalf("merged %+v, base %+v", got, base)
	}
}

func TestFetch(t *testing.T) {
	pub, privPEM, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	priv, err := release.ParsePrivateKey(privPEM)
	if err != nil {
		t.Fatal(err)
	}
	v, err := release.NewVerifier(pub)
	if err != nil {
		t.Fatal(err)
	}
	purpose := release.PurposeCatalog
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p/models.json":
			_, _ = w.Write([]byte(one))
		case "/p/models.json.sig":
			sig, _ := release.Sign(priv, purpose, strings.NewReader(one))
			_, _ = w.Write(sig)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c, err := Fetch(ctx, srv.Client(), v, srv.URL+"/p/latest.json?x=1", "test")
	if err != nil || c.Revision != 2 {
		t.Fatalf("%+v, %v", c, err)
	}
	purpose = release.PurposeFile // a signature made for something else
	if _, err := Fetch(ctx, srv.Client(), v, srv.URL+"/p/latest.json", "test"); !errors.Is(err, release.ErrBadSignature) {
		t.Fatalf("wrong signature: %v", err)
	}
	if _, err := Fetch(ctx, srv.Client(), v, srv.URL+"/other/latest.json", "test"); err == nil {
		t.Fatal("missing catalog was accepted")
	}
}
