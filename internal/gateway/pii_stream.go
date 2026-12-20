// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"unicode/utf8"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/safety"
)

// Streaming output screening.
//
// The upstream SSE body is wrapped in a reader (textStream) that rewrites
// text deltas before pipeStream sees them, so the client, the captured log and
// usage parsing all get the screened stream. What happens to the text is up to
// a fieldFilter: PII masking (piiField, below) or blocked words (wordField,
// guard_output.go); with both on, one reader wraps the other.
//
// For PII, a value can be split across chunks
// ("138" + "1234" + "5678"), so each text field keeps a small carry-over: the
// trailing characters that could still be part of a value (digits, separators,
// +, X, and email characters when email detection is on) are held back until
// a following delta shows where the run ends. Held text is released:
//   - with the next delta of the same field, once the run is complete;
//   - with the first delta of the field that follows it (reasoning, then the
//     answer, then tool calls), so that text keeps its order;
//   - in the chunk that carries finish_reason for that choice (OpenAI);
//   - as a synthetic content_block_delta before content_block_stop (Anthropic);
//   - as synthetic chunks before "data: [DONE]" or at end of stream.
//
// Fields: OpenAI choices[].delta.content / reasoning_content / refusal /
// tool_calls[].function.arguments and choices[].text; Anthropic
// content_block_delta text / partial_json / thinking. Logprobs are not masked.
// A run longer than maxHold is released unmasked-in-part (no valid value is
// that long, so this only affects pathological digit runs).

const maxHold = 256

type streamKey struct {
	anthropic bool
	index     int    // choice index (OpenAI) or content block index (Anthropic)
	field     string // content, reasoning_content, text, arguments | text, partial_json, thinking
	tool      int    // tool_calls index for arguments
}

// fieldFilter screens one text field of a stream.
type fieldFilter interface {
	// push appends a delta and returns the text that can be emitted; final
	// releases everything held.
	push(delta string, final bool) string
	held() bool
}

type textStream struct {
	src      *bufio.Reader
	closer   io.Closer
	newField func() fieldFilter
	done     func() // called once when the stream ends; may be nil

	out   bytes.Buffer
	err   error
	state map[streamKey]fieldFilter
	order []streamKey
	event []byte         // held "event:" line, written with its data line
	tmpl  map[string]any // id/object/created/model of the last OpenAI chunk

	// Blocked words only (guard_output.go).
	blocked      bool         // a filter found a blocked word: end the stream
	dropLogprobs bool         // logprobs repeat the text: none with text that was changed or held back
	open         map[int]bool // choices or content blocks begun and not finished
	deltas       int          // text deltas seen, ~ tokens
}

func newTextStream(body io.ReadCloser) *textStream {
	return &textStream{src: bufio.NewReaderSize(body, 64<<10), closer: body,
		state: map[streamKey]fieldFilter{}, open: map[int]bool{}}
}

// piiStream wraps an SSE body when this request's output is masked.
func (g *Gateway) piiStream(req *request, body io.ReadCloser) io.ReadCloser {
	p := g.outputPII(req)
	if p == nil {
		return body
	}
	counts := map[safety.PIIKind]int{}
	s := newTextStream(body)
	s.newField = func() fieldFilter { return &piiField{p: p, counts: counts} }
	s.done = func() { countPII(&piiCounters.output, counts) }
	return s
}

func (s *textStream) Close() error {
	s.finish()
	return s.closer.Close()
}

func (s *textStream) Read(b []byte) (int, error) {
	for s.out.Len() == 0 && s.err == nil {
		line, err := adapter.ReadLine(s.src)
		if len(line) > 0 {
			s.line(line)
		}
		if s.blocked { // the rest of the reply is not read; closing the body stops the upstream
			s.finish()
			s.err = io.EOF
			break
		}
		if err != nil {
			s.flushAll()
			s.writeEvent()
			s.finish()
			s.err = err
		}
	}
	if s.out.Len() > 0 {
		return s.out.Read(b)
	}
	return 0, s.err
}

func (s *textStream) finish() {
	if s.done != nil {
		s.done()
		s.done = nil
	}
}

func (s *textStream) writeEvent() {
	if s.event != nil {
		s.out.Write(s.event)
		s.event = nil
	}
}

func (s *textStream) line(line []byte) {
	if bytes.HasPrefix(line, []byte("event:")) {
		s.writeEvent()
		s.event = line
		return
	}
	data, ok := sseData(line) // "data:" with or without the optional space
	if !ok {
		s.writeEvent()
		s.out.Write(line)
		return
	}
	if bytes.HasPrefix(data, []byte("[DONE]")) {
		s.flushAll()
		s.writeEvent()
		s.out.Write(line)
		return
	}
	payload := bytes.TrimRight(data, "\r\n")
	eol := data[len(payload):]
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var chunk map[string]any
	if dec.Decode(&chunk) != nil || chunk == nil {
		s.writeEvent()
		s.out.Write(line)
		return
	}
	var changed bool
	if choices, ok := chunk["choices"].([]any); ok {
		changed = s.openAIChunk(chunk, choices)
	} else {
		changed = s.anthropicChunk(chunk)
	}
	if s.blocked {
		s.endBlocked(chunk)
		return
	}
	s.writeEvent()
	if !changed {
		s.out.Write(line)
		return
	}
	out, err := marshalNoEscape(chunk)
	if err != nil {
		s.out.Write(line)
		return
	}
	s.out.WriteString("data: ")
	s.out.Write(out)
	if len(eol) == 0 {
		eol = []byte("\n")
	}
	s.out.Write(eol)
}

