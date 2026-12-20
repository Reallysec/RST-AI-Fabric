// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MCP messages are parsed strictly and rebuilt from what was parsed: the tool
// allowlist decides on the same values the other side receives, whatever JSON
// parser it uses.

const (
	// mcpStateless is the first revision without sessions and handshake
	// (2026-07-28); every request carries its own version and metadata.
	mcpStateless = "2026-07-28"
	// mcpNoBatch is the revision that removed JSON-RPC batches.
	mcpNoBatch = "2025-06-18"

	mcpMetaVersion = "io.modelcontextprotocol/protocolVersion"
	mcpMetaCaps    = "io.modelcontextprotocol/clientCapabilities"
	mcpTasksExt    = "io.modelcontextprotocol/tasks"

	// mcpMaxMessage bounds one message, SSE event or request body.
	mcpMaxMessage = 16 << 20
	mcpMaxBatch   = 50
	mcpMaxDepth   = 200
)

// mcpVersions are the protocol revisions the gateway understands. Unknown ones
// are refused: their messages could carry tool calls it does not recognise.
var mcpVersions = []string{mcpStateless, "2025-11-25", mcpNoBatch, "2025-03-26", "2024-11-05"}

// mcpMethods are the client requests that are forwarded. Anything else is
// answered with "method not found", so an extension cannot reach a tool around
// the allowlist. Tasks (tasks/*) are left out on purpose: the server sees all
// callers as the gateway, so task ids and lists would cross API keys.
var mcpMethods = map[string]bool{
	"initialize": true, "ping": true, "server/discover": true, "subscriptions/listen": true,
	"tools/list": true, "tools/call": true,
	"resources/list": true, "resources/templates/list": true, "resources/read": true, "resources/subscribe": true, "resources/unsubscribe": true,
	"prompts/list": true, "prompts/get": true, "completion/complete": true, "logging/setLevel": true,
}

// JSON-RPC and MCP error codes.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcRefused        = -32000 // gateway policy; data.code says which
	rpcHeaderMismatch = -32020
	rpcBadVersion     = -32022
)

type rpcError struct {
	code    int
	message string
	data    map[string]any
}

func (e *rpcError) Error() string { return e.message }

func (e *rpcError) reply(id any) map[string]any {
	body := map[string]any{"code": e.code, "message": e.message}
	if e.data != nil {
		body["data"] = e.data
	}
	return map[string]any{"jsonrpc": "2.0", "id": id, "error": body}
}

func rpcErrorf(code int, format string, a ...any) *rpcError {
	return &rpcError{code: code, message: fmt.Sprintf(format, a...)}
}

// decodeStrict parses one JSON document, refusing duplicate object keys
// (parsers disagree on which one wins) and anything after the document.
func decodeStrict(b []byte) (any, error) {
	if !utf8.Valid(b) {
		return nil, errors.New("not valid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := strictValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after the JSON document")
	}
	return v, nil
}

