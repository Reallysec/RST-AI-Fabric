// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/edition"
	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

type complianceHarness struct {
	st  *store.Store
	srv *Server
	mux *http.ServeMux
	// auth header or cookie per caller
	as map[string]func(*http.Request)
}

// newComplianceHarness serves the full API with one signed-in account per role,
// an auditor API token ("auditor token"), and a project with a model, a key
// and one call log with retained content.
func newComplianceHarness(t *testing.T) *complianceHarness {
	t.Helper()
	st, _ := auditDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `DELETE FROM request_logs; DELETE FROM request_contents; DELETE FROM audit_logs; DELETE FROM api_tokens; DELETE FROM models;
		UPDATE siem_state SET audit_cursor=NULL, call_cursor=NULL, last_success_at=NULL, last_error='', last_error_at=NULL`); err != nil {
		t.Fatal(err)
	}
	lic := edition.Community{}
	gw := gateway.New(gateway.NewCatalog(st), gateway.NewRecorder(st), st, time.Second, nil)
	h := &complianceHarness{st: st, srv: New(st, gw, lic, false, nil, SystemInfo{Version: "test"}), mux: http.NewServeMux(), as: map[string]func(*http.Request){}}
	h.srv.AuditorRole = func() bool { return true }
	if err := h.srv.LoadSettings(ctx); err != nil {
		t.Fatal(err)
	}
	h.srv.Register(h.mux)
	for _, role := range []string{"admin", "viewer", "member", "auditor"} {
		u := &store.User{ID: "usr_" + role, Username: role, PasswordHash: "x", Role: role}
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateSession(ctx, gateway.HashKey("session-"+role), u.ID, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		h.as[role] = func(r *http.Request) { r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "session-" + role}) }
	}
	w := h.do("admin", "POST", "/api/tokens", `{"name":"siem","role":"auditor"}`)
	var tok struct{ Secret string }
	if err := json.Unmarshal(w.Body.Bytes(), &tok); err != nil || w.Code != http.StatusCreated {
		t.Fatalf("create auditor token: %d %s", w.Code, w.Body)
	}
	h.as["auditor token"] = func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok.Secret) }

	if err := st.CreateModel(ctx, &store.Model{ID: "mdl_1", Name: "qwen", Enabled: true, Aliases: []string{},
		Upstreams: []store.Upstream{{ID: "ups_1", URL: "http://gpu-07.internal:8000/v1", UpstreamModel: "qwen", APIKey: "upstream-secret", Weight: 1, Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertLogs(ctx, []store.RequestLog{{CreatedAt: time.Now(), KeyID: "key_1", Model: "qwen", Upstream: "http://gpu-07.internal:8000/v1",
		StatusCode: 200, PromptTokens: 5, RequestID: "req_compliance", Content: &store.Content{Request: "PROMPT", Response: "REPLY"}}}); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *complianceHarness) do(who, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if who != "" {
		h.as[who](r)
	}
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	return w
}

// No session needed: login and its callbacks, public branding, node agents.
var publicRoutes = map[string]bool{
	"POST /api/auth/login": true, "POST /api/auth/logout": true, "POST /api/auth/mfa/verify": true,
	"GET /api/branding": true, "GET /api/sso/info": true,
	"GET /api/auth/sso/start": true, "GET /api/auth/sso/callback": true,
	"POST /api/agent/heartbeat": true, "GET /api/agent/binary": true, "GET /api/agent/binary.sig": true,
}

// auditorRoutes is everything an auditor reaches. A route that is in neither
// list must answer 403: a new one open to every account has to be added here
// on purpose, after checking that it shows no content, secret or setting.
var auditorRoutes = map[string]bool{
	"GET /api/audit": true, "GET /api/audit/export": true,
	"GET /api/logs": true, "GET /api/logs/export": true, "GET /api/logs/summary": true, "GET /api/logs/histogram": true,
	"GET /api/usage": true, "GET /api/usage/export": true, "GET /api/usage/trend": true, "GET /api/usage/value": true,
	"GET /api/stats/overview": true,
	"GET /api/projects":       true, "GET /api/projects/{id}/members": true,
	"GET /api/keys": true, "GET /api/keys/{id}/stats": true,
	"GET /api/models": true, "GET /api/models/{id}/stats": true, // without upstreams
	"GET /api/system": true, "GET /api/license": true, "GET /api/openapi.yaml": true,
	"GET /api/batches": true, "GET /api/batches/{id}": true, "GET /api/batches/settings": true, // progress and counts, no file content
	// Their own account.
	"GET /api/auth/me": true, "POST /api/auth/password": true,
	"POST /api/auth/mfa/setup": true, "POST /api/auth/mfa/enable": true, "POST /api/auth/mfa/disable": true,
}

func allRoutes(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob("*.go")
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, registeredRoutes(string(b))...)
	}
	if len(out) < 80 {
		t.Fatalf("found only %d routes; did the registration style change?", len(out))
	}
	return out
}

func TestAuditorRoutesDB(t *testing.T) {
	h := newComplianceHarness(t)
	param := regexp.MustCompile(`\{[^}]+\}`)
	seen := map[string]bool{}
	for _, route := range allRoutes(t) {
		seen[route] = true
		if publicRoutes[route] {
			continue
		}
		method, pattern, _ := strings.Cut(route, " ")
		path := strings.Replace(pattern, "/api/models/{id}", "/api/models/mdl_1", 1)
		path = param.ReplaceAllString(path, "1")
		if w := h.do("", method, path, ""); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d, want 401", route, w.Code)
		}
		for _, who := range []string{"auditor", "auditor token"} {
			w := h.do(who, method, path, "")
			var e struct{ Error struct{ Code string } }
			_ = json.Unmarshal(w.Body.Bytes(), &e)
			forbidden := w.Code == http.StatusForbidden && e.Error.Code == "forbidden"
			switch {
			case auditorRoutes[route] && (forbidden || w.Code == http.StatusUnauthorized || w.Code >= 500):
				t.Errorf("%s as %s: %d %s, want access", route, who, w.Code, w.Body)
			case !auditorRoutes[route] && !forbidden:
				t.Errorf("%s as %s: %d, want 403 forbidden", route, who, w.Code)
			}
		}
	}
	for r := range auditorRoutes {
		if !seen[r] {
			t.Errorf("%s is listed but not registered", r)
		}
	}
}