// push appends a delta to a field and returns the text that can be emitted.
func (s *textStream) push(k streamKey, delta string, final bool) string {
	st := s.state[k]
	if st == nil {
		st = s.newField()
		s.state[k] = st
		s.order = append(s.order, k)
	}
	return st.push(delta, final)
}

// piiField masks personal information in one field.
type piiField struct {
	p      *piiPolicy
	counts map[safety.PIIKind]int // of the whole stream
	carry  string                 // held raw text
	ctx    string                 // last emitted rune, the left context for the next detection
}

func (st *piiField) held() bool { return st.carry != "" }

func (st *piiField) push(delta string, final bool) string {
	text := st.carry + delta
	cut := len(text)
	if !final {
		cut = st.holdPoint(text)
	}
	full := st.ctx + text
	off := len(st.ctx)
	var ms []safety.PIIMatch
	for _, m := range st.p.det.Find(full) {
		if m.Start >= off && m.End <= off+cut {
			m.Start -= off
			m.End -= off
			ms = append(ms, m)
		}
	}
	for kind, n := range safety.CountPII(ms) {
		st.counts[kind] += n
	}
	emit := text[:cut]
	st.carry = text[cut:]
	if cut > 0 {
		_, size := utf8.DecodeLastRuneInString(emit)
		st.ctx = emit[len(emit)-size:]
	}
	return safety.ApplyPII(emit, ms, st.p.style)
}

// holdPoint returns where the trailing run that may still grow into a value starts.
func (st *piiField) holdPoint(t string) int {
	email := st.p.det.Enabled(safety.PIIEmail)
	i := len(t)
	for i > 0 {
		c := t[i-1]
		prevDigit := i >= 2 && isASCIIDigit(t[i-2])
		switch {
		case isASCIIDigit(c), c == '+', c == '-':
		case c == ' ' || c == 'x' || c == 'X':
			if !prevDigit && !(email && (c == 'x' || c == 'X')) {
				return max(i, len(t)-maxHold)
			}
		case email && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c == '_' || c == '%' || c == '@'):
		default:
			return max(i, len(t)-maxHold)
		}
		i--
	}
	return max(0, len(t)-maxHold)
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }

func (s *textStream) openAIChunk(chunk map[string]any, choices []any) bool {
	for _, f := range []string{"id", "object", "created", "model"} {
		if v, ok := chunk[f]; ok {
			if s.tmpl == nil {
				s.tmpl = map[string]any{}
			}
			s.tmpl[f] = v
		}
	}
	changed := false
	for _, c := range choices {
		choice, ok := c.(map[string]any)
		if !ok {
			continue
		}
		idx := intOf(choice["index"])
		finish, _ := choice["finish_reason"].(string)
		final := finish != "" // some servers send "" instead of null until the end
		if final {
			delete(s.open, idx)
		} else {
			s.open[idx] = true
		}
		seen := map[streamKey]bool{}
		hasText, asIs := false, true // this choice's text, for its logprobs
		stage := 0                   // how far this chunk's text is, see fieldStage
		apply := func(m map[string]any, field string, k streamKey) {
			v, ok := m[field].(string)
			if !ok {
				return
			}
			seen[k] = true
			if v != "" {
				stage = max(stage, fieldStage[k.field])
				hasText = true
			}
			if out := s.push(k, v, final); out != v {
				m[field] = out
				changed, asIs = true, false
			}
		}
		if _, ok := choice["text"].(string); ok {
			apply(choice, "text", streamKey{index: idx, field: "text"})
		}
		delta, _ := choice["delta"].(map[string]any)
		if delta != nil {
			apply(delta, "content", streamKey{index: idx, field: "content"})
			apply(delta, "reasoning_content", streamKey{index: idx, field: "reasoning_content"})
			apply(delta, "reasoning", streamKey{index: idx, field: "reasoning"}) // newer vLLM
			apply(delta, "refusal", streamKey{index: idx, field: "refusal"})
			if tcs, ok := delta["tool_calls"].([]any); ok {
				for _, tc := range tcs {
					tcm, _ := tc.(map[string]any)
					fn, _ := tcm["function"].(map[string]any)
					if fn != nil {
						apply(fn, "arguments", streamKey{index: idx, field: "arguments", tool: intOf(tcm["index"])})
						stage = fieldStage["arguments"] // a call begins with empty arguments
					}
				}
			}
			for _, k := range s.order {
				if !k.anthropic && k.index == idx && fieldStage[k.field] < stage && s.state[k].held() {
					injectOpenAI(choice, delta, k, s.push(k, "", true))
					changed, asIs = true, false
				}
			}
		}
		if s.dropLogprobs && choice["logprobs"] != nil {
			for _, k := range s.order {
				asIs = asIs && (k.anthropic || k.index != idx || !s.state[k].held())
			}
			if !hasText || !asIs {
				choice["logprobs"] = nil
				changed = true
			}
		}
		if !final {
			continue
		}
		// Release what is still held for this choice into the finishing chunk.
		for _, k := range s.order {
			st := s.state[k]
			if k.anthropic || k.index != idx || seen[k] || !st.held() {
				continue
			}
			text := s.push(k, "", true)
			if delta == nil && k.field != "text" {
				delta = map[string]any{}
				choice["delta"] = delta
			}
			injectOpenAI(choice, delta, k, text)
			changed = true
		}
	}
	return changed
}

