// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/keyvault"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// The MCP gateway: agents reach registered MCP servers at /mcp/{server} with
// their API key (Streamable HTTP transport, revisions 2024-11-05 to 2026-07-28).
//
//	mcp.go          servers, sessions, the request pipeline
//	mcp_message.go  JSON-RPC and SSE parsing, the tool allowlist, redaction
//	mcp_calls.go    the tool call history
//	mcp_probe.go    "test connection and list tools" for the console

const (
	// mcpCallTimeout bounds a POST, including a streamed reply.
	mcpCallTimeout = 30 * time.Minute
	// mcpStreamMax is how long a listening stream (GET, subscriptions/listen)
	// may stay open; clients reconnect.
	mcpStreamMax = time.Hour
	// Listening streams do not hold a concurrency slot of the key, so they
	// have their own caps. Every open client holds one per server.
	mcpStreamsPerKey = 200
	mcpStreamsTotal  = 2000
	mcpWriteTimeout  = 30 * time.Second // a client that stopped reading
	mcpMaxSessionID  = 1024
	// mcpRecheck is how often an open listening stream re-checks that the key
	// may still use the server.
	mcpRecheck = 30 * time.Second
)

// MCP is the state of the MCP gateway.
type MCP struct {
	box *keyvault.Box // opens server credentials; nil = unavailable
	// ids seals session and event ids. It is box when there is one, so
	// sessions survive a restart; otherwise a key of this process, and clients
	// get 404 for an old session and start a new one, as the spec asks.
	ids    *keyvault.Box
	load   func(context.Context) ([]*store.MCPServer, error)
	insert func(context.Context, []store.MCPCall) error
	calls  chan store.MCPCall

	closing   chan struct{}
	closeOnce sync.Once
	recheck   time.Duration // mcpRecheck, shorter in tests

	mu       sync.Mutex
	servers  map[string]*store.MCPServer // by name; nil = reload
	loadedAt time.Time
	changed  chan struct{}  // closed and replaced by Invalidate
	streams  map[string]int // open listening streams by key
	open     int
}

// NewMCP returns the MCP gateway; box is the vault that sealed the credentials.
func NewMCP(s *store.Store, box *keyvault.Box) *MCP {
	m := &MCP{box: box, ids: box, load: s.ListMCPServers, insert: s.InsertMCPCalls,
		calls: make(chan store.MCPCall, mcpCallBuffer), closing: make(chan struct{}), changed: make(chan struct{}),
		recheck: mcpRecheck, streams: map[string]int{}}
	if m.ids == nil {
		key := make([]byte, 32)
		_, _ = rand.Read(key)
		m.ids, _ = keyvault.New(key)
	}
	return m
}

// Invalidate makes the next request reload the servers, discards a load that
// is under way (it may have read the old rows), and has open streams check
// their access again. Call it after the change is committed.
func (m *MCP) Invalidate() {
	m.mu.Lock()
	m.servers = nil
	close(m.changed)
	m.changed = make(chan struct{})
	m.mu.Unlock()
}

// onChange returns a channel that is closed by the next Invalidate.
func (m *MCP) onChange() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changed
}

// CloseStreams ends every listening stream, so a shutdown does not wait for them.
func (m *MCP) CloseStreams() { m.closeOnce.Do(func() { close(m.closing) }) }

// server returns an enabled server the project may use, nil otherwise.
func (m *MCP) server(ctx context.Context, name, projectID string) (*store.MCPServer, error) {
	m.mu.Lock()
	servers := m.servers
	if time.Since(m.loadedAt) > catalogCacheTTL {
		servers = nil
	}
	for servers == nil {
		changed := m.changed
		m.mu.Unlock()
		list, err := m.load(ctx)
		if err != nil {
			return nil, err
		}
		m.mu.Lock()
		if changed != m.changed { // the list may predate the change: read again
			continue
		}
		servers = map[string]*store.MCPServer{}
		for _, s := range list {
			servers[s.Name] = s
		}
		m.servers, m.loadedAt = servers, time.Now()
	}
	m.mu.Unlock()
	s := servers[name]
	if s == nil || !s.Enabled || !slices.Contains(s.ProjectIDs, projectID) {
		return nil, nil
	}
	return s, nil
}

