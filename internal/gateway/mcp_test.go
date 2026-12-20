// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/keyvault"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	mcpCredential = "srv-credential-0123456789"
	keyA, keyB    = "sk-rst-aaaa", "sk-rst-bbbb"
)

// fakeMCP is an MCP server speaking the handshake revisions (with sessions)
// and the stateless one. Like a Go server it reads JSON keys in any case.
type fakeMCP struct {
	*httptest.Server
	sse       bool // answer POSTs with a stream
	stateless bool // speak 2026-07-28 only

	mu       sync.Mutex
	sessions map[string]bool
	called   []string // tools that really ran
	headers  []http.Header
	bodies   []string
	lastID   string // Last-Event-ID received
	push     chan string
	getOpen  atomic.Int32
	override http.HandlerFunc
}

func newFakeMCP(t *testing.T) *fakeMCP {
	f := &fakeMCP{sessions: map[string]bool{}, push: make(chan string, 10)}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(func() { f.CloseClientConnections(); f.Close() })
	return f
}

func (f *fakeMCP) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.headers = append(f.headers, r.Header.Clone())
	f.bodies = append(f.bodies, string(body))
	override := f.override
	f.mu.Unlock()
	if override != nil {
		override(w, r)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+mcpCredential {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	sid := r.Header.Get("Mcp-Session-Id")
	var msgs []map[string]any
	if r.Method == http.MethodPost {
		var one map[string]any
		if json.Unmarshal(body, &msgs) != nil {
			_ = json.Unmarshal(body, &one)
			msgs = []map[string]any{one}
		}
	}
	initialize := len(msgs) > 0 && msgs[0]["method"] == "initialize"
	if f.stateless {
		if r.Header.Get("Mcp-Protocol-Version") != mcpStateless || r.Header.Get("Mcp-Method") == "" {
			http.Error(w, "stateless only", http.StatusBadRequest)
			return
		}
	} else if !initialize {
		f.mu.Lock()
		known := f.sessions[sid]
		f.mu.Unlock()
		if sid == "" {
			http.Error(w, "Mcp-Session-Id required", http.StatusBadRequest)
			return
		} else if !known {
			http.Error(w, "no such session", http.StatusNotFound)
			return
		}
	}
	switch r.Method {
	case http.MethodDelete:
		f.mu.Lock()
		delete(f.sessions, sid)
		f.mu.Unlock()
		return
	case http.MethodGet:
		f.mu.Lock()
		f.lastID = r.Header.Get("Last-Event-ID")
		f.mu.Unlock()
		f.getOpen.Add(1)
		defer f.getOpen.Add(-1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		for {
			select {
			case ev := <-f.push:
				_, _ = io.WriteString(w, ev)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	}
	var replies []any
	for _, m := range msgs {
		id, isRequest := m["id"]
		if !isRequest || m["method"] == nil {
			continue
		}
		replies = append(replies, map[string]any{"jsonrpc": "2.0", "id": id, "result": f.result(w, m)})
	}
	if len(replies) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if f.sse {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "id: prime\ndata:\n\n: hello\n\n")
		_, _ = io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\ndata: \"params\":{\"progress\":1}}\r\n\r\n")
		for _, rep := range replies {
			b, _ := json.Marshal(rep)
			fmt.Fprintf(w, "event: message\nid: ev1\ndata: %s\n\n", b)
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done() // leaves the stream open; the gateway must not
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if len(msgs) > 1 {
		_ = json.NewEncoder(w).Encode(replies)
	} else {
		_ = json.NewEncoder(w).Encode(replies[0])
	}
}

func (f *fakeMCP) result(w http.ResponseWriter, m map[string]any) map[string]any {
	params := map[string]any{}
	for k, v := range m {
		if strings.EqualFold(k, "params") {
			params, _ = v.(map[string]any)
		}
	}
	switch m["method"] {
	case "initialize":
		f.mu.Lock()
		sid := fmt.Sprintf("upstream-session-%d", len(f.sessions)+1)
		f.sessions[sid] = true
		f.mu.Unlock()
		w.Header().Set("Mcp-Session-Id", sid)
		return map[string]any{"protocolVersion": "2025-11-25", "serverInfo": map[string]any{"name": "fake"},
			"capabilities": map[string]any{"tools": map[string]any{}, "tasks": map[string]any{}}}
	case "tools/list":
		return map[string]any{"cacheScope": "public", "tools": []any{
			map[string]any{"name": "search", "description": "find"}, map[string]any{"name": "drop_table"}, map[string]any{"name": "Search"}}}
	case "tools/call":
		var name string
		for k, v := range params {
			if strings.EqualFold(k, "name") {
				name, _ = v.(string)
			}
		}
		f.mu.Lock()
		f.called = append(f.called, name)
		f.mu.Unlock()
		return map[string]any{"isError": name == "broken", "content": []any{map[string]any{"type": "text", "text": "ran with " + mcpCredential}}}
	}
	return map[string]any{}
}

func (f *fakeMCP) ran() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.called)
}

func (f *fakeMCP) seen() (hdr http.Header, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.headers) == 0 {
		return nil, ""
	}
	return f.headers[len(f.headers)-1], f.bodies[len(f.bodies)-1]
}

// mcpEnv is a gateway in front of a fakeMCP named "tools", usable by project p.
type mcpEnv struct {
	t      *testing.T
	g      *Gateway
	http   *httptest.Server
	server *store.MCPServer
	keys   map[string]*store.APIKey
}

func newMCPEnv(t *testing.T, upstream string, allowed []string) *mcpEnv {
	box, _ := keyvault.New(make([]byte, 32))
	g := newRoutingGateway()
	e := &mcpEnv{t: t, g: g, keys: map[string]*store.APIKey{}}
	e.server = &store.MCPServer{ID: "mcp_1", Name: "tools", URL: upstream, AuthType: "bearer", Enabled: true,
		AllowedTools: allowed, ProjectIDs: []string{"p"}, CredentialEnc: box.Seal(mcpCredential, MCPCredentialAAD("mcp_1"))}
	g.MCP = NewMCP(nil, box)
	g.MCP.load = func(context.Context) ([]*store.MCPServer, error) { return []*store.MCPServer{e.server}, nil }
	for _, secret := range []string{keyA, keyB} {
		e.keys[secret] = &store.APIKey{ID: "id-" + secret, ProjectID: "p", Status: "active"}
		g.Catalog.keys[HashKey(secret)] = cachedKey{at: time.Now().Add(time.Hour), key: e.keys[secret]}
	}
	mux := http.NewServeMux()
	g.Register(mux)
	e.http = httptest.NewServer(mux)
	t.Cleanup(func() { g.MCP.CloseStreams(); e.http.CloseClientConnections(); e.http.Close() })
	return e
}

type mcpReply struct {
	status int
	header http.Header
	body   string
}

func (e *mcpEnv) req(ctx context.Context, method, key, body string, hdr map[string]string) *http.Response {
	e.t.Helper()
	r, _ := http.NewRequestWithContext(ctx, method, e.http.URL+"/mcp/tools", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("Cookie", "fabric_session=caller-cookie")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func (e *mcpEnv) do(method, key, body string, hdr map[string]string) mcpReply {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp := e.req(ctx, method, key, body, hdr)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	if strings.Contains(string(b)+fmt.Sprint(resp.Header), mcpCredential) {
		e.t.Fatalf("the server's credential reached the caller: %v %s", resp.Header, b)
	}
	return mcpReply{resp.StatusCode, resp.Header, string(b)}
}

const rpcInit = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{"tasks":{}}}}`

func (e *mcpEnv) session(key string) map[string]string {
	e.t.Helper()
	r := e.do("POST", key, rpcInit, nil)
	id := r.header.Get("Mcp-Session-Id")
	if r.status != 200 || id == "" || strings.Contains(id, "upstream") {
		e.t.Fatalf("initialize: %+v", r)
	}
	return map[string]string{"Mcp-Session-Id": id, "MCP-Protocol-Version": "2025-11-25"}
}

func (e *mcpEnv) calls() []store.MCPCall {
	var out []store.MCPCall
	for {
		select {
		case c := <-e.g.MCP.calls:
			out = append(out, c)
		case <-time.After(50 * time.Millisecond):
			return out
		}
	}
}

func rpcCall(tool string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":%q,"arguments":{"q":"13812345678"}}}`, tool)
}