func TestAuditAccessByRoleDB(t *testing.T) {
	h := newComplianceHarness(t)
	for who, want := range map[string]int{"admin": 200, "auditor": 200, "auditor token": 200, "viewer": 403, "member": 403} {
		for _, path := range []string{"/api/audit", "/api/audit/export"} {
			if w := h.do(who, "GET", path, ""); w.Code != want {
				t.Errorf("%s %s: %d, want %d", who, path, w.Code, want)
			}
		}
	}
	// Reading the log is itself recorded under the auditor's name.
	if w := h.do("admin", "GET", "/api/audit?username=auditor&action=audit.export", ""); !strings.Contains(w.Body.String(), `"total":1`) {
		t.Errorf("auditor export not audited: %s", w.Body)
	}
}

// What an auditor can open still hides upstreams, secrets and content.
func TestAuditorSeesNoInfrastructureDB(t *testing.T) {
	h := newComplianceHarness(t)
	for _, path := range []string{"/api/models", "/api/models/mdl_1/stats", "/api/logs", "/api/logs/export"} {
		w := h.do("auditor", "GET", path, "")
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "qwen") {
			t.Errorf("%s: %d %s", path, w.Code, body)
		}
		for _, secret := range []string{"gpu-07", "upstream-secret", "PROMPT", "REPLY"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s shows %q: %s", path, secret, body)
			}
		}
		// A viewer keeps seeing the upstream.
		if w := h.do("viewer", "GET", path, ""); !strings.Contains(w.Body.String(), "gpu-07") {
			t.Errorf("%s lost the upstream for viewers: %s", path, w.Body)
		}
	}
}

