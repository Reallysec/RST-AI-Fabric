// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Cross-model routing.
//
// handle() resolves the requested model and calls route(), which calls
// serve() once per model it tries:
//
//   - Long-context pre-routing: when the request's estimated size (prompt +
//     requested output) exceeds the model's context_window and the model has
//     a long_context_model, the request goes straight there.
//   - Fallback chain: when serve() fails with model_busy (queue timeout),
//     upstream_unavailable (every upstream failed) or upstream_5xx (a 5xx
//     after the upstream retries), the next model of the chain is tried.
//     Each tried model's own chain is appended (breadth first), so chains
//     compose, and a model is tried at most once per request, so cycles
//     (a -> b -> a) cannot loop.
//   - Context-length errors: an upstream 400 saying the prompt is too long
//     is retried on the model's long_context_model, or else on the next
//     chain model with a larger known context_window.
//
// Fallback only happens while nothing has been written to the client:
// serve() hands routable upstream errors to holdRoutable instead of relaying
// them, and route() relays the held answer only when no model is left. Once
// a response (or stream) has started, the request is never retried.
// Candidates the key may not call (modelAllowed) are skipped.
//
// Batch lines (isBatch) never leave the requested model, long-context
// rerouting included: the job can wait for its model, the other one may be a
// paid cloud model, and a whole file would follow. A line that does not fit
// the model's context ends with the model's own error.

const (
	// MaxFallbackModels caps one model's chain (enforced by the API).
	MaxFallbackModels = 5
	// maxRouteModels caps the distinct models one request may try.
	maxRouteModels = 8
	// defaultRouteOutput is the output assumed when the request sets no
	// max_tokens: vLLM then fills the remaining context, so only a small
	// reserve is needed for the request to fit.
	defaultRouteOutput = 256
)

// Error codes serve() returns for held upstream answers.
const (
	codeUpstream5xx   = "upstream_5xx"
	codeContextLength = "context_length_exceeded"
)

// heldResponse is an upstream error kept back from the client while another
// model may still answer.
type heldResponse struct {
	status int
	header http.Header
	body   []byte
	model  *store.Model
	url    string
	// convert rewrites the upstream answer into the client's format when relayed.
	convert func(*http.Response)
}

// route serves req on m or, per the rules above, on other models. A non-zero
// status means nothing was written and the caller should reject.
func (g *Gateway) route(w http.ResponseWriter, r *http.Request, req *request, m *store.Model) (int, string, string, string) {
	rt := &router{g: g, ctx: r.Context(), key: req.key, tried: map[string]bool{}, expanded: map[string]bool{}}
	need := 0
	if req.ep.chat {
		need = estimatePromptTokens(req.body) + routeOutput(req.body)
	}
	var notes []string
	defer func() {
		if len(notes) > 0 {
			s := strings.Join(notes, "; ")
			req.log.RouteNote = &s
		}
	}()

	cur := m
	if m.ContextWindow > 0 && need > m.ContextWindow && m.LongContextModel != "" && !isBatch(req.key) {
		rt.tried[m.ID] = true // it cannot fit, so it is no fallback either
		if lc := rt.resolve(m.LongContextModel, need); lc != nil {
			notes = append(notes, "long_context from "+m.Name)
			rt.expand(m) // m's chain backs up the long-context model
			cur = lc
		}
	}
	for {
		rt.tried[cur.ID] = true
		req.held = nil
		status, typ, code, msg := g.serve(w, r, req, cur)
		if status == 0 {
			return 0, "", "", ""
		}
		var next *store.Model
		var reason string
		if len(rt.tried) < maxRouteModels && !isBatch(req.key) {
			switch code {
			case "model_busy", "upstream_unavailable", codeUpstream5xx:
				rt.expand(cur)
				next, reason = rt.next(need, -1), "fallback:"+code
			case codeContextLength:
				rt.expand(cur)
				if cur.LongContextModel != "" {
					next = rt.resolve(cur.LongContextModel, need)
				}
				if next == nil {
					next = rt.next(need, cur.ContextWindow)
				}
				reason = "long_context:context_length"
			}
		}
		if next == nil {
			if h := req.held; h != nil {
				g.relayHeld(w, req, h)
				return 0, "", "", ""
			}
			return status, typ, code, msg
		}
		notes = append(notes, reason+" from "+cur.Name)
		cur = next
	}
}

type router struct {
	g        *Gateway
	ctx      context.Context
	key      *store.APIKey
	tried    map[string]bool // model IDs already served (or ruled out)
	expanded map[string]bool // model IDs whose chain is queued
	queue    []string        // candidate names, in order
}

// expand queues m's fallback chain once.
func (rt *router) expand(m *store.Model) {
	if !rt.expanded[m.ID] {
		rt.expanded[m.ID] = true
		rt.queue = append(rt.queue, m.FallbackModels...)
	}
}

// resolve returns the enabled model behind name when it is untried, callable
// with this key and not known to be too small for need tokens.
func (rt *router) resolve(name string, need int) *store.Model {
	m, err := rt.g.Catalog.Model(rt.ctx, name)
	if err != nil || m == nil || rt.tried[m.ID] || !modelAllowed(rt.key, name, m) {
		return nil
	}
	if m.ContextWindow > 0 && need > m.ContextWindow {
		return nil
	}
	return m
}