func TestMCPToolControl(t *testing.T) {
	for _, sse := range []bool{false, true} {
		f := newFakeMCP(t)
		f.sse = sse
		e := newMCPEnv(t, f.URL, []string{"search"})
		s := e.session(keyA)
		if _, body := f.seen(); strings.Contains(body, "tasks") {
			t.Errorf("tasks capability forwarded: %s", body)
		}

		r := e.do("POST", keyA, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, s)
		if r.status != 200 || !strings.Contains(r.body, `"search"`) || strings.Contains(r.body, "drop_table") ||
			strings.Contains(r.body, `"Search"`) || strings.Contains(r.body, "public") {
			t.Errorf("sse=%v tools/list: %+v", sse, r)
		}
		if sse && (!strings.Contains(r.body, "notifications/progress") || strings.Contains(r.body, "id: ev1")) {
			t.Errorf("stream: %s", r.body)
		}
		r = e.do("POST", keyA, rpcCall("search"), s)
		if r.status != 200 || !strings.Contains(r.body, "ran with [redacted]") {
			t.Errorf("sse=%v allowed call: %+v", sse, r)
		}
		r = e.do("POST", keyA, rpcCall("drop_table"), s)
		if r.status != 200 || !strings.Contains(r.body, "Unknown tool") || !strings.Contains(r.body, `"id":7`) {
			t.Errorf("sse=%v refused call: %+v", sse, r)
		}
		if got := f.ran(); !slices.Equal(got, []string{"search"}) {
			t.Errorf("sse=%v tools run: %v", sse, got)
		}
		calls := e.calls()
		if len(calls) != 2 || calls[0].Status != "ok" || calls[0].ResponseBytes == 0 || calls[0].RequestBytes == 0 || calls[0].KeyID != "id-"+keyA ||
			calls[0].ServerName != "tools" || calls[0].Arguments != nil || calls[1].Status != "denied" || calls[1].Tool != "drop_table" {
			t.Errorf("sse=%v calls: %+v", sse, calls)
		}
	}
}

