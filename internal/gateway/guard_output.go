// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/safety"
)

// Screening of model replies, in the client's format (after provider
// conversion, before the Responses API conversion), so it also covers
// translated streams:
//
//   - Whole replies (screenReply): blocked words, PII masking, then the
//     external service. A blocked reply is replaced by an error.
//   - Streams (screenStream): blocked words, then PII masking, on the fly.
//     Text is held back only while it could still be the start of a word. A
//     blocked word ends the stream like a provider's own filter does:
//     finish_reason content_filter (OpenAI; a Responses client gets
//     response.incomplete), stop_reason refusal (Anthropic). Text sent before
//     the word cannot be taken back. The external service is not asked: it
//     would have to see the whole reply before the first token goes out.
//
// The tokens of a blocked reply were generated and are metered. A stream is
// cut at the upstream too, which then never reports usage, so its tokens are
// estimated like those of any interrupted stream (pipeStream).

const outputBlockedMessage = "the model's reply was blocked by the content safety policy"

// screenReply screens a whole reply. false means it was blocked and the
// client has been answered.
func (g *Gateway) screenReply(w http.ResponseWriter, resp *http.Response, req *request, b []byte) ([]byte, bool) {
	cs := g.safety.Load()
	if cs == nil || !req.ep.chat {
		return b, true
	}
	refuse := func(status int, typ, code, msg, logged string) ([]byte, bool) {
		e := code + ": " + logged
		req.log.StatusCode, req.log.Error = status, &e
		writeError(w, req.ep.anthropic, status, typ, code, msg)
		return nil, false
	}
	b, hits := cs.replyWords(b)
	if len(hits) > 0 { // the log names the words, the client does not learn them
		return refuse(http.StatusBadRequest, "invalid_request_error", codeOutputBlocked, outputBlockedMessage,
			"reply contains blocked words: "+strings.Join(hits, ", "))
	}
	b = g.piiOutput(req, b)
	if cs.moderation == nil || !cs.moderation.output {
		return b, true
	}
	var parts []string
	if body := decodeReply(b); body != nil {
		visitReply(body, func(s string) string {
			if s != "" {
				parts = append(parts, s)
			}
			return s
		})
	}
	if len(parts) == 0 {
		return b, true
	}
	ctx := context.Background()
	if resp.Request != nil {
		ctx = resp.Request.Context()
	}
	model := req.log.Model
	if req.served != nil {
		model = req.served.Name
	}
	if req.freeSlot != nil { // the model is done: others need not wait for the service
		req.freeSlot()
	}
	v := cs.moderation.Check(ctx, "output", strings.Join(parts, "\n"), req.log.ProjectID, model)
	switch {
	case v.Canceled:
		// Never let the text through in the hope that the write fails: small
		// replies are buffered, and the cache and batches keep what is written.
		const msg = "client closed the request"
		return refuse(499, "invalid_request_error", "client_closed", msg, msg)
	case v.Blocked:
		return refuse(http.StatusBadRequest, "invalid_request_error", codeOutputBlocked, outputBlockedMessage,
			withReason("reply was blocked by the content moderation service", v.Reason))
	case v.Unavailable && cs.moderation.failClosed:
		const msg = "the content moderation service is unavailable, retry later"
		return refuse(http.StatusServiceUnavailable, "server_error", codeModerationUnavailable, msg, msg)
	case v.Unavailable:
		req.note("moderation_failed:output")
		req.cache.unscreened = true
	}
	return b, true
}

// note adds a content-safety finding to the request log.
func (req *request) note(notes ...string) {
	if len(notes) == 0 {
		return
	}
	s := strings.Join(notes, "; ")
	if old := req.log.SafetyNote; old != nil {
		s = *old + "; " + s
	}
	req.log.SafetyNote = &s
}

func decodeReply(b []byte) map[string]any {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var body map[string]any
	if dec.Decode(&body) != nil {
		return nil
	}
	return body
}

// replyWords applies the keyword list to a whole reply: it returns the masked
// body, or the words that block it. A reply without any is returned unchanged,
// byte for byte.
func (cs *compiledSafety) replyWords(b []byte) ([]byte, []string) {
	if cs.output == nil {
		return b, nil
	}
	body := decodeReply(b)
	if body == nil {
		return b, nil
	}
	if cs.outputBlock {
		var hits []string
		visitReply(body, func(s string) string {
			for _, w := range cs.output.Find(s) {
				if !slices.Contains(hits, w) {
					hits = append(hits, w)
				}
			}
			return s
		})
		return b, hits
	}
	changed := false
	visitReply(body, func(s string) string {
		out, hit := cs.output.Mask(s)
		changed = changed || hit
		return out
	})
	if !changed {
		return b, nil
	}
	choices, _ := body["choices"].([]any)
	for _, c := range choices {
		if cm, _ := c.(map[string]any); cm["logprobs"] != nil {
			cm["logprobs"] = nil // repeats the text token by token
		}
	}
	out, err := marshalNoEscape(body)
	if err != nil {
		return b, nil
	}
	return out, nil
}