// fieldStage orders the fields of a chat choice as a reply goes through them.
var fieldStage = map[string]int{"reasoning_content": 0, "reasoning": 0, "refusal": 1, "content": 1, "arguments": 2}

// injectOpenAI adds held text for k to a choice (appending to existing text).
func injectOpenAI(choice, delta map[string]any, k streamKey, text string) {
	switch k.field {
	case "text":
		prev, _ := choice["text"].(string)
		choice["text"] = prev + text
	case "arguments":
		tcs, _ := delta["tool_calls"].([]any)
		delta["tool_calls"] = append(tcs, map[string]any{"index": k.tool, "function": map[string]any{"arguments": text}})
	default:
		prev, _ := delta[k.field].(string)
		delta[k.field] = prev + text
	}
}

var anthropicDeltaTypes = map[string]string{"text": "text_delta", "partial_json": "input_json_delta", "thinking": "thinking_delta"}

func (s *textStream) anthropicChunk(chunk map[string]any) bool {
	typ, _ := chunk["type"].(string)
	idx := intOf(chunk["index"])
	switch typ {
	case "content_block_start":
		s.open[idx] = true
		// Normally empty, but a server may put the first text here.
		block, _ := chunk["content_block"].(map[string]any)
		for _, field := range []string{"text", "thinking"} {
			if v, ok := block[field].(string); ok && v != "" {
				if out := s.push(streamKey{anthropic: true, index: idx, field: field}, v, false); out != v {
					block[field] = out
					return true
				}
			}
		}
	case "content_block_delta":
		s.deltas++
		delta, _ := chunk["delta"].(map[string]any)
		for field := range anthropicDeltaTypes {
			if v, ok := delta[field].(string); ok {
				if out := s.push(streamKey{anthropic: true, index: idx, field: field}, v, false); out != v {
					delta[field] = out
					return true
				}
			}
		}
	case "content_block_stop":
		s.flushAnthropic(func(k streamKey) bool { return k.index == idx })
		delete(s.open, idx)
	case "message_delta":
		// Without a stop reason it only updates the usage, and text may follow.
		delta, _ := chunk["delta"].(map[string]any)
		if stop, _ := delta["stop_reason"].(string); stop != "" {
			s.flushAnthropic(func(streamKey) bool { return true })
		}
	case "message_stop":
		s.flushAnthropic(func(streamKey) bool { return true })
	}
	return false
}

// flushAnthropic writes held text as synthetic content_block_delta events
// ahead of the current (held) event.
func (s *textStream) flushAnthropic(match func(streamKey) bool) {
	for _, k := range s.order {
		st := s.state[k]
		if !k.anthropic || !st.held() || !match(k) {
			continue
		}
		text := s.push(k, "", true)
		ev := map[string]any{"type": "content_block_delta", "index": k.index,
			"delta": map[string]any{"type": anthropicDeltaTypes[k.field], k.field: text}}
		if b, err := marshalNoEscape(ev); err == nil {
			s.out.WriteString("event: content_block_delta\ndata: ")
			s.out.Write(b)
			s.out.WriteString("\n\n")
		}
	}
}

// flushAll releases every held field (before [DONE] or at end of stream).
func (s *textStream) flushAll() {
	s.flushAnthropic(func(streamKey) bool { return true })
	for _, k := range s.order {
		st := s.state[k]
		if k.anthropic || !st.held() {
			continue
		}
		text := s.push(k, "", true)
		choice := map[string]any{"index": k.index, "finish_reason": nil}
		delta := map[string]any{}
		if k.field != "text" {
			choice["delta"] = delta
		}
		injectOpenAI(choice, delta, k, text)
		chunk := map[string]any{"choices": []any{choice}}
		for f, v := range s.tmpl {
			chunk[f] = v
		}
		if b, err := marshalNoEscape(chunk); err == nil {
			s.out.WriteString("data: ")
			s.out.Write(b)
			s.out.WriteString("\n\n")
		}
	}
}

func intOf(v any) int {
	switch n := v.(type) {
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}
