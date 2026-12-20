// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/keyvault"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// The path from registering an MCP server to a recorded tool call, with what
// each role sees and how the stored credential is kept.
// RST_FABRIC_TEST_DATABASE_URL=postgres://... go test ./internal/api -run MCPServersDB
func TestMCPServersDB(t *testing.T) {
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
	if _, err := st.DB.Exec(ctx, `DELETE FROM mcp_calls; DELETE FROM mcp_servers; DELETE FROM api_keys; DELETE FROM sessions; DELETE FROM users;
		DELETE FROM settings; DELETE FROM projects WHERE id = 'prj_mcp_other'`); err != nil {
		t.Fatal(err)
	}
	admin := &store.User{ID: "usr_admin", Username: "admin", Role: "admin", AuthSource: "local"}
	viewer := &store.User{ID: "usr_viewer", Username: "viewer", Role: "viewer", AuthSource: "local"}
	member := &store.User{ID: "usr_member", Username: "member", Role: "member", AuthSource: "local"}
	for _, u := range []*store.User{admin, viewer, member} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PutMember(ctx, store.DefaultProjectID, member.ID, "member"); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateProject(ctx, &store.Project{ID: "prj_mcp_other", Name: "mcp-other", BillingMode: "none", RecordContent: true}); err != nil {
		t.Fatal(err)
	}

	const credential = "upstream-credential-1"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+credential {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var msg struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&msg)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"done"}]}}`, msg.ID)
	}))
	defer upstream.Close()

	box, _ := keyvault.New(make([]byte, 32))
	cat := gateway.NewCatalog(st)
	gw := gateway.New(cat, gateway.NewRecorder(st), st, time.Second, nil)
	gw.MCP = gateway.NewMCP(st, box)
	s := &Server{Store: st, Secrets: box, Catalog: cat, Gateway: gw, logins: newLoginThrottle()}
	if err := s.LoadSettings(ctx); err != nil {
		t.Fatal(err)
	}

	call := func(u *store.User, h http.HandlerFunc, method, id, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/mcp/x", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		h(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
		if strings.Contains(w.Body.String(), credential) {
			t.Fatalf("the credential is in a response: %s", w.Body)
		}
		return w
	}
	errorCode := func(w *httptest.ResponseRecorder) string {
		var e struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &e)
		return e.Error.Code
	}
	list := func(u *store.User) []store.MCPServer {
		var out struct {
			Items []store.MCPServer `json:"items"`
		}
		_ = json.Unmarshal(call(u, s.listMCPServers, "GET", "", "").Body.Bytes(), &out)
		return out.Items
	}

	// Refused: no credential, a project that does not exist.
	if w := call(admin, s.createMCPServer, "POST", "", `{"name":"a","url":"http://x/mcp","auth_type":"bearer"}`); errorCode(w) != "secret_required" {
		t.Errorf("missing credential: %d %s", w.Code, w.Body)
	}
	if w := call(admin, s.createMCPServer, "POST", "", `{"name":"a","url":"http://x/mcp","project_ids":["prj_none"]}`); w.Code < 400 || w.Code >= 500 {
		t.Errorf("unknown project: %d %s", w.Code, w.Body)
	}

	w := call(admin, s.createMCPServer, "POST", "", fmt.Sprintf(`{"name":"jira","url":"%s/mcp?tenant=secret-tenant","auth_type":"bearer","credential":"%s"}`, upstream.URL, credential))
	var created struct {
		Server store.MCPServer `json:"server"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	id := created.Server.ID
	if w.Code != http.StatusCreated || !created.Server.HasCredential || created.Server.AllowedTools != nil || len(created.Server.ProjectIDs) != 0 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if m, err := st.GetMCPServer(ctx, id); err != nil || strings.Contains(m.CredentialEnc, credential) {
		t.Fatalf("stored credential: %v %+v", err, m)
	}
	if w := call(admin, s.createMCPServer, "POST", "", `{"name":"jira","url":"http://x/mcp"}`); w.Code != http.StatusConflict {
		t.Errorf("duplicate name: %d %s", w.Code, w.Body)
	}

	// No project selected: nobody but admins and viewers sees it.
	if got := list(member); len(got) != 0 {
		t.Errorf("member sees an unassigned server: %+v", got)
	}
	if got := list(viewer); len(got) != 1 || got[0].URL != upstream.URL+"/mcp" {
		t.Errorf("viewer: %+v", got) // the query may hold a token
	}

	// A new host needs the credential again; other edits keep it.
	if w := call(admin, s.updateMCPServer, "PATCH", id, `{"url":"http://other.example/mcp"}`); errorCode(w) != "secret_required" {
		t.Errorf("new host kept the credential: %d %s", w.Code, w.Body)
	}
	w = call(admin, s.updateMCPServer, "PATCH", id, `{"allowed_tools":["search"],"project_ids":["`+store.DefaultProjectID+`","prj_mcp_other"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	got := list(member)
	if len(got) != 1 || got[0].URL != "" || got[0].AuthType != "" || got[0].HasCredential ||
		len(got[0].ProjectIDs) != 1 || got[0].ProjectIDs[0] != store.DefaultProjectID {
		t.Errorf("member: %+v", got)
	}

	// Calls through the gateway, recorded with arguments only where the project keeps content
	// (and, like the call log, only for what reached the server).
	mux := http.NewServeMux()
	gw.Register(mux)
	gwSrv := httptest.NewServer(mux)
	defer gwSrv.Close()
	callTool := func(project, tool string) string {
		name := "key-" + project + tool
		_, secret, kerr := s.newKey(ctx, scope{user: admin, all: true}, keyInput{Name: &name, ProjectID: &project})
		if kerr != nil {
			t.Fatal(kerr.message)
		}
		req, _ := http.NewRequest("POST", gwSrv.URL+"/mcp/jira", strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":{"q":"hello"}}}`))
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	if out := callTool(store.DefaultProjectID, "search"); !strings.Contains(out, "done") {
		t.Fatalf("allowed call: %s", out)
	}
	if out := callTool("prj_mcp_other", "search"); !strings.Contains(out, "done") {
		t.Fatalf("allowed call, other project: %s", out)
	}
	if out := callTool("prj_mcp_other", "drop"); !strings.Contains(out, "mcp_tool_not_allowed") {
		t.Fatalf("refused call: %s", out)
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	gw.MCP.Run(stopped) // writes what is queued and returns

	calls, total, err := st.ListMCPCalls(ctx, store.MCPCallFilter{Page: 1, PageSize: 10})
	if err != nil || total != 3 {
		t.Fatalf("calls: %d %v", total, err)
	}
	for _, c := range calls {
		wantStatus := map[string]string{"search": "ok", "drop": "denied"}[c.Tool]
		if c.Status != wantStatus || c.ServerName != "jira" || c.KeyName == "" || c.HasArguments != (c.ProjectID == "prj_mcp_other" && c.Status == "ok") {
			t.Errorf("call: %+v", c)
		}
		w := call(admin, s.mcpCallArguments, "GET", fmt.Sprint(c.ID), "")
		if c.HasArguments && !strings.Contains(w.Body.String(), "hello") || !c.HasArguments && w.Code != http.StatusNotFound {
			t.Errorf("arguments of %s in %s: %d %s", c.Tool, c.ProjectID, w.Code, w.Body)
		}
	}
	if _, n, _ := st.ListMCPCalls(ctx, store.MCPCallFilter{Page: 1, PageSize: 10, Status: "denied", ServerID: id}); n != 1 {
		t.Errorf("filtered calls: %d", n)
	}

	// Deleting the server keeps the history; the log retention removes it.
	if w := call(admin, s.deleteMCPServer, "DELETE", id, ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if out := callTool(store.DefaultProjectID, "again"); !strings.Contains(out, "mcp_server_not_found") {
		t.Errorf("deleted server still answers: %s", out)
	}
	for _, step := range []struct {
		before time.Time
		want   int
	}{{time.Now().Add(-time.Hour), 3}, {time.Now().Add(time.Hour), 0}} {
		if _, err := st.DeleteLogsBefore(ctx, step.before); err != nil {
			t.Fatal(err)
		}
		if _, n, _ := st.ListMCPCalls(ctx, store.MCPCallFilter{Page: 1, PageSize: 10}); n != step.want {
			t.Errorf("after retention: %d calls, want %d", n, step.want)
		}
	}
}