// Each body tries to get drop_table past a filter that reads JSON differently
// from the server. The fake server accepts any key case.
func TestMCPFilterBypass(t *testing.T) {
	f := newFakeMCP(t)
	e := newMCPEnv(t, f.URL, []string{"search"})
	s := e.session(keyA)
	old := map[string]string{"Mcp-Session-Id": s["Mcp-Session-Id"]} // no version header: 2025-03-26, batches allowed
	for name, c := range map[string]struct {
		body string
		hdr  map[string]string
	}{
		"duplicate name":       {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"drop_table","name":"search"}}`, s},
		"duplicate, escaped":   {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"drop_table","name":"search"}}`, s},
		"duplicate params":     {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"drop_table"},"params":{"name":"search"}}`, s},
		"cased name":           {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","NAME":"drop_table"}}`, s},
		"cased name only":      {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"Name":"drop_table"}}`, s},
		"unicode folded name":  {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","argumentſ":{}}}`, s},
		"cased method":         {`{"jsonrpc":"2.0","id":1,"method":"Tools/Call","params":{"name":"drop_table"}}`, s},
		"cased method key":     {`{"jsonrpc":"2.0","id":1,"Method":"tools/call","params":{"name":"drop_table"}}`, s},
		"padded tool":          {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"drop_table "}}`, s},
		"name not a string":    {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":["drop_table"]}}`, s},
		"params not an object": {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":["drop_table"]}`, s},
		"call without id":      {`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"drop_table"}}`, s},
		"null id":              {`{"jsonrpc":"2.0","id":null,"method":"tools/call","params":{"name":"drop_table"}}`, s},
		"request and response": {`{"jsonrpc":"2.0","id":1,"method":"tools/call","result":{},"params":{"name":"drop_table"}}`, s},
		"two documents":        {`{"jsonrpc":"2.0","id":1,"method":"ping"}` + rpcCall("drop_table"), s},
		"tasks":                {`{"jsonrpc":"2.0","id":1,"method":"tasks/list"}`, s},
		"batch, new version":   {`[` + rpcCall("search") + `]`, s},
		"batch":                {`[{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search"}},` + rpcCall("drop_table") + `]`, old},
		"nested batch":         {`[[` + rpcCall("drop_table") + `]]`, old},
		"duplicate batch id":   {`[` + rpcCall("search") + `,` + rpcCall("search") + `]`, old},
		"empty batch":          {`[]`, old},
	} {
		r := e.do("POST", keyA, c.body, c.hdr)
		if !strings.Contains(r.body, `"error"`) {
			t.Errorf("%s: not refused: %+v", name, r)
		}
	}
	if got := f.ran(); len(got) != 0 {
		t.Errorf("tools run: %v", got)
	}

	// Unknown envelope fields are dropped, not forwarded.
	e.do("POST", keyA, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search"},"Params":{"name":"drop_table"},"METHOD":"x"}`, s)
	if _, body := f.seen(); strings.Contains(body, "drop_table") || strings.Contains(body, "METHOD") {
		t.Errorf("forwarded: %s", body)
	}

	// A legal batch works, and its list is filtered.
	r := e.do("POST", keyA, `[{"jsonrpc":"2.0","id":1,"method":"tools/list"},`+rpcCall("search")+`]`, old)
	if r.status != 200 || !strings.HasPrefix(r.body, "[") || strings.Contains(r.body, "drop_table") || !strings.Contains(r.body, "ran with") {
		t.Errorf("batch: %+v", r)
	}
}

func TestMCPSessionsBelongToKey(t *testing.T) {
	f := newFakeMCP(t)
	e := newMCPEnv(t, f.URL, nil)
	s := e.session(keyA)
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	if r := e.do("POST", keyA, list, s); r.status != 200 || !strings.Contains(r.body, "drop_table") { // no allowlist
		t.Fatalf("own session: %+v", r)
	}
	for _, m := range []string{"POST", "GET", "DELETE"} {
		if r := e.do(m, keyB, list, s); r.status != 404 || !strings.Contains(r.body, "mcp_session_not_found") {
			t.Errorf("%s with another key's session: %+v", m, r)
		}
	}
	if r := e.do("POST", keyA, list, map[string]string{"Mcp-Session-Id": "upstream-session-1"}); r.status != 404 {
		t.Errorf("raw upstream id accepted: %+v", r)
	}

	// Restart with the same encryption key: the session goes on. Without one
	// the client gets 404 and starts a new session.
	restart := func(box *keyvault.Box) {
		load := e.g.MCP.load
		ids := NewMCP(nil, box).ids
		e.g.MCP = NewMCP(nil, e.g.MCP.box)
		e.g.MCP.ids, e.g.MCP.load = ids, load
	}
	restart(e.g.MCP.box)
	if r := e.do("POST", keyA, list, s); r.status != 200 {
		t.Errorf("after restart: %+v", r)
	}
	restart(nil)
	if r := e.do("POST", keyA, list, s); r.status != 404 {
		t.Errorf("after restart without a key: %+v", r)
	}
	s = e.session(keyA)
	if r := e.do("DELETE", keyA, "", s); r.status != 204 {
		t.Errorf("delete: %+v", r)
	}
	if r := e.do("POST", keyA, list, s); r.status != 404 || !strings.Contains(r.body, "mcp_session_not_found") {
		t.Errorf("after delete: %+v", r)
	}
}