// visitReply calls fn on the generated text of a chat completion, text
// completion or Anthropic message and stores the result back: answer,
// reasoning, refusal and tool call arguments, but no structural field (a
// blocked word "stop" must not touch finish_reason).
func visitReply(body map[string]any, fn func(string) string) {
	set := func(m map[string]any, fields ...string) {
		for _, f := range fields {
			if s, ok := m[f].(string); ok {
				m[f] = fn(s)
			}
		}
	}
	args := func(v any, field string) {
		if m, _ := v.(map[string]any); m != nil {
			if s, ok := m[field].(string); ok {
				m[field] = mapJSONStrings(s, fn)
			}
		}
	}
	choices, _ := body["choices"].([]any)
	for _, c := range choices {
		choice, _ := c.(map[string]any)
		if choice == nil {
			continue
		}
		set(choice, "text")
		msg, _ := choice["message"].(map[string]any)
		if msg == nil {
			continue
		}
		set(msg, "content", "reasoning_content", "reasoning", "refusal")
		parts, _ := msg["content"].([]any)
		for _, p := range parts {
			if pm, _ := p.(map[string]any); pm != nil {
				set(pm, "text", "refusal")
			}
		}
		calls, _ := msg["tool_calls"].([]any)
		for _, tc := range calls {
			if tcm, _ := tc.(map[string]any); tcm != nil {
				args(tcm["function"], "arguments")
				args(tcm["custom"], "input")
			}
		}
		args(msg["function_call"], "arguments")
	}
	blocks, _ := body["content"].([]any) // Anthropic
	for _, bl := range blocks {
		if bm, _ := bl.(map[string]any); bm != nil {
			set(bm, "text", "thinking")
			if bm["input"] != nil {
				bm["input"] = mapStrings(bm["input"], fn)
			}
		}
	}
}

// mapStrings applies fn to every string value in v.
func mapStrings(v any, fn func(string) string) any {
	switch tv := v.(type) {
	case string:
		return fn(tv)
	case []any:
		for i, x := range tv {
			tv[i] = mapStrings(x, fn)
		}
	case map[string]any:
		for k, x := range tv {
			tv[k] = mapStrings(x, fn)
		}
	}
	return v
}

// mapJSONStrings applies fn to the string values of a JSON document (tool call
// arguments), so escapes are seen decoded and the document stays valid. Text
// that is no JSON object or array goes to fn as it is.
func mapJSONStrings(s string, fn func(string) string) string {
	if t := strings.TrimSpace(s); len(t) < 2 || t[0] != '{' && t[0] != '[' {
		return fn(s)
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || dec.More() {
		return fn(s)
	}
	changed := false
	v = mapStrings(v, func(x string) string {
		out := fn(x)
		changed = changed || out != x
		return out
	})
	if !changed {
		return s
	}
	out, err := marshalNoEscape(v)
	if err != nil {
		return fn(s)
	}
	return string(out)
}

// ---------- streams ----------

// screenStream wraps a reply's SSE body with blocked-word screening and PII
// masking, as far as each is on.
func (g *Gateway) screenStream(req *request, body io.ReadCloser) io.ReadCloser {
	if cs := g.safety.Load(); cs != nil && cs.output != nil && req.ep.chat {
		s := newTextStream(body)
		s.dropLogprobs = true
		s.newField = func() fieldFilter {
			return &wordField{Stream: cs.output.NewStream(cs.outputBlock), onHit: func(words []string) {
				s.blocked = true
				e := codeOutputBlocked + ": reply contains blocked words: " + strings.Join(words, ", ")
				req.log.Error = &e
			}}
		}
		body = s
	}
	return g.piiStream(req, body)
}

// wordField screens one field of a stream for blocked words.
type wordField struct {
	*safety.Stream
	onHit func(words []string)
}

func (f *wordField) held() bool { return f.Held() }

func (f *wordField) push(delta string, final bool) string {
	was := f.Hits() != nil
	out := f.Push(delta, final)
	if !was && f.Hits() != nil {
		f.onHit(f.Hits())
	}
	return out
}

// endBlocked writes the end of a stream in which a blocked word was found.
// chunk is the current one, already cut down to the text before the word.
// Other text still held back is dropped.
func (s *textStream) endBlocked(chunk map[string]any) {
	write := func(event string, v map[string]any) {
		b, err := marshalNoEscape(v)
		if err != nil {
			return
		}
		if event != "" {
			s.out.WriteString("event: " + event + "\n")
		}
		s.out.WriteString("data: ")
		s.out.Write(b)
		s.out.WriteString("\n\n")
	}
	s.event = nil

	if choices, ok := chunk["choices"].([]any); ok {
		text := false // text completion rather than chat
		for _, c := range choices {
			choice, _ := c.(map[string]any)
			if choice == nil {
				continue
			}
			choice["finish_reason"] = "content_filter"
			delete(s.open, intOf(choice["index"]))
			_, text = choice["text"]
		}
		for _, idx := range slices.Sorted(maps.Keys(s.open)) { // with n > 1 they all end here
			choice := map[string]any{"index": idx, "finish_reason": "content_filter"}
			if text {
				choice["text"] = ""
			} else {
				choice["delta"] = map[string]any{}
			}
			choices = append(choices, choice)
		}
		chunk["choices"] = choices
		write("", chunk)
		s.out.WriteString("data: [DONE]\n\n")
		return
	}

	typ, _ := chunk["type"].(string)
	write(typ, chunk)
	for _, idx := range slices.Sorted(maps.Keys(s.open)) {
		write("content_block_stop", map[string]any{"type": "content_block_stop", "index": idx})
	}
	// Anthropic clients require usage here; the deltas seen are the estimate.
	write("message_delta", map[string]any{"type": "message_delta",
		"delta": map[string]any{"stop_reason": "refusal", "stop_sequence": nil}, "usage": map[string]any{"output_tokens": s.deltas}})
	write("message_stop", map[string]any{"type": "message_stop"})
}
