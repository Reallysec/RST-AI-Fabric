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

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/keyvault"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestMergeGuardValidation(t *testing.T) {
	box, _ := keyvault.New(make([]byte, 32))
	run := func(s *Server, body string) (gateway.SafetyConfig, string) {
		t.Helper()
		var in safetyInput
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatal(err)
		}
		c, code, _, err := s.mergeGuard(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		return c, code
	}
	// Every section is given, so nothing is read from the (absent) store.
	body := func(output, injection, moderation string) string {
		return `{"action":"block","output":` + output + `,"injection":` + injection + `,"moderation":` + moderation + `}`
	}
	s := &Server{Secrets: box}
	c, code := run(s, body(`{"enabled":true}`, `{"enabled":true}`, `{"enabled":true,"url":" https://mod.local/check ","input":true,"token":" tok "}`))
	if code != "" || c.Output.Action != "mask" || c.Injection.Action != "log" {
		t.Fatalf("defaults: %q %+v %+v", code, c.Output, c.Injection)
	}
	m := c.Moderation
	if m.URL != "https://mod.local/check" || m.TimeoutMS != 3000 || m.OnError != "allow" || m.TokenSealed == "" || strings.Contains(m.TokenSealed, "tok") {
		t.Fatalf("moderation = %+v", m)
	}
	// A client cannot plant a sealed value.
	if c, _ := run(s, body(`{}`, `{}`, `{"token_sealed":"v1:x","token":""}`)); c.Moderation.TokenSealed != "" {
		t.Error("token_sealed accepted from the client")
	}
	ok := `{"url":"http://m/","input":true,"token":""}`
	for _, bad := range []string{
		body(`{"action":"drop"}`, `{}`, ok),
		body(`{}`, `{"action":"mask"}`, ok),
		body(`{}`, `{}`, `{"enabled":true,"input":true,"token":""}`),
		body(`{}`, `{}`, `{"url":"ftp://m/","token":""}`),
		body(`{}`, `{}`, `{"url":"http://u:p@m/","token":""}`),
		body(`{}`, `{}`, `{"enabled":true,"url":"http://m/","token":""}`),
		body(`{}`, `{}`, `{"url":"http://m/","timeout_ms":60000,"token":""}`),
		body(`{}`, `{}`, `{"url":"http://m/","on_error":"retry","token":""}`),
		body(`{}`, `{}`, `{"url":"http://m/","token":"a\nb"}`),
	} {
		if _, code := run(s, bad); code != "invalid" {
			t.Errorf("%s: code %q", bad, code)
		}
	}
	if _, code := run(&Server{}, body(`{}`, `{}`, `{"url":"http://m/","token":"t"}`)); code != "encryption_unavailable" {
		t.Errorf("no encryption key: %q", code)
	}
}