func (m *MCP) acquireStream(keyID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.open >= mcpStreamsTotal || m.streams[keyID] >= mcpStreamsPerKey {
		return false
	}
	m.open++
	m.streams[keyID]++
	return true
}

func (m *MCP) releaseStream(keyID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.open--
	if m.streams[keyID]--; m.streams[keyID] <= 0 {
		delete(m.streams, keyID)
	}
}

// MCPCredentialAAD binds a sealed credential to its server.
func MCPCredentialAAD(serverID string) string { return "mcp-credential:" + serverID }

// credential returns the header that authenticates the gateway to s ("" =
// none) and the strings that must never reach a caller, longest first.
func (m *MCP) credential(s *store.MCPServer) (header, value string, secrets []string, err error) {
	secrets = urlSecrets(s.URL)
	defer func() { slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) }) }()
	if s.AuthType == "none" || s.CredentialEnc == "" {
		return "", "", secrets, nil
	}
	if m.box == nil {
		return "", "", nil, errors.New("encryption key unavailable")
	}
	secret, err := m.box.Open(s.CredentialEnc, MCPCredentialAAD(s.ID))
	if err != nil {
		return "", "", nil, err
	}
	secrets = append(secrets, secret)
	if s.AuthType == "bearer" {
		return "Authorization", "Bearer " + secret, secrets, nil
	}
	// "Basic xxxx": a server may echo only the part after the scheme.
	if _, rest, ok := strings.Cut(secret, " "); ok && len(rest) >= 8 {
		secrets = append(secrets, rest)
	}
	return s.AuthHeader, secret, secrets, nil
}

func (g *Gateway) registerMCP(mux *http.ServeMux) {
	mux.HandleFunc("/mcp/{server}", g.serveMCP)
	mux.HandleFunc("/mcp/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, false, http.StatusNotFound, "invalid_request_error", "endpoint_not_found", "MCP servers are served at /mcp/{server}")
	})
}

// mcpExchange is one HTTP request to /mcp/{server}.
type mcpExchange struct {
	g         *Gateway
	w         http.ResponseWriter
	r         *http.Request
	key       *store.APIKey
	ip        string
	requestID string
	start     time.Time
	server    *store.MCPServer
	version   string // MCP-Protocol-Version of the client, "" = not sent
	stateless bool
	session   string   // the server's session id, unsealed
	secrets   []string // the server's credential and tokens in its address
	// paramHeaders are the Mcp-Param-* headers, rebuilt from the screened arguments.
	paramHeaders http.Header
	// releaseSlot frees the key's concurrency slot; calling it again does nothing.
	releaseSlot func()
	pending     map[string]*mcpCall // unanswered requests by id; nil call = not a tools/call
}