func TestMCPStateless(t *testing.T) {
	f := newFakeMCP(t)
	f.stateless = true
	e := newMCPEnv(t, f.URL, []string{"search", "查询"})
	msg := func(method, params string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + params + `"_meta":{"` + mcpMetaVersion + `":"` + mcpStateless + `"}}}`
	}
	h := func(method, name string) map[string]string {
		m := map[string]string{"MCP-Protocol-Version": mcpStateless, "Mcp-Method": method, "Mcp-Session-Id": "ignored"}
		if name != "" {
			m["Mcp-Name"] = name
		}
		return m
	}
	if r := e.do("POST", keyA, msg("tools/list", ""), h("tools/list", "")); r.status != 200 || strings.Contains(r.body, "drop_table") || strings.Contains(r.body, "public") {
		t.Errorf("list: %+v", r)
	}
	if r := e.do("POST", keyA, msg("tools/call", `"name":"查询",`), h("tools/call", encodeHeaderValue("查询"))); r.status != 200 || !strings.Contains(r.body, "ran with") {
		t.Errorf("call: %+v", r)
	}
	hdr, _ := f.seen()
	if hdr.Get("Mcp-Name") != encodeHeaderValue("查询") || hdr.Get("Mcp-Session-Id") != "" {
		t.Errorf("headers sent: %v", hdr)
	}
	before := len(f.ran())
	for name, c := range map[string]struct {
		body, method, tool string
		status             int
	}{
		"name differs":   {msg("tools/call", `"name":"search",`), "tools/call", "drop_table", 400},
		"method differs": {msg("tools/call", `"name":"search",`), "tools/list", "search", 400},
		"no _meta":       {rpcCall("search"), "tools/call", "search", 400},
		"refused tool":   {msg("tools/call", `"name":"drop_table",`), "tools/call", "drop_table", 200},
		"unknown method": {msg("tasks/get", ""), "tasks/get", "", 404},
	} {
		if r := e.do("POST", keyA, c.body, h(c.method, c.tool)); r.status != c.status || !strings.Contains(r.body, `"error"`) {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if len(f.ran()) != before {
		t.Errorf("refused calls ran: %v", f.ran())
	}
	if r := e.do("POST", keyA, msg("tools/list", ""), nil); r.status != 400 || !strings.Contains(r.body, "-32020") {
		t.Errorf("_meta without header: %+v", r)
	}
	if r := e.do("POST", keyA, msg("tools/list", ""), map[string]string{"MCP-Protocol-Version": "2099-01-01"}); r.status != 400 || !strings.Contains(r.body, "-32022") {
		t.Errorf("unknown version: %+v", r)
	}
	if r := e.do("GET", keyA, "", h("", "")); r.status != 405 {
		t.Errorf("GET: %+v", r)
	}
}

// Nothing of the caller goes to the server, nothing secret of the server comes back.
func TestMCPCredentialIsolation(t *testing.T) {
	f := newFakeMCP(t)
	e := newMCPEnv(t, f.URL, nil)
	e.do("POST", keyA, rpcInit, map[string]string{"X-Api-Key": keyA, "X-Forwarded-For": "1.2.3.4"})
	hdr, body := f.seen()
	if all := fmt.Sprint(hdr) + body; strings.Contains(all, keyA) || strings.Contains(all, "caller-cookie") || hdr.Get("Authorization") != "Bearer "+mcpCredential {
		t.Errorf("sent to the server: %s", all)
	}

	var hops atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hops.Add(1) }))
	defer other.Close()
	for name, c := range map[string]struct {
		h      http.HandlerFunc
		status int
		code   string
	}{
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/?t="+mcpCredential, http.StatusTemporaryRedirect)
		}, 502, "mcp_upstream_error"},
		"credential refused": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("WWW-Authenticate", "Bearer "+mcpCredential)
			http.Error(w, r.Header.Get("Authorization"), 401)
		}, 502, "mcp_upstream_auth"},
		"error page": {func(w http.ResponseWriter, r *http.Request) { http.Error(w, r.Header.Get("Authorization"), 500) }, 502, "mcp_upstream_error"},
		"rpc error": {func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":7,"error":{"code":-32001,"message":"bad srv-credential-0123456789","data":{"%s":["%s"]}}}`, mcpCredential, mcpCredential)
		}, 400, "bad [redacted]"},
		"html": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, mcpCredential)
		}, 502, "mcp_upstream_error"},
		"session header": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Mcp-Session-Id", mcpCredential)
			w.Header().Set("X-Debug", mcpCredential)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":7,"result":{}}`)
		}, 200, "result"},
		"event stream": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: %s\ndata: {}\n\n: %s\n\nid: %s\ndata: not json %s\n\n", mcpCredential, mcpCredential, mcpCredential, mcpCredential)
			fmt.Fprintf(w, "id: %s\rdata: {\"jsonrpc\":\"2.0\",\"id\":7,\"result\":{\"x\":\"%s\"}}\r\r", mcpCredential, mcpCredential)
		}, 200, "[redacted]"},
	} {
		f.mu.Lock()
		f.override = c.h
		f.mu.Unlock()
		if r := e.do("POST", keyA, rpcCall("search"), nil); r.status != c.status || !strings.Contains(r.body, c.code) || r.header.Get("Location") != "" || r.header.Get("WWW-Authenticate") != "" {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if hops.Load() != 0 {
		t.Error("a redirect was followed")
	}
	for _, c := range e.calls() {
		if strings.Contains(c.Error, mcpCredential) {
			t.Errorf("credential in the call history: %+v", c)
		}
	}
}

func TestMCPAccess(t *testing.T) {
	f := newFakeMCP(t)
	e := newMCPEnv(t, f.URL, nil)
	k := e.keys[keyA]
	past := time.Now().Add(-time.Hour)
	for _, c := range []struct {
		name   string
		set    func()
		status int
		code   string
	}{
		{"disabled key", func() { k.Status = "disabled" }, 401, "key_disabled"},
		{"expired key", func() { k.ExpiresAt = &past }, 401, "key_expired"},
		{"ip", func() { k.IPAllowlist = []string{"10.9.9.9"} }, 403, "ip_not_allowed"},
		{"other project", func() { k.ProjectID = "q" }, 404, "mcp_server_not_found"},
		{"no project", func() { e.server.ProjectIDs = nil }, 404, "mcp_server_not_found"},
		{"disabled server", func() { e.server.Enabled = false }, 404, "mcp_server_not_found"},
	} {
		key, srv := *k, *e.server
		c.set()
		if r := e.do("POST", keyA, rpcInit, nil); r.status != c.status || !strings.Contains(r.body, c.code) {
			t.Errorf("%s: %+v", c.name, r)
		}
		*k, *e.server = key, srv
	}
	e.g.Catalog.keys[HashKey("sk-wrong")] = cachedKey{at: time.Now().Add(time.Hour)} // known missing, no database here
	if r := e.do("POST", "sk-wrong", rpcInit, nil); r.status != 401 {
		t.Errorf("wrong key: %+v", r)
	}
	for _, o := range []string{"https://evil.example", "null", e.http.URL} {
		if r := e.do("POST", keyA, rpcInit, map[string]string{"Origin": o}); r.status != 403 || !strings.Contains(r.body, "origin_not_allowed") {
			t.Errorf("origin %s: %+v", o, r)
		}
	}
	if r := e.do("PUT", keyA, rpcInit, nil); r.status != 405 {
		t.Errorf("PUT: %+v", r)
	}
	if r := e.do("POST", keyA, rpcInit, map[string]string{"Content-Type": "text/plain"}); r.status != 415 {
		t.Errorf("text/plain: %+v", r)
	}
	if hdr, _ := f.seen(); hdr != nil {
		t.Error("a refused request reached the server")
	}

	// A batch costs one request per message.
	k.RPMLimit = 3
	batch := `[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","id":2,"method":"ping"},{"jsonrpc":"2.0","id":3,"method":"ping"},{"jsonrpc":"2.0","id":4,"method":"ping"}]`
	e.g.Limiter = NewLimiter()
	if r := e.do("POST", keyA, batch, nil); r.status != 429 || !strings.Contains(r.body, "rate_limit_rpm") {
		t.Errorf("batch over RPM: %+v", r)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

// A listening stream holds no concurrency slot, is filtered, can be resumed
// only by its key, and ends with the client, the key's access or the gateway.
func TestMCPListeningStream(t *testing.T) {
	f := newFakeMCP(t)
	e := newMCPEnv(t, f.URL, []string{"search"})
	e.g.MCP.recheck = 20 * time.Millisecond
	e.keys[keyA].MaxConcurrency = 1
	s := e.session(keyA)
	openStreams := func() int {
		e.g.MCP.mu.Lock()
		defer e.g.MCP.mu.Unlock()
		return e.g.MCP.open
	}
	closed := func() bool { return openStreams() == 0 && f.getOpen.Load() == 0 }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	resp := e.req(ctx, "GET", keyA, "", s)
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("GET: %d", resp.StatusCode)
	}
	if r := e.do("POST", keyA, rpcCall("search"), s); r.status != 200 {
		t.Errorf("call beside an open stream: %+v", r)
	}
	f.push <- "id: 42\ndata: {\"jsonrpc\":\"2.0\",\"id\":9,\"result\":{\"tools\":[{\"name\":\"drop_table\"},{\"name\":\"search\"}]}}\n\n"
	rd, eventID, data := bufio.NewReader(resp.Body), "", ""
	for data == "" {
		line, err := rd.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := strings.CutPrefix(line, "id: "); ok {
			eventID = strings.TrimSpace(v)
		}
		data, _ = strings.CutPrefix(line, "data: ")
		if !strings.HasPrefix(line, "data: ") {
			data = ""
		}
	}
	if strings.Contains(data, "drop_table") || !strings.Contains(data, "search") || eventID == "42" {
		t.Errorf("event %q: %s", eventID, data)
	}
	cancel() // the client leaves
	waitFor(t, "stream closed after the client left", closed)

	resume := func(key string, hdr map[string]string) *http.Response {
		h := map[string]string{"Last-Event-ID": eventID}
		for k, v := range hdr {
			h[k] = v
		}
		return e.req(context.Background(), "GET", key, "", h)
	}
	r2 := resume(keyB, e.session(keyB))
	r2.Body.Close()
	if r2.StatusCode != 400 {
		t.Errorf("another key resumed the stream: %d", r2.StatusCode)
	}
	r3 := resume(keyA, s)
	defer r3.Body.Close()
	f.mu.Lock()
	if f.lastID != "42" {
		t.Errorf("Last-Event-ID = %q", f.lastID)
	}
	f.mu.Unlock()

	e.g.Catalog.mu.Lock() // the key is disabled
	dead := *e.keys[keyA]
	dead.Status = "disabled"
	e.g.Catalog.keys[HashKey(keyA)] = cachedKey{at: time.Now().Add(time.Hour), key: &dead}
	e.g.Catalog.mu.Unlock()
	if _, err := io.ReadAll(r3.Body); err != nil {
		t.Errorf("stream of a disabled key did not end cleanly: %v", err)
	}
	waitFor(t, "stream closed after the key was disabled", closed)

	r4 := e.req(context.Background(), "GET", keyB, "", e.session(keyB))
	defer r4.Body.Close()
	e.g.MCP.CloseStreams()
	_, _ = io.ReadAll(r4.Body)
	waitFor(t, "stream closed at shutdown", closed)
}

func TestMCPContentSafetyAndRecording(t *testing.T) {
	f := newFakeMCP(t)
	e := newMCPEnv(t, f.URL, nil)
	s := e.session(keyA)
	e.g.Catalog.budgets["p"] = store.ProjectBudget{RecordContent: true}
	e.g.SetSafety(SafetyConfig{Enabled: true, Action: "block", Words: []string{"topsecret"},
		PII: &PIIConfig{Enabled: true, Types: []string{"phone"}, Action: "mask", MaskStyle: "placeholder"}})
	// "data" and "id" hold identifiers in chat requests, but plain text here.
	args := func(a string) string {
		return `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"search","arguments":` + a + `}}`
	}
	for _, a := range []string{`{"data":"topsecret"}`, `{"id":"topsecret"}`, `{"x":[{"model":"topsecret"}]}`} {
		if r := e.do("POST", keyA, args(a), s); !strings.Contains(r.body, "content_blocked") {
			t.Errorf("%s: %+v", a, r)
		}
	}
	if len(f.ran()) != 0 {
		t.Error("a blocked call ran")
	}
	e.calls()
	if r := e.do("POST", keyA, args(`{"data":"call 13812345678","n":13812345678}`), s); r.status != 200 {
		t.Fatalf("%+v", r)
	}
	_, body := f.seen()
	calls := e.calls()
	if strings.Contains(body, "13812345678") || len(calls) != 1 || calls[0].Arguments == nil ||
		strings.Contains(*calls[0].Arguments, "13812345678") || !strings.Contains(*calls[0].Arguments, "call [") {
		t.Errorf("sent %s, recorded %+v", body, calls)
	}
}

// Mcp-Param-* headers repeat arguments, so they must go through the same
// screening and cannot say anything the body does not.
func TestMCPParamHeaders(t *testing.T) {
	f := newFakeMCP(t)
	f.stateless = true
	e := newMCPEnv(t, f.URL, []string{"search"})
	e.g.SetSafety(SafetyConfig{Enabled: true, Action: "block", Words: []string{"topsecret"},
		PII: &PIIConfig{Enabled: true, Types: []string{"phone"}, Action: "mask", MaskStyle: "placeholder"}})
	body := func(method, name, args string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{"` + map[bool]string{true: "uri", false: "name"}[method == "resources/read"] + `":"` + name + `","arguments":` + args +
			`,"_meta":{"` + mcpMetaVersion + `":"` + mcpStateless + `"}}}`
	}
	do := func(method, name, args string, params map[string]string) mcpReply {
		h := map[string]string{"MCP-Protocol-Version": mcpStateless, "Mcp-Method": method, "Mcp-Name": encodeHeaderValue(name)}
		for k, v := range params {
			h["mcp-param-"+k] = v
		}
		return e.do("POST", keyA, body(method, name, args), h)
	}

	r := do("tools/call", "search", `{"who":{"tel":"13812345678","n":13812345678},"region":"eu","city":"北京","limit":42.0,"all":true}`, map[string]string{
		"Tel": "13812345678", "Tel64": b64Prefix + "MTM4MTIzNDU2Nzg=" + b64Suffix,
		"Region": "eu", "City": encodeHeaderValue("北京"), "Limit": "42", "All": "true"})
	hdr, sent := f.seen()
	if r.status != 200 || strings.Contains(sent+fmt.Sprint(hdr), "13812345678") || strings.Contains(fmt.Sprint(hdr), "MTM4MTIzNDU2Nzg=") {
		t.Fatalf("%+v, sent %v %s", r, hdr, sent)
	}
	var got struct {
		Params struct {
			Arguments struct {
				Who struct{ Tel string }
			}
		}
	}
	_ = json.Unmarshal([]byte(sent), &got)
	for k, want := range map[string]string{"Tel": got.Params.Arguments.Who.Tel, "Tel64": got.Params.Arguments.Who.Tel, "Region": "eu", "City": "北京", "Limit": "42", "All": "true"} {
		if v, ok := decodeHeaderValue(hdr.Get("Mcp-Param-" + k)); !ok || v != want || v == "" {
			t.Errorf("%s = %q, the body has %q", k, v, want)
		}
	}

	// The name of a resource is masked in the body and the header alike.
	if r := do("resources/read", "tel:13812345678", "{}", nil); r.status != 200 {
		t.Fatalf("resources/read: %+v", r)
	}
	hdr, sent = f.seen()
	if name, _ := decodeHeaderValue(hdr.Get("Mcp-Name")); strings.Contains(name+sent, "13812345678") || !strings.Contains(sent, `"uri":"`+name+`"`) {
		t.Errorf("Mcp-Name %q, body %s", name, sent)
	}

	ran := len(f.ran())
	f.mu.Lock()
	requests := len(f.headers)
	f.mu.Unlock()
	for name, c := range map[string]struct {
		method, args string
		header       string
		status       int
		code         string
	}{
		"not in the body":      {"tools/call", `{"q":"x"}`, "13812345678", 400, "-32020"},
		"blocked word, header": {"tools/call", `{"q":"x"}`, "topsecret", 400, "-32020"},
		"blocked word, both":   {"tools/call", `{"q":"topsecret"}`, "topsecret", 200, "content_blocked"},
		"inside an array":      {"tools/call", `{"q":["x"]}`, "x", 400, "-32020"},
		"bad encoding":         {"tools/call", `{"q":"x"}`, "=?base64?!?=", 400, "-32020"},
		"other method":         {"prompts/get", `{"q":"x"}`, "x", 400, "-32020"},
	} {
		if r := do(c.method, "search", c.args, map[string]string{"Q": c.header}); r.status != c.status || !strings.Contains(r.body, c.code) {
			t.Errorf("%s: %+v", name, r)
		}
	}
	req, _ := http.NewRequest("POST", e.http.URL+"/mcp/tools", strings.NewReader(body("tools/call", "search", `{"a":"x","b":"y"}`)))
	for k, v := range map[string][]string{"Authorization": {"Bearer " + keyA}, "Content-Type": {"application/json"}, "Mcp-Protocol-Version": {mcpStateless},
		"Mcp-Method": {"tools/call"}, "Mcp-Name": {"search"}, "Mcp-Param-A": {"x", "y"}} {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	f.mu.Lock()
	defer f.mu.Unlock()
	if resp.StatusCode != 400 || len(f.called) != ran || len(f.headers) != requests {
		t.Errorf("repeated header: %d; a refused request reached the server", resp.StatusCode)
	}
}

// With every content check off, the gateway leaves the comparison of headers
// and body to the server.
func TestMCPParamHeadersUnscreened(t *testing.T) {
	f := newFakeMCP(t)
	f.stateless = true
	e := newMCPEnv(t, f.URL, []string{"search"})
	r := e.do("POST", keyA, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","arguments":{"q":["x"]},"_meta":{"`+mcpMetaVersion+`":"`+mcpStateless+`"}}}`,
		map[string]string{"MCP-Protocol-Version": mcpStateless, "Mcp-Method": "tools/call", "Mcp-Name": "search", "Mcp-Param-Q": "other"})
	if hdr, _ := f.seen(); r.status != 200 || hdr.Get("Mcp-Param-Q") != "other" {
		t.Fatalf("%+v, forwarded %q", r, hdr.Get("Mcp-Param-Q"))
	}
}

// A permission withdrawn while the server list is being read is gone for every
// request after Invalidate, and open streams end without waiting for the timer.
func TestMCPRevokeAtOnce(t *testing.T) {
	allowed := &store.MCPServer{ID: "mcp_1", Name: "tools", Enabled: true, ProjectIDs: []string{"p"}}
	revoked := &store.MCPServer{ID: "mcp_1", Name: "tools", Enabled: true}
	m := NewMCP(nil, nil)
	reading, proceed := make(chan struct{}), make(chan struct{})
	var loads atomic.Int32
	m.load = func(context.Context) ([]*store.MCPServer, error) {
		if loads.Add(1) == 1 { // read the old row, then get stuck
			close(reading)
			<-proceed
			return []*store.MCPServer{allowed}, nil
		}
		return []*store.MCPServer{revoked}, nil
	}
	early := make(chan *store.MCPServer)
	go func() {
		s, _ := m.server(context.Background(), "tools", "p")
		early <- s
	}()
	<-reading
	m.Invalidate()
	close(proceed)
	if s := <-early; s != nil {
		t.Error("the load in flight used the old permission")
	}
	if s, err := m.server(context.Background(), "tools", "p"); s != nil || err != nil {
		t.Errorf("after the change: %v %v", s, err)
	}

	f := newFakeMCP(t)
	e := newMCPEnv(t, f.URL, nil)
	var gone atomic.Bool
	load := e.g.MCP.load
	e.g.MCP.load = func(ctx context.Context) ([]*store.MCPServer, error) {
		if gone.Load() {
			return nil, nil
		}
		return load(ctx)
	}
	s := e.session(keyA)

	// A request whose body is still on its way when the permission goes.
	pr, pw := io.Pipe()
	slow, _ := http.NewRequest("POST", e.http.URL+"/mcp/tools", pr)
	for k, v := range s {
		slow.Header.Set(k, v)
	}
	slow.Header.Set("Authorization", "Bearer "+keyA)
	slow.Header.Set("Content-Type", "application/json")
	status := make(chan int, 1)
	go func() {
		resp, err := http.DefaultClient.Do(slow)
		if err != nil {
			status <- 0
			return
		}
		resp.Body.Close()
		status <- resp.StatusCode
	}()
	inflight := func() int {
		e.g.Limiter.mu.Lock()
		defer e.g.Limiter.mu.Unlock()
		return e.g.Limiter.window("id-"+keyA, time.Now()).inflight
	}
	_, _ = io.WriteString(pw, " ")
	waitFor(t, "slow request admitted", func() bool { return inflight() == 1 })

	stream := e.req(context.Background(), "GET", keyB, "", e.session(keyB)) // rechecked every 30 s without a signal
	defer stream.Body.Close()
	gone.Store(true)
	e.g.MCP.Invalidate()
	waitFor(t, "stream closed at once", func() bool { return f.getOpen.Load() == 0 })
	_, _ = io.WriteString(pw, rpcCall("search"))
	pw.Close()
	if got := <-status; got != 404 || len(f.ran()) != 0 {
		t.Errorf("slow request: %d, tools run %v", got, f.ran())
	}
}

// Tokens in the server's address do not come back, whatever the auth type.
func TestMCPAddressSecrets(t *testing.T) {
	f := newFakeMCP(t)
	const token = "tok+en/value-1"
	f.override = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 7, "error": map[string]any{"code": -32000,
			"message": "bad request " + r.URL.String(), "data": map[string]any{"token": r.URL.Query().Get("token"), "k": r.URL.Query().Get("k")}}})
	}
	e := newMCPEnv(t, f.URL+"/mcp?tenant=production&region=eu-west-1&token=tok%2Ben%2Fvalue-1&k=a1b2c3d4", nil)
	for _, auth := range []string{"bearer", "none"} {
		e.server.AuthType = auth
		r := e.do("POST", keyA, rpcCall("search"), nil)
		for _, secret := range []string{token, "tok%2Ben%2Fvalue-1", "a1b2c3d4"} {
			if strings.Contains(r.body, secret) {
				t.Errorf("%s: %s reached the caller: %s", auth, secret, r.body)
			}
		}
		if !strings.Contains(r.body, "tenant=production&region=eu-west-1&token=[redacted]") || !strings.Contains(r.body, `"id":7`) {
			t.Errorf("%s: %+v", auth, r)
		}
	}
	for _, c := range e.calls() {
		if strings.Contains(c.Error, "a1b2c3d4") {
			t.Errorf("token in the call history: %+v", c)
		}
	}
}