func strictValue(dec *json.Decoder, depth int) (any, error) {
	if depth > mcpMaxDepth {
		return nil, errors.New("nested too deeply")
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		m := map[string]any{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			k := kt.(string) // the decoder only yields strings here
			if _, dup := m[k]; dup {
				return nil, errors.New("duplicate object key")
			}
			if m[k], err = strictValue(dec, depth+1); err != nil {
				return nil, err
			}
		}
		_, err = dec.Token()
		return m, err
	case json.Delim('['):
		a := []any{}
		for dec.More() {
			v, err := strictValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err = dec.Token()
		return a, err
	}
	return tok, nil
}

// mcpMessage is one JSON-RPC message holding only the fields JSON-RPC defines.
type mcpMessage struct {
	id     any // string or integer json.Number; nil = none
	method string
	params map[string]any
	result any
	err    map[string]any
}

func (m *mcpMessage) isRequest() bool  { return m.method != "" && m.id != nil }
func (m *mcpMessage) isResponse() bool { return m.method == "" }

// idKey identifies a request id; "1" and 1 are different ids.
func (m *mcpMessage) idKey() string {
	if s, ok := m.id.(string); ok {
		return "s" + s
	}
	return fmt.Sprintf("n%v", m.id)
}

func (m *mcpMessage) json() map[string]any {
	out := map[string]any{"jsonrpc": "2.0"}
	switch {
	case m.method != "":
		out["method"] = m.method
		if m.params != nil {
			out["params"] = m.params
		}
		if m.id != nil {
			out["id"] = m.id
		}
	case m.err != nil:
		out["id"], out["error"] = m.id, m.err
	default:
		out["id"], out["result"] = m.id, m.result
	}
	return out
}

// paramNames are the params the gateway or a server gives meaning to. A
// spelling that differs only in case is refused: a case-insensitive parser
// (Go's encoding/json) would read it as the real one.
var paramNames = []string{"name", "arguments", "_meta", "task", "uri", "inputResponses", "requestState", "protocolVersion", "capabilities"}

// parseMessage checks v and keeps only its JSON-RPC fields. Unknown envelope
// fields, such as a second "Method", are dropped.
func parseMessage(v any) (*mcpMessage, error) {
	o, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("a JSON-RPC message must be an object")
	}
	if o["jsonrpc"] != "2.0" {
		return nil, errors.New(`jsonrpc must be "2.0"`)
	}
	m := &mcpMessage{}
	switch id := o["id"].(type) {
	case nil:
	case string:
		m.id = id
	case json.Number:
		if strings.ContainsAny(id.String(), ".eE") {
			return nil, errors.New("id must be a string or an integer")
		}
		m.id = id
	default:
		return nil, errors.New("id must be a string or an integer")
	}
	result, hasResult := o["result"]
	if method, has := o["method"]; has {
		if m.method, _ = method.(string); m.method == "" {
			return nil, errors.New("method must be a non-empty string")
		}
		if _, nullID := o["id"]; nullID && m.id == nil {
			return nil, errors.New("id must not be null")
		}
		if hasResult || o["error"] != nil {
			return nil, errors.New("a message is either a request or a response")
		}
		if p := o["params"]; p != nil {
			if m.params, ok = p.(map[string]any); !ok {
				return nil, errors.New("params must be an object")
			}
		}
		for k := range m.params {
			for _, name := range paramNames {
				if k != name && strings.EqualFold(k, name) {
					return nil, fmt.Errorf("params has %q where %q is expected", truncate(k, 50), name)
				}
			}
		}
		return m, nil
	}
	if e, has := o["error"].(map[string]any); has && !hasResult {
		m.err = map[string]any{"code": e["code"], "message": e["message"]}
		if d, ok := e["data"]; ok {
			m.err["data"] = d
		}
		return m, nil
	}
	if !hasResult || m.id == nil {
		return nil, errors.New("not a JSON-RPC request, notification or response")
	}
	m.result = result
	return m, nil
}

// parseMessages parses a message or a batch.
func parseMessages(raw []byte) (msgs []*mcpMessage, batch bool, err *rpcError) {
	v, derr := decodeStrict(raw)
	if derr != nil {
		return nil, false, rpcErrorf(rpcParseError, "invalid JSON: %v", derr)
	}
	list, batch := v.([]any)
	if !batch {
		list = []any{v}
	}
	if len(list) == 0 || len(list) > mcpMaxBatch {
		return nil, batch, rpcErrorf(rpcInvalidRequest, "a batch must hold 1 to %d messages", mcpMaxBatch)
	}
	for _, x := range list {
		m, merr := parseMessage(x)
		if merr != nil {
			return nil, batch, rpcErrorf(rpcInvalidRequest, "%v", merr)
		}
		msgs = append(msgs, m)
	}
	return msgs, batch, nil
}

func encodeMessages(msgs []*mcpMessage, batch bool) ([]byte, error) {
	if !batch {
		return marshalNoEscape(msgs[0].json())
	}
	list := make([]any, len(msgs))
	for i, m := range msgs {
		list[i] = m.json()
	}
	return marshalNoEscape(list)
}

// metaVersion is the protocol version a stateless request declares in _meta.
func (m *mcpMessage) metaVersion() string {
	meta, _ := m.params["_meta"].(map[string]any)
	v, _ := meta[mcpMetaVersion].(string)
	return v
}