// TestContentSafetyDB runs against a real, disposable PostgreSQL database:
// RST_FABRIC_TEST_DATABASE_URL=postgres://... go test ./internal/api -run ContentSafetyDB
func TestContentSafetyDB(t *testing.T) {
	dsn := os.Getenv("RST_FABRIC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("RST_FABRIC_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, _ = st.DB.Exec(ctx, `DELETE FROM settings WHERE key = 'content_safety'`)

	var auth string
	const modURL = "http://mod.local/check"

	box, _ := keyvault.New(make([]byte, 32))
	gateway.NewModerator = func(c gateway.ModerationConfig) gateway.Moderator { return tokenEcho{c, &auth} }
	defer func() { gateway.NewModerator = nil }()
	licensed := true
	s := &Server{Store: st, Secrets: box, Gateway: &gateway.Gateway{}, AdvancedSafety: func() bool { return licensed }}
	call := func(body string) (int, map[string]any, string) {
		t.Helper()
		w := httptest.NewRecorder()
		if body == "" {
			s.getSafety(w, httptest.NewRequest(http.MethodGet, "/api/content-safety", nil))
		} else {
			r := httptest.NewRequest(http.MethodPut, "/api/content-safety", strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			s.putSafety(w, r)
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out, w.Body.String()
	}
	moderation := func(m map[string]any) map[string]any { v, _ := m["moderation"].(map[string]any); return v }

	// Never configured: everything reads as off.
	_, out, raw := call("")
	if m := moderation(out); m["enabled"] != false || m["token_set"] != false || m["timeout_ms"] != float64(3000) || !strings.Contains(raw, `"output":{"enabled":false`) {
		t.Fatalf("defaults: %s", raw)
	}

	code, out, raw := call(`{"enabled":false,"action":"block","words":["机密"],"output":{"enabled":true,"action":"block"},"injection":{"enabled":true,"action":"block"},
		"moderation":{"enabled":true,"url":"` + modURL + `","input":true,"on_error":"block","token":"tok-secret"}}`)
	if code != 200 || moderation(out)["token_set"] != true || strings.Contains(raw, "tok-secret") || strings.Contains(raw, "token_sealed") {
		t.Fatalf("save: %d %s", code, raw)
	}
	var stored string
	if err := st.DB.QueryRow(ctx, `SELECT value::text FROM settings WHERE key = 'content_safety'`).Scan(&stored); err != nil || strings.Contains(stored, "tok-secret") || !strings.Contains(stored, "token_sealed") {
		t.Fatalf("stored %s (%v)", stored, err)
	}
	if err := st.DB.QueryRow(ctx, `SELECT detail::text FROM audit_logs WHERE action = 'content_safety.update' ORDER BY id DESC LIMIT 1`).Scan(&stored); err != nil || strings.Contains(stored, "tok-secret") || !strings.Contains(stored, "injection") {
		t.Fatalf("audit %s (%v)", stored, err)
	}

	// An older client that knows only the keyword list keeps the rest, token included.
	code, out, raw = call(`{"enabled":true,"action":"mask","words":["机密"]}`)
	if code != 200 || moderation(out)["token_set"] != true || moderation(out)["url"] != modURL || !strings.Contains(raw, `"injection":{"enabled":true,"action":"block"}`) {
		t.Fatalf("partial save: %d %s", code, raw)
	}
	// After a restart the gateway gets the decrypted token back.
	s.Gateway = &gateway.Gateway{}
	if err := s.LoadSafety(ctx); err != nil {
		t.Fatal(err)
	}
	if scr := s.Gateway.ScreenBody(ctx, "p", "m", map[string]any{"prompt": "hi"}); scr.Blocked() || auth != "Bearer tok-secret" {
		t.Fatalf("after reload: %+v auth %q", scr, auth)
	}
	// Without a license the two sections keep working and can only be turned off.
	licensed = false
	for _, body := range []string{
		`{"action":"block","injection":{"enabled":true,"action":"log"}}`,
		`{"action":"block","moderation":{"enabled":true,"url":"` + modURL + `","input":true,"on_error":"allow"}}`,
		`{"action":"block","moderation":{"enabled":true,"url":"` + modURL + `","input":true,"on_error":"block","token":"new"}}`,
	} {
		if code, _, raw := call(body); code != 403 || !strings.Contains(raw, "license_required") {
			t.Errorf("changed without a license: %s: %d %s", body, code, raw)
		}
	}
	same := `{"enabled":true,"action":"mask","words":["新词"],"injection":{"enabled":true,"action":"block"},"moderation":{"enabled":true,"url":"` + modURL + `","input":true,"on_error":"block"}}`
	if code, _, raw := call(same); code != 200 || !strings.Contains(raw, "新词") || !strings.Contains(raw, `"injection":{"enabled":true,"action":"block"}`) {
		t.Errorf("other sections without a license: %d %s", code, raw)
	}
	if code, out, raw := call(`{"action":"block","injection":{"enabled":false,"action":"log"},"moderation":{"enabled":false,"url":"` + modURL + `"}}`); code != 200 ||
		!strings.Contains(raw, `"injection":{"enabled":false,"action":"block"}`) || moderation(out)["enabled"] != false || moderation(out)["url"] != modURL || moderation(out)["token_set"] != true {
		t.Errorf("turning off without a license: %d %s", code, raw)
	}
	if code, _, _ := call(same); code != 403 {
		t.Errorf("turned on again without a license: %d", code)
	}
	licensed = true
	if code, _, raw := call(same); code != 200 {
		t.Fatalf("with a license again: %d %s", code, raw)
	}
	// The token does not follow a changed address.
	if code, _, raw := call(`{"action":"block","moderation":{"enabled":true,"url":"http://other.local/","input":true}}`); code != 400 || !strings.Contains(raw, "secret_required") {
		t.Fatalf("new address: %d %s", code, raw)
	}
	// "" removes it.
	if code, out, raw := call(`{"action":"block","moderation":{"enabled":true,"url":"http://other.local/","input":true,"token":""}}`); code != 200 || moderation(out)["token_set"] != false {
		t.Fatalf("remove token: %d %s", code, raw)
	}
	_, _ = st.DB.Exec(ctx, `DELETE FROM settings WHERE key = 'content_safety'`)
}

// tokenEcho allows everything and keeps the token it was given.
type tokenEcho struct {
	c    gateway.ModerationConfig
	auth *string
}

func (e tokenEcho) Check(context.Context, string, string, string, string) gateway.Verdict {
	*e.auth = "Bearer " + e.c.Token
	return gateway.Verdict{}
}