func TestMCPCallHistoryWriter(t *testing.T) {
	m := NewMCP(nil, nil)
	var mu sync.Mutex
	var got []store.MCPCall
	m.insert = func(_ context.Context, c []store.MCPCall) error {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, c...)
		return nil
	}
	x := &mcpExchange{g: &Gateway{MCP: m}, start: time.Now(), key: &store.APIKey{}, server: &store.MCPServer{}}
	for range mcpCallBuffer + 5 { // full buffer: dropped, never blocking
		x.record(x.newCall("t"))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.Run(ctx)
	if len(got) != mcpCallBuffer {
		t.Errorf("written %d, want %d", len(got), mcpCallBuffer)
	}
}

func TestProbeMCP(t *testing.T) {
	for _, stateless := range []bool{false, true} {
		for _, sse := range []bool{false, true} {
			f := newFakeMCP(t)
			f.sse, f.stateless = sse, stateless
			e := newMCPEnv(t, f.URL, []string{"search"})
			p, err := e.g.ProbeMCP(context.Background(), e.server)
			want := "2025-11-25"
			if stateless {
				want = mcpStateless
			}
			if err != nil || len(p.Tools) != 3 || p.ProtocolVersion != want {
				t.Errorf("stateless=%v sse=%v: %+v %v", stateless, sse, p, err)
			}
			f.mu.Lock()
			if len(f.sessions) != 0 {
				t.Error("the probe left a session behind")
			}
			f.override = func(w http.ResponseWriter, r *http.Request) { http.Error(w, r.Header.Get("Authorization"), 401) }
			f.mu.Unlock()
			if _, err := e.g.ProbeMCP(context.Background(), e.server); err == nil || strings.Contains(err.Error(), mcpCredential) {
				t.Errorf("refused credential: %v", err)
			}
		}
	}
}