// headerName is the body value mirrored in the Mcp-Name header.
func (m *mcpMessage) headerName() (string, bool) {
	field := map[string]string{"tools/call": "name", "prompts/get": "name", "resources/read": "uri"}[m.method]
	s, _ := m.params[field].(string)
	return s, field != ""
}

// checkVersion applies the version rules of both protocol eras to a POST and
// reports whether it uses the stateless revision.
func checkVersion(h http.Header, msgs []*mcpMessage, batch bool) (stateless bool, _ *rpcError) {
	version, verr := headerVersion(h)
	if verr != nil {
		return false, verr
	}
	for _, m := range msgs {
		body := m.metaVersion()
		if body != "" || version == mcpStateless && m.isRequest() {
			if body != version {
				return false, rpcErrorf(rpcHeaderMismatch, "Header mismatch: MCP-Protocol-Version is %q but _meta declares %q", version, truncate(body, 40))
			}
			stateless = version == mcpStateless
		}
	}
	stateless = stateless || version == mcpStateless
	if batch && version >= mcpNoBatch {
		return false, rpcErrorf(rpcInvalidRequest, "JSON-RPC batches are not part of protocol version %s", version)
	}
	if !stateless || !msgs[0].isRequest() {
		return stateless, nil
	}
	if got := h.Get("Mcp-Method"); got != msgs[0].method {
		return false, rpcErrorf(rpcHeaderMismatch, "Header mismatch: Mcp-Method does not match the body")
	}
	if name, ok := msgs[0].headerName(); ok {
		if got, ok := decodeHeaderValue(h.Get("Mcp-Name")); !ok || got != name {
			return false, rpcErrorf(rpcHeaderMismatch, "Header mismatch: Mcp-Name does not match the body")
		}
	}
	return true, nil
}

// headerVersion reads MCP-Protocol-Version ("" when absent: 2025-03-26 and
// older clients do not send it).
func headerVersion(h http.Header) (string, *rpcError) {
	v := h.Get("Mcp-Protocol-Version")
	if v != "" && !slices.Contains(mcpVersions, v) || len(h.Values("Mcp-Protocol-Version")) > 1 {
		return "", &rpcError{rpcBadVersion, "Unsupported protocol version",
			map[string]any{"supported": mcpVersions, "requested": truncate(v, 40)}}
	}
	return v, nil
}

const b64Prefix, b64Suffix = "=?base64?", "?="

func decodeHeaderValue(v string) (string, bool) {
	if rest, ok := strings.CutPrefix(v, b64Prefix); ok && strings.HasSuffix(rest, b64Suffix) {
		b, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(rest, b64Suffix))
		return string(b), err == nil
	}
	return v, true
}

func encodeHeaderValue(v string) string {
	plain := strings.TrimSpace(v) == v && !strings.HasPrefix(v, b64Prefix)
	for i := 0; i < len(v) && plain; i++ {
		plain = v[i] >= 0x20 && v[i] <= 0x7e
	}
	if plain {
		return v
	}
	return b64Prefix + base64.StdEncoding.EncodeToString([]byte(v)) + b64Suffix
}

// Mcp-Param-{Name} headers repeat arguments of a tools/call (revision
// 2026-07-28). Which argument belongs to which header is declared in the tool's
// schema, which the gateway does not have. While content checks are on it requires instead that every such
// header carries the value of an argument the protocol lets a server mirror,
// and sends that value as it is after screening. So a header cannot hold
// anything that is not in the screened body.

const mcpParamPrefix = "Mcp-Param-"

// argumentValues lists the arguments of a tools/call that can be mirrored, in a
// fixed order: strings, numbers and booleans reached through objects only.
func argumentValues(m *mcpMessage) []string {
	if m.method != "tools/call" {
		return nil
	}
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch tv := v.(type) {
		case string:
			out = append(out, tv)
		case json.Number:
			out = append(out, decimalInteger(tv.String()))
		case bool:
			out = append(out, strconv.FormatBool(tv))
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(tv)) {
				walk(tv[k])
			}
		}
	}
	args, _ := m.params["arguments"].(map[string]any)
	walk(args)
	return out
}