func (g *Gateway) serveMCP(w http.ResponseWriter, r *http.Request) {
	x := &mcpExchange{g: g, w: w, r: r, start: time.Now(), ip: g.clientIP(r), requestID: newRequestID(), pending: map[string]*mcpCall{}}
	w.Header().Set("X-Request-Id", x.requestID)
	if g.MCP == nil {
		x.reject(http.StatusNotFound, "invalid_request_error", "endpoint_not_found", "the MCP gateway is not available")
		return
	}
	// Browsers send Origin, agents do not. Comparing it with Host would not
	// stop DNS rebinding (both carry the attacker's name), so any is refused.
	if len(r.Header.Values("Origin")) > 0 {
		x.reject(http.StatusForbidden, "permission_error", "origin_not_allowed", "requests from web pages are not allowed")
		return
	}
	if x.key = g.lookupKey(w, r, false); x.key == nil {
		return
	}
	k := x.key
	if status, typ, code, msg := g.keyDenial(k, x.ip, x.start); status != 0 {
		x.reject(status, typ, code, msg)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodGet && r.Method != http.MethodDelete {
		x.methodNotAllowed("POST, GET, DELETE")
		return
	}
	if !x.admit(k.MaxConcurrency) {
		return
	}
	x.releaseSlot = sync.OnceFunc(func() { g.Limiter.Release(k.ID, 0, time.Now()) })
	defer x.releaseSlot()

	if !x.findServer() {
		return
	}
	if r.Method == http.MethodPost {
		x.post()
		return
	}

	// GET and DELETE exist only in the revisions with sessions.
	var verr *rpcError
	if x.version, verr = headerVersion(r.Header); verr != nil {
		x.writeJSON(http.StatusBadRequest, verr.reply(nil))
		return
	}
	if x.version == mcpStateless {
		x.methodNotAllowed("POST")
		return
	}
	if !x.openSession() {
		return
	}
	if r.Method == http.MethodGet {
		x.listen()
	} else {
		x.endSession()
	}
}

// findServer looks up the server named in the path, if the key may use it.
func (x *mcpExchange) findServer() bool {
	var err error
	if x.server, err = x.g.MCP.server(x.r.Context(), x.r.PathValue("server"), x.key.ProjectID); err != nil {
		slog.ErrorContext(x.r.Context(), "mcp servers", "err", err)
		x.reject(http.StatusInternalServerError, "server_error", "internal", "internal error")
		return false
	}
	if x.server == nil { // the same answer for unknown, disabled and not allowed
		x.reject(http.StatusNotFound, "invalid_request_error", "mcp_server_not_found",
			"this MCP server does not exist or is not available to the API key's project")
		return false
	}
	return true
}

// admit counts one request against the key's RPM and takes a concurrency slot.
func (x *mcpExchange) admit(concurrency int) bool {
	d := x.g.Limiter.Acquire(x.key.ID, x.key.RPMLimit, 0, concurrency, x.start) // no TPM: tool calls have no tokens
	if d == DenyNone {
		return true
	}
	msg := map[Denial]string{DenyRPM: "requests per minute limit reached", DenyConcurrency: "concurrency limit reached"}[d]
	x.reject(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_"+string(d), msg)
	return false
}

// ---------- sessions ----------

// idScope binds sealed ids to the key and the server (and its address).
func (x *mcpExchange) idScope(kind string) string {
	return strings.Join([]string{kind, x.key.ID, x.server.ID, x.server.URL}, "\x00")
}

func (x *mcpExchange) sealEventID(id string) string {
	return x.g.MCP.ids.Seal(id, x.idScope("mcp-event")+"\x00"+x.session)
}

// openSession unseals the client's session id. An id of another key, another
// server or an earlier process is answered with 404: the client then starts a
// new session.
func (x *mcpExchange) openSession() bool {
	sealed := x.r.Header.Get("Mcp-Session-Id")
	if sealed == "" {
		return true
	}
	id, err := x.g.MCP.ids.Open(sealed, x.idScope("mcp-session"))
	if err != nil {
		x.reject(http.StatusNotFound, "invalid_request_error", "mcp_session_not_found", "unknown MCP session, start a new one")
		return false
	}
	x.session = id
	return true
}

func (x *mcpExchange) endSession() {
	ctx, cancel := context.WithTimeout(x.r.Context(), 30*time.Second)
	defer cancel()
	resp, ok := x.send(ctx, http.MethodDelete, nil, nil)
	if !ok {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		x.serverError(resp)
		return
	}
	x.w.WriteHeader(http.StatusNoContent)
}

// ---------- POST ----------

func (x *mcpExchange) post() {
	if mt, _, _ := mime.ParseMediaType(x.r.Header.Get("Content-Type")); mt != "application/json" {
		x.reject(http.StatusUnsupportedMediaType, "invalid_request_error", "bad_content_type", "Content-Type must be application/json")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(x.w, x.r.Body, mcpMaxMessage))
	if err != nil {
		x.reject(http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large", "request body too large")
		return
	}
	if !x.findServer() { // again: a slow body can outlive the permission
		return
	}
	msgs, batch, perr := parseMessages(raw)
	if perr == nil {
		x.stateless, perr = checkVersion(x.r.Header, msgs, batch)
	}
	if perr != nil {
		var id any
		if len(msgs) == 1 {
			id = msgs[0].id
		}
		x.writeJSON(http.StatusBadRequest, perr.reply(id))
		return
	}
	x.version = x.r.Header.Get("Mcp-Protocol-Version")
	if !x.stateless && !x.openSession() { // the stateless revision ignores session ids
		return
	}
	for range msgs[1:] { // a batch costs as many requests as it holds
		if !x.admit(0) {
			return
		}
		x.g.Limiter.Release(x.key.ID, 0, x.start)
	}

	defer x.finishCalls("error", "no result from the MCP server")
	if !x.checkMessages(msgs, batch) {
		return
	}
	body, err := encodeMessages(msgs, batch)
	if err != nil {
		x.reject(http.StatusBadRequest, "invalid_request_error", "invalid_json", "request cannot be encoded")
		return
	}

	ctx, cancel := context.WithTimeout(x.r.Context(), mcpCallTimeout)
	defer cancel()
	listening := msgs[0].isRequest() && msgs[0].method == "subscriptions/listen"
	if listening {
		var ok bool
		if ctx, ok = x.startStream(ctx); !ok {
			return
		}
		defer x.g.MCP.releaseStream(x.key.ID)
	}
	resp, ok := x.send(ctx, http.MethodPost, body, msgs)
	if !ok {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		x.serverError(resp)
		return
	}
	if !x.stateless && slices.ContainsFunc(msgs, func(m *mcpMessage) bool { return m.method == "initialize" }) {
		if id := resp.Header.Get("Mcp-Session-Id"); id != "" && len(id) <= mcpMaxSessionID {
			x.w.Header().Set("Mcp-Session-Id", x.g.MCP.ids.Seal(id, x.idScope("mcp-session")))
		}
	}
	if len(x.pending) == 0 { // notifications and responses only
		x.w.WriteHeader(http.StatusAccepted)
		return
	}
	switch mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt {
	case "text/event-stream":
		x.relayEvents(resp.Body, !listening)
	case "application/json":
		x.relayJSON(resp.Body)
	default:
		x.fail("mcp_upstream_error", "the MCP server answered with an unexpected content type")
	}
}

// checkMessages applies the method list, the tool allowlist and content safety.
// When a message is refused nothing is forwarded, and it answers the client.
func (x *mcpExchange) checkMessages(msgs []*mcpMessage, batch bool) bool {
	var refused *rpcError
	refusedID := ""
	refuse := func(m *mcpMessage, e *rpcError) {
		if refused == nil {
			refused, refusedID = e, m.idKey()
		}
	}
	for _, m := range msgs {
		if !m.isRequest() {
			// A request sent without an id would still be executed by some servers.
			if !m.isResponse() && !strings.HasPrefix(m.method, "notifications/") {
				refuse(m, rpcErrorf(rpcInvalidRequest, "%q needs an id", truncate(m.method, 100)))
			}
			continue
		}
		if _, dup := x.pending[m.idKey()]; dup {
			refuse(m, rpcErrorf(rpcInvalidRequest, "duplicate id in batch"))
		}
		x.pending[m.idKey()] = nil
		if !mcpMethods[m.method] {
			refuse(m, rpcErrorf(rpcMethodNotFound, "Method not found: %s", truncate(m.method, 100)))
		}
		dropTasks(m.params["capabilities"])
		if meta, ok := m.params["_meta"].(map[string]any); ok {
			dropTasks(meta[mcpMetaCaps])
		}
		if m.method != "tools/call" {
			continue
		}
		delete(m.params, "task")
		tool, _ := m.params["name"].(string)
		x.pending[m.idKey()] = x.newCall(tool)
		switch {
		case tool == "":
			refuse(m, rpcErrorf(rpcInvalidParams, "params.name must be the name of a tool"))
		case x.server.AllowedTools != nil && !slices.Contains(x.server.AllowedTools, tool):
			refuse(m, &rpcError{rpcInvalidParams, "Unknown tool: " + truncate(tool, 100), map[string]any{"code": "mcp_tool_not_allowed"}})
		}
	}
	if refused == nil {
		var mirrored []string
		// Without a content check there is nothing to hide: the headers pass as
		// they are, and the server compares them with the body.
		screened := x.stateless && x.g.safety.Load() != nil
		if x.stateless && !screened {
			x.paramHeaders = rawParamHeaders(x.r.Header)
		}
		if screened {
			mirrored = argumentValues(msgs[0])
			refused = checkParamHeaders(x.r.Header, mirrored)
		}
		// Content screening of what the caller sends to a tool (guard.go).
		if refused == nil {
			refused = x.screenMCP(msgs)
		}
		if refused == nil && screened {
			x.paramHeaders = paramHeaders(x.r.Header, mirrored, argumentValues(msgs[0]))
		}
	}
	if refused == nil {
		x.captureArguments(msgs)
		return true
	}

	x.finishCalls("denied", refused.message)
	status, replies := http.StatusOK, []any{}
	for _, m := range msgs {
		if !m.isRequest() {
			continue
		}
		e := refused
		if refusedID != "" && m.idKey() != refusedID {
			e = rpcErrorf(rpcRefused, "not executed: another message of the batch was refused")
		}
		replies = append(replies, e.reply(m.id))
	}
	if x.stateless && refused.code == rpcMethodNotFound {
		status = http.StatusNotFound // required by the stateless revision
	}
	if refused.code == rpcHeaderMismatch {
		status = http.StatusBadRequest // likewise
	}
	switch {
	case len(replies) == 0:
		x.writeJSON(http.StatusBadRequest, refused.reply(nil))
	case batch:
		x.writeJSON(status, replies)
	default:
		x.writeJSON(status, replies[0])
	}
	return false
}

// screenMCP applies content safety to everything the caller passes to a tool
// or prompt: call arguments and answers to the server's questions. Unlike a
// chat request these have no structural fields, so each value is screened
// whatever its key is called, numbers included.
func (x *mcpExchange) screenMCP(msgs []*mcpMessage) *rpcError {
	if x.g.safety.Load() == nil {
		return nil
	}
	var texts []any
	var put []func(string)
	var walk func(v any, set func(any))
	walk = func(v any, set func(any)) {
		switch tv := v.(type) {
		case string, json.Number:
			s, isString := tv.(string)
			if !isString {
				s = tv.(json.Number).String()
			}
			texts = append(texts, s)
			put = append(put, func(masked string) {
				if masked != s {
					set(masked)
				}
			})
		case []any:
			for i, e := range tv {
				walk(e, func(n any) { tv[i] = n })
			}
		case map[string]any:
			for k, e := range tv {
				walk(e, func(n any) { tv[k] = n })
			}
		}
	}
	for _, m := range msgs {
		for _, field := range []string{"arguments", "argument", "inputResponses", "uri"} {
			walk(m.params[field], func(n any) { m.params[field] = n })
		}
		walk(m.result, func(n any) { m.result = n })
	}
	body := map[string]any{"texts": texts}
	scr := x.g.ScreenBody(x.r.Context(), x.key.ProjectID, "mcp:"+x.server.Name, body)
	if scr.PIIMasked > 0 {
		x.w.Header().Set("X-PII-Masked", strconv.Itoa(scr.PIIMasked))
	}
	if scr.Blocked() {
		return &rpcError{rpcRefused, scr.Reason, map[string]any{"code": scr.Code}}
	}
	for i, t := range texts {
		put[i](t.(string))
	}
	return nil
}

// ---------- the server side ----------

// mcpClient never follows redirects: one would carry the credential elsewhere.
func (g *Gateway) mcpClient() *http.Client {
	return &http.Client{Transport: g.HTTP.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// send makes the request to the server. Its headers are built from scratch, so
// nothing of the caller's (API key, cookies) goes along. On failure it answers
// the client and returns false.
func (x *mcpExchange) send(ctx context.Context, method string, body []byte, msgs []*mcpMessage) (*http.Response, bool) {
	header, value, secrets, err := x.g.MCP.credential(x.server)
	if err != nil {
		slog.ErrorContext(ctx, "mcp credential", "server", x.server.Name, "err", err)
		x.fail("mcp_upstream_auth", "the gateway cannot read this server's credential, contact your administrator")
		return nil, false
	}
	x.secrets = secrets
	req, err := http.NewRequestWithContext(ctx, method, x.server.URL, bytes.NewReader(body))
	if err != nil {
		x.fail("mcp_upstream_error", "the MCP server address is invalid")
		return nil, false
	}
	h := req.Header
	h.Set("User-Agent", "RST-AI-Fabric")
	switch method {
	case http.MethodPost:
		h.Set("Content-Type", "application/json")
		h.Set("Accept", "application/json, text/event-stream")
	case http.MethodGet:
		h.Set("Accept", "text/event-stream")
	}
	if x.version != "" {
		h.Set("Mcp-Protocol-Version", x.version)
	}
	if x.session != "" {
		h.Set("Mcp-Session-Id", x.session)
	}
	if x.stateless {
		h.Set("Mcp-Method", msgs[0].method)
		if name, ok := msgs[0].headerName(); ok {
			h.Set("Mcp-Name", encodeHeaderValue(name))
		}
		maps.Copy(h, x.paramHeaders) // the server checks these against the body
	}
	if method == http.MethodGet {
		if sealed := x.r.Header.Get("Last-Event-ID"); sealed != "" {
			id, err := x.g.MCP.ids.Open(sealed, x.idScope("mcp-event")+"\x00"+x.session)
			if err != nil {
				x.reject(http.StatusBadRequest, "invalid_request_error", "mcp_session_not_found", "unknown Last-Event-ID")
				return nil, false
			}
			h.Set("Last-Event-ID", id)
		}
	}
	if header != "" {
		h.Set(header, value)
	}
	resp, err := x.g.mcpClient().Do(req)
	if err != nil {
		if x.r.Context().Err() != nil { // nobody is left to answer
			x.finishCalls("canceled", "client closed the request")
			return nil, false
		}
		slog.WarnContext(ctx, "mcp server failed", "server", x.server.Name, "err", withoutURL(err))
		x.fail("mcp_upstream_unavailable", "the MCP server is unreachable")
		return nil, false
	}
	return resp, true
}

// withoutURL drops the address from an HTTP client error: it can hold a token.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// serverError answers for a server reply other than 2xx. Only a JSON-RPC error
// is passed on; headers (Location, WWW-Authenticate) and other bodies are not.
func (x *mcpExchange) serverError(resp *http.Response) {
	slog.WarnContext(x.r.Context(), "mcp server error", "server", x.server.Name, "status", resp.StatusCode)
	status := resp.StatusCode
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusProxyAuthRequired {
		// Not the client's credential: a 401 would send it into an OAuth login.
		x.fail("mcp_upstream_auth", "the MCP server refused the gateway's credential, contact your administrator")
		return
	}
	if status >= 400 {
		if raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10)); err == nil {
			if v, err := decodeStrict(raw); err == nil {
				if m, err := parseMessage(v); err == nil && m.err != nil {
					out := x.filter(m)
					x.finishCalls("error", errorText(m))
					x.writeJSON(status, out)
					return
				}
			}
		}
	}
	msg := fmt.Sprintf("the MCP server returned HTTP %d", status)
	if status >= 300 && status < 400 {
		msg = "the MCP server answered with a redirect, which is not followed"
	}
	if status < 400 || status >= 500 {
		status = http.StatusBadGateway
	}
	x.finishCalls("error", msg)
	code := "mcp_upstream_error"
	if status == http.StatusNotFound && x.session != "" { // the server ended the session
		code, msg = "mcp_session_not_found", "unknown MCP session, start a new one"
	}
	x.reject(status, "server_error", code, msg)
}

func errorText(m *mcpMessage) string {
	s, _ := m.err["message"].(string)
	if s == "" {
		s = "error from the MCP server"
	}
	return s
}

// filter prepares a message from the server for the client and closes the
// request it answers.
func (x *mcpExchange) filter(m *mcpMessage) map[string]any {
	filterResult(m.result, x.server.AllowedTools)
	m.result = redact(m.result, x.secrets)
	if m.params != nil {
		m.params, _ = redact(m.params, x.secrets).(map[string]any)
	}
	if m.err != nil {
		m.err, _ = redact(m.err, x.secrets).(map[string]any)
	}
	if _, own := x.pending[m.idKey()]; !own || !m.isResponse() { // the caller chose its own ids
		m.id = redact(m.id, x.secrets)
	}
	m.method, _ = redact(m.method, x.secrets).(string)
	out := m.json()
	if m.isResponse() && m.id != nil {
		if c, ok := x.pending[m.idKey()]; ok {
			delete(x.pending, m.idKey())
			if c != nil {
				c.answered(m, out)
				x.record(c)
			}
		}
	}
	return out
}

func (x *mcpExchange) relayJSON(body io.Reader) {
	raw, err := io.ReadAll(io.LimitReader(body, mcpMaxMessage+1))
	if err != nil && x.r.Context().Err() != nil {
		x.finishCalls("canceled", "client closed the request")
		return
	}
	if err != nil || len(raw) > mcpMaxMessage {
		x.fail("mcp_upstream_error", "the MCP server's answer was cut off or is too large")
		return
	}
	msgs, batch, perr := parseMessages(raw)
	if perr != nil {
		slog.WarnContext(x.r.Context(), "mcp answer", "server", x.server.Name, "err", perr)
		x.fail("mcp_upstream_error", "the MCP server's answer is not a valid JSON-RPC message")
		return
	}
	if !batch {
		x.writeJSON(http.StatusOK, x.filter(msgs[0]))
		return
	}
	out := make([]any, len(msgs))
	for i, m := range msgs {
		out[i] = x.filter(m)
	}
	x.writeJSON(http.StatusOK, out)
}

// relayEvents passes a stream on, event by event. With untilAnswered it stops
// once every request of the POST has its response, so a server that leaves the
// stream open does not keep the key's concurrency slot.
func (x *mcpExchange) relayEvents(body io.Reader, untilAnswered bool) {
	h := x.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(x.w)
	defer rc.SetWriteDeadline(time.Time{}) // the connection may be reused
	write := func(b []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(mcpWriteTimeout))
		_, err := x.w.Write(b)
		if err == nil {
			err = rc.Flush()
		}
		return err == nil
	}
	x.w.WriteHeader(http.StatusOK)
	if !write(nil) {
		x.finishCalls("canceled", "client disconnected")
		return
	}
	events := newSSEReader(body)
	for {
		ev, err := events.next()
		if err != nil {
			switch {
			case x.r.Context().Err() != nil:
				x.finishCalls("canceled", "client disconnected")
			case !errors.Is(err, io.EOF):
				x.finishCalls("error", "stream from the MCP server was interrupted")
			}
			return
		}
		if !ev.comment && !x.filterEvent(ev) {
			continue
		}
		if !write(ev.bytes()) {
			x.finishCalls("canceled", "client disconnected")
			return
		}
		if untilAnswered && len(x.pending) == 0 {
			return
		}
	}
}

// filterEvent rewrites an event from the server; false = drop it.
func (x *mcpExchange) filterEvent(ev *sseEvent) bool {
	if ev.name != "" && ev.name != "message" {
		return false
	}
	if ev.hasID && ev.id != "" {
		ev.id = x.sealEventID(ev.id)
	}
	if len(bytes.TrimSpace(ev.data)) == 0 { // primes the client with an event id
		ev.data = nil
		return true
	}
	msgs, batch, perr := parseMessages(ev.data)
	if perr != nil {
		slog.WarnContext(x.r.Context(), "mcp event dropped", "server", x.server.Name, "err", perr)
		return false
	}
	for _, m := range msgs {
		x.filter(m)
	}
	var err error
	ev.data, err = encodeMessages(msgs, batch)
	return err == nil
}

// ---------- listening streams ----------

// listen serves GET: messages from the server outside any request.
func (x *mcpExchange) listen() {
	if a := x.r.Header.Get("Accept"); !strings.Contains(a, "text/event-stream") && !strings.Contains(a, "*/*") {
		x.reject(http.StatusNotAcceptable, "invalid_request_error", "bad_content_type", "Accept must include text/event-stream")
		return
	}
	ctx, cancel := context.WithCancel(x.r.Context())
	defer cancel()
	ctx, ok := x.startStream(ctx)
	if !ok {
		return
	}
	defer x.g.MCP.releaseStream(x.key.ID)
	resp, ok := x.send(ctx, http.MethodGet, nil, nil)
	if !ok {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusMethodNotAllowed { // the server has no such stream
		x.methodNotAllowed("POST, DELETE")
		return
	}
	if resp.StatusCode/100 != 2 {
		x.serverError(resp)
		return
	}
	if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt != "text/event-stream" {
		x.fail("mcp_upstream_error", "the MCP server answered with an unexpected content type")
		return
	}
	x.relayEvents(resp.Body, false)
}

// startStream trades the key's concurrency slot for a listening stream. The
// returned context ends with parent, after mcpStreamMax, at shutdown, or when
// the key loses access to the server. The caller cancels parent and calls
// releaseStream when ok.
func (x *mcpExchange) startStream(parent context.Context) (context.Context, bool) {
	if !x.g.MCP.acquireStream(x.key.ID) {
		x.reject(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_concurrency", "too many open MCP streams")
		return nil, false
	}
	x.releaseSlot()
	ctx, cancel := context.WithTimeout(parent, mcpStreamMax)
	go func() {
		defer cancel()
		t := time.NewTicker(x.g.MCP.recheck)
		defer t.Stop()
		changed := x.g.MCP.onChange()
		if !x.stillAllowed(ctx) { // a change just before onChange
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-x.g.MCP.closing:
				return
			case <-changed:
				changed = x.g.MCP.onChange()
			case <-t.C:
			}
			if !x.stillAllowed(ctx) {
				return
			}
		}
	}()
	return ctx, true
}

// stillAllowed repeats the access checks for an open stream. A failing
// database does not end it.
func (x *mcpExchange) stillAllowed(ctx context.Context) bool {
	k, err := x.g.Catalog.KeyByHash(ctx, HashKey(apiKeyFrom(x.r)))
	if err != nil {
		return true
	}
	if k == nil {
		return false
	}
	if status, _, _, _ := x.g.keyDenial(k, x.ip, time.Now()); status != 0 {
		return false
	}
	s, err := x.g.MCP.server(ctx, x.server.Name, k.ProjectID)
	return err != nil || s != nil && s.ID == x.server.ID
}

// ---------- answers ----------

// reject answers an HTTP-level refusal in the gateway's usual error format.
func (x *mcpExchange) reject(status int, typ, code, msg string) {
	if status == http.StatusTooManyRequests {
		x.w.Header().Set("Retry-After", "1")
	}
	writeError(x.w, false, status, typ, code, msg)
}

// fail ends the request because of the MCP server.
func (x *mcpExchange) fail(code, msg string) {
	x.finishCalls("error", code+": "+msg)
	x.reject(http.StatusBadGateway, "server_error", code, msg)
}

func (x *mcpExchange) methodNotAllowed(allow string) {
	x.w.Header().Set("Allow", allow)
	x.reject(http.StatusMethodNotAllowed, "invalid_request_error", "method_not_allowed", x.r.Method+" is not supported on this MCP endpoint")
}

func (x *mcpExchange) writeJSON(status int, v any) {
	b, err := marshalNoEscape(v)
	if err != nil {
		x.fail("mcp_upstream_error", "the MCP server's answer cannot be encoded")
		return
	}
	x.w.Header().Set("Content-Type", "application/json")
	x.w.Header().Set("Cache-Control", "no-store")
	x.w.WriteHeader(status)
	_, _ = x.w.Write(b)
}