// next takes the first usable queued candidate. With minWindow >= 0 only a
// model with a known context window larger than minWindow qualifies (other
// candidates stay queued).
func (rt *router) next(need, minWindow int) *store.Model {
	for i := 0; i < len(rt.queue); i++ {
		m := rt.resolve(rt.queue[i], need)
		if m == nil {
			rt.queue = append(rt.queue[:i], rt.queue[i+1:]...)
			i--
			continue
		}
		if minWindow >= 0 && m.ContextWindow <= minWindow {
			continue
		}
		rt.queue = append(rt.queue[:i], rt.queue[i+1:]...)
		return m
	}
	return nil
}

// holdRoutable keeps back an upstream answer another model may serve
// instead: any 5xx that reached the client path (upstream retries are
// exhausted) and context-length errors. It returns the error code for
// route(). Other answers are left for relay; when the body had to be read to
// classify it, it is put back on resp.Body.
func holdRoutable(req *request, resp *http.Response, m *store.Model, url string, convert func(*http.Response)) (string, bool) {
	st := resp.StatusCode
	if st < 500 && st != http.StatusBadRequest && st != http.StatusRequestEntityTooLarge && st != http.StatusUnprocessableEntity {
		return "", false
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	code := codeUpstream5xx
	if st < 500 {
		if !isContextLengthError(b) {
			resp.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(b), resp.Body), resp.Body}
			return "", false
		}
		code = codeContextLength
	}
	req.held = &heldResponse{status: st, header: resp.Header.Clone(), body: b, model: m, url: url, convert: convert}
	return code, true
}

// relayHeld writes a held upstream answer exactly as relay would have.
func (g *Gateway) relayHeld(w http.ResponseWriter, req *request, h *heldResponse) {
	req.held = nil
	req.served = h.model
	req.log.Upstream = UpstreamHost(h.url)
	resp := &http.Response{StatusCode: h.status, Header: h.header, Body: io.NopCloser(bytes.NewReader(h.body))}
	if h.convert != nil {
		h.convert(resp)
	}
	g.relay(w, resp, req)
}

// contextLengthMarkers are lower-cased fragments of the errors vLLM (and
// OpenAI/Anthropic-compatible servers) return when a request does not fit
// the model's context window.
var contextLengthMarkers = []string{
	"maximum context length",  // vLLM / OpenAI: "This model's maximum context length is 4096 tokens..."
	"context_length_exceeded", // OpenAI error code
	"context length exceeded",
	"prompt is too long",                   // Anthropic
	"longer than the maximum model length", // vLLM: "The decoder prompt (length N) is longer than the maximum model length of M"
	"is too long and exceeds limit",        // vLLM: "Input prompt (N tokens) is too long and exceeds limit of M"
	"exceeds the model's context",
	"exceeds the context window",
	"input is too long for requested model", // Bedrock
	"exceeds the maximum number of tokens",  // Gemini: "The input token count (N) exceeds the maximum number of tokens allowed (M)"
}

func isContextLengthError(body []byte) bool {
	s := strings.ToLower(string(body))
	for _, m := range contextLengthMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// routeOutput is the output the request asks room for.
func routeOutput(body map[string]any) int {
	if n := outputLimit(body); n > 0 {
		return n
	}
	return defaultRouteOutput
}

// estimatePromptTokens estimates the prompt tokens of a chat, completions or
// Anthropic messages request without a tokenizer. It errs high, so a request
// near the limit is routed to the long-context model rather than rejected:
//
//   - CJK characters (Han, kana, Hangul) count one token each; tokenizers
//     such as Qwen's average ~0.7.
//   - Other text counts one token per 4 bytes, rounded up per string; English
//     averages ~4.5 bytes per token.
//   - Each message adds 4 tokens of chat-template framing.
//   - Tools/functions count by their JSON size, one token per 4 bytes.
//   - Images, audio and files are not counted.
//
// A request the estimate misses still gets the context-length retry.
func estimatePromptTokens(body map[string]any) int {
	n := 0
	if msgs, ok := body["messages"].([]any); ok {
		n += 4 * len(msgs)
		n += textTokens(msgs)
	}
	n += textTokens(body["system"]) + textTokens(body["prompt"])
	for _, k := range []string{"tools", "functions"} {
		if v, ok := body[k]; ok && v != nil {
			b, _ := json.Marshal(v)
			n += (len(b) + 3) / 4
		}
	}
	return n
}

// nonTextKeys hold media or metadata, not prompt text.
var nonTextKeys = map[string]bool{"image_url": true, "image": true, "source": true, "input_audio": true, "file": true, "cache_control": true}

// textTokens sums countText over every string in v, skipping media.
func textTokens(v any) int {
	switch t := v.(type) {
	case string:
		return countText(t)
	case []any:
		n := 0
		for _, e := range t {
			n += textTokens(e)
		}
		return n
	case map[string]any:
		n := 0
		for k, e := range t {
			if !nonTextKeys[k] {
				n += textTokens(e)
			}
		}
		return n
	}
	return 0
}

func countText(s string) int {
	cjk, other := 0, 0
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			cjk++
		} else {
			other += utf8.RuneLen(r)
		}
	}
	return cjk + (other+3)/4
}