// decimalInteger writes an integer such as 42.0 or 4.2e1 as 42, the form
// headers use; anything else is returned as it is.
func decimalInteger(s string) string {
	if f, err := strconv.ParseFloat(s, 64); err == nil && f == math.Trunc(f) && math.Abs(f) < 1<<53 {
		return strconv.FormatInt(int64(f), 10)
	}
	return s
}

// paramHeaderValue finds the argument value a header repeats.
func paramHeaderValue(v []string, values []string) (string, bool) {
	if len(v) != 1 {
		return "", false
	}
	s, ok := decodeHeaderValue(v[0])
	if ok && !slices.Contains(values, s) {
		s = decimalInteger(s)
		ok = slices.Contains(values, s)
	}
	return s, ok
}

func checkParamHeaders(h http.Header, values []string) *rpcError {
	for k, v := range h {
		if strings.HasPrefix(k, mcpParamPrefix) {
			if _, ok := paramHeaderValue(v, values); !ok {
				return rpcErrorf(rpcHeaderMismatch, "Header mismatch: %s does not match an argument in the body", truncate(k, 100))
			}
		}
	}
	return nil
}

// paramHeaders rebuilds the headers that passed checkParamHeaders. before and
// after are argumentValues around the screening. When only some arguments with
// the same value were masked, the masked one is sent: the server may then
// refuse the call, but nothing leaks.
func paramHeaders(h http.Header, before, after []string) http.Header {
	screened := map[string]string{}
	for i, v := range before {
		if _, seen := screened[v]; !seen || after[i] != v {
			screened[v] = after[i]
		}
	}
	out := http.Header{}
	for k, v := range h {
		if strings.HasPrefix(k, mcpParamPrefix) {
			s, _ := paramHeaderValue(v, before)
			out.Set(k, encodeHeaderValue(screened[s]))
		}
	}
	return out
}

// rawParamHeaders copies the Mcp-Param-* headers unchanged.
func rawParamHeaders(h http.Header) http.Header {
	out := http.Header{}
	for k, v := range h {
		if strings.HasPrefix(k, mcpParamPrefix) {
			out[k] = v
		}
	}
	return out
}

// dropTasks removes the tasks capability from a declaration (see mcpMethods),
// so neither side offers what the gateway refuses.
func dropTasks(caps any) {
	c, ok := caps.(map[string]any)
	if !ok {
		return
	}
	delete(c, "tasks")
	if ext, ok := c["extensions"].(map[string]any); ok {
		delete(ext, mcpTasksExt)
	}
}

// filterResult applies the tool allowlist to a result from the server. It goes
// by the shape of the result, not by the request it answers, so a tools/list
// answer replayed on another stream is filtered too.
func filterResult(result any, allowed []string) {
	r, ok := result.(map[string]any)
	if !ok {
		return
	}
	dropTasks(r["capabilities"])
	if allowed == nil {
		return
	}
	for k, v := range r {
		if !strings.EqualFold(k, "tools") {
			continue
		}
		if k != "tools" {
			delete(r, k)
			continue
		}
		list, _ := v.([]any)
		kept := []any{}
		for _, t := range list {
			tool, _ := t.(map[string]any)
			if name, ok := tool["name"].(string); ok && slices.Contains(allowed, name) {
				kept = append(kept, t)
			}
		}
		r[k] = kept
		if _, ok := r["cacheScope"]; ok {
			r["cacheScope"] = "private" // this list is not the server's public one
		}
	}
}

var secretParamRE = regexp.MustCompile(`(?i)key|token|secret|pass|pwd|auth|sig|cred|session|jwt`)

// urlSecrets returns the query values of a server address that look like
// tokens, as written and decoded: some servers take their token there. Plain
// settings (tenant=production, region=eu-west-1) are left alone, because
// redacting them would damage ordinary answers.
func urlSecrets(address string) []string {
	u, err := url.Parse(address)
	if err != nil {
		return nil
	}
	var out []string
	for _, part := range strings.Split(u.RawQuery, "&") {
		name, raw, hasValue := strings.Cut(part, "=")
		if !hasValue { // "?token-without-a-name"
			name, raw = "", part
		}
		value, err := url.QueryUnescape(raw)
		if err != nil {
			value = raw
		}
		if !secretParamRE.MatchString(name) && !looksRandom(value) {
			continue
		}
		for _, s := range []string{raw, value, url.QueryEscape(value), url.PathEscape(value)} {
			if len(s) >= 8 && !slices.Contains(out, s) { // shorter ones occur in ordinary text
				out = append(out, s)
			}
		}
	}
	return out
}