func TestAuditorIsNeverADefaultRoleDB(t *testing.T) {
	h := newComplianceHarness(t)
	for path, body := range map[string]string{
		"/api/sso": `{"enabled":true,"issuer":"https://idp.invalid","client_id":"a","default_role":"auditor"}`,
	} {
		if w := h.do("admin", "PUT", path, body); w.Code != 400 || !strings.Contains(w.Body.String(), "默认角色") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	// By hand it works, both ways.
	if w := h.do("admin", "PATCH", "/api/users/usr_viewer", `{"role":"auditor"}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := h.do("viewer", "GET", "/api/audit", ""); w.Code != 200 {
		t.Fatalf("promoted viewer: %d", w.Code)
	}
}

// Upstream error text can quote a prompt or an internal address, so auditors
// get only the code of the gateway's own refusals.
func TestAuditorSeesOnlyErrorCodesDB(t *testing.T) {
	h := newComplianceHarness(t)
	upstream := `model_error: cannot parse "PROMPT-TEXT" at http://10.9.8.7:8000`
	refused := "rate_limit_rpm: key demo is over its limit"
	if err := h.st.InsertLogs(context.Background(), []store.RequestLog{
		{CreatedAt: time.Now(), KeyID: "key_1", Model: "qwen", Upstream: "10.9.8.7:8000", StatusCode: 502, RequestID: "req_upstream", Error: &upstream},
		{CreatedAt: time.Now(), KeyID: "key_1", Model: "qwen", StatusCode: 429, RequestID: "req_refused", Error: &refused},
	}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/logs", "/api/logs/export"} {
		for _, who := range []string{"auditor", "auditor token"} {
			body := h.do(who, "GET", path, "").Body.String()
			if !strings.Contains(body, "502") || !strings.Contains(body, "rate_limit_rpm") {
				t.Errorf("%s as %s misses a log or the code: %s", path, who, body)
			}
			for _, hidden := range []string{"PROMPT-TEXT", "10.9.8.7", "model_error", "key demo"} {
				if strings.Contains(body, hidden) {
					t.Errorf("%s as %s shows %q: %s", path, who, hidden, body)
				}
			}
		}
		if body := h.do("viewer", "GET", path, "").Body.String(); !strings.Contains(body, "PROMPT-TEXT") || !strings.Contains(body, "key demo") {
			t.Errorf("%s lost the error text for viewers: %s", path, body)
		}
	}
}

// Without the enterprise feature nobody becomes an auditor, and accounts that
// already are one keep exactly the rights they had.
func TestAuditorRoleNeedsEnterpriseDB(t *testing.T) {
	h := newComplianceHarness(t)
	h.srv.AuditorRole = nil
	for route, body := range map[string]string{
		"POST /api/users":             `{"username":"new-auditor","password":"long-enough-1","role":"auditor"}`,
		"PATCH /api/users/usr_viewer": `{"role":"auditor"}`,
		"POST /api/tokens":            `{"name":"t","role":"auditor"}`,
	} {
		method, path, _ := strings.Cut(route, " ")
		if w := h.do("admin", method, path, body); w.Code != 403 || !strings.Contains(w.Body.String(), "license_required") {
			t.Errorf("%s: %d %s", route, w.Code, w.Body)
		}
	}
	for path, want := range map[string]int{"/api/audit": 200, "/api/logs": 200, "/api/users": 403, "/api/settings": 403} {
		for _, who := range []string{"auditor", "auditor token"} {
			if w := h.do(who, "GET", path, ""); w.Code != want {
				t.Errorf("%s as %s: %d, want %d", path, who, w.Code, want)
			}
		}
	}
	// The same role sent again is no assignment; another role is allowed.
	for _, body := range []string{`{"role":"auditor","disabled":false}`, `{"role":"viewer"}`} {
		if w := h.do("admin", "PATCH", "/api/users/usr_auditor", body); w.Code != 200 {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}
