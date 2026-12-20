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

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
)

func TestTestPIIEndpoint(t *testing.T) {
	s := &Server{}
	run := func(body string) (int, map[string]any) {
		r := httptest.NewRequest(http.MethodPost, "/api/content-safety/test", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.testPII(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	// Default kinds (phone, id_card, bank_card): email stays.
	code, out := run(`{"text":"电话 13812345678 邮箱 a@b.cn"}`)
	if code != 200 || out["masked"] != "电话 [手机号] 邮箱 a@b.cn" {
		t.Fatalf("%d %v", code, out)
	}
	if c, _ := out["counts"].(map[string]any); c["phone"] != float64(1) {
		t.Fatalf("counts = %v", out["counts"])
	}
	code, out = run(`{"text":"13812345678 a@b.cn","types":["email"],"mask_style":"partial"}`)
	if code != 200 || out["masked"] != "13812345678 a***@b.cn" {
		t.Fatalf("%d %v", code, out)
	}
	if code, _ := run(`{"text":"x","types":["passport"]}`); code != 400 {
		t.Fatalf("unknown type: %d", code)
	}
	if code, _ := run(`{"text":"x","mask_style":"stars"}`); code != 400 {
		t.Fatalf("bad style: %d", code)
	}
	if code, _ := run(`{"text":"` + strings.Repeat("a", maxPIITestText+1) + `"}`); code != 400 {
		t.Fatalf("oversized text: %d", code)
	}
}

func TestNormalizePII(t *testing.T) {
	s := &Server{}
	in := gateway.SafetyConfig{PII: &gateway.PIIConfig{Enabled: true, Types: []string{"email", "phone", "phone"}}}
	if msg, err := s.normalizePII(context.Background(), &in); msg != "" || err != nil {
		t.Fatal(msg, err)
	}
	if p := in.PII; p.Action != "mask" || p.MaskStyle != "placeholder" || strings.Join(p.Types, ",") != "phone,email" {
		t.Fatalf("normalized = %+v", p)
	}
	for _, bad := range []gateway.PIIConfig{{Action: "drop"}, {MaskStyle: "stars"}, {Types: []string{"ssn"}}} {
		in := gateway.SafetyConfig{PII: &bad}
		if msg, _ := s.normalizePII(context.Background(), &in); msg == "" {
			t.Errorf("%+v accepted", bad)
		}
	}
	audit := piiAudit(in.PII)
	if b, _ := json.Marshal(audit); !strings.Contains(string(b), `"types":["phone","email"]`) {
		t.Errorf("audit = %s", b)
	}
}