// looksRandom tells tokens from words: letters mixed with digits, or a long
// run without any separator.
func looksRandom(s string) bool {
	oneWord := !strings.ContainsAny(s, "-_.:/, ")
	mixed := strings.ContainsAny(s, "0123456789") && strings.ContainsFunc(s, unicode.IsLetter)
	return len(s) >= 8 && mixed && oneWord || len(s) >= 20 && (mixed || oneWord)
}

// redact replaces the server's secrets (see credential) in every string of v.
func redact(v any, secrets []string) any {
	if len(secrets) == 0 {
		return v
	}
	clean := func(s string) string {
		for _, x := range secrets {
			s = strings.ReplaceAll(s, x, "[redacted]")
		}
		return s
	}
	switch tv := v.(type) {
	case string:
		return clean(tv)
	case json.Number:
		if s := clean(tv.String()); s != tv.String() {
			return s
		}
	case []any:
		for i, x := range tv {
			tv[i] = redact(x, secrets)
		}
	case map[string]any:
		for _, k := range slices.Collect(maps.Keys(tv)) { // the keys may change
			x := redact(tv[k], secrets)
			delete(tv, k)
			tv[clean(k)] = x
		}
	}
	return v
}

// ---------- server-sent events ----------

type sseEvent struct {
	name, id, retry string
	hasID           bool
	data            []byte
	comment         bool // a keep-alive comment, nothing else
}

// sseReader splits a stream into events following the SSE parsing rules,
// including CR and CRLF line ends.
type sseReader struct {
	r      *bufio.Reader
	skipLF bool
}

func newSSEReader(r io.Reader) *sseReader { return &sseReader{r: bufio.NewReaderSize(r, 32<<10)} }

var errEventTooLarge = errors.New("event too large")

func (s *sseReader) line(max int) ([]byte, error) {
	var b []byte
	for {
		c, err := s.r.ReadByte()
		if err != nil {
			return nil, err // an unfinished line is never dispatched
		}
		skip := s.skipLF && c == '\n'
		s.skipLF = c == '\r'
		switch {
		case skip:
		case c == '\n' || c == '\r':
			return b, nil
		case len(b) >= max:
			return nil, errEventTooLarge
		default:
			b = append(b, c)
		}
	}
}

// next returns the next event or comment; it fails when the stream ends.
func (s *sseReader) next() (*sseEvent, error) {
	ev := &sseEvent{}
	hasData, size := false, 0
	for {
		line, err := s.line(mcpMaxMessage - size)
		if err != nil {
			return nil, err
		}
		size += len(line)
		if len(line) == 0 {
			if hasData || ev.hasID || ev.retry != "" {
				return ev, nil
			}
			ev = &sseEvent{}
			continue
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "":
			if !hasData && !ev.hasID && ev.name == "" && ev.retry == "" {
				return &sseEvent{comment: true}, nil
			}
		case "event":
			ev.name = string(value)
		case "data":
			if hasData {
				ev.data = append(ev.data, '\n')
			}
			ev.data, hasData = append(ev.data, value...), true
		case "id":
			if !bytes.ContainsRune(value, 0) {
				ev.id, ev.hasID = string(value), true
			}
		case "retry":
			if len(value) > 0 && len(value) < 10 && strings.Trim(string(value), "0123456789") == "" {
				ev.retry = string(value)
			}
		}
	}
}

func (ev *sseEvent) bytes() []byte {
	if ev.comment {
		return []byte(":\n\n")
	}
	var b bytes.Buffer
	if ev.hasID {
		b.WriteString("id: " + ev.id + "\n")
	}
	if ev.retry != "" {
		b.WriteString("retry: " + ev.retry + "\n")
	}
	if len(ev.data) > 0 {
		b.WriteString("event: message\n")
	}
	b.WriteString("data: ")
	b.Write(ev.data)
	b.WriteString("\n\n")
	return b.Bytes()
}
