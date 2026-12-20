// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/safety"
)

// SafetyConfig is the content-safety setting edited in the console.
type SafetyConfig struct {
	Enabled bool     `json:"enabled"`
	Action  string   `json:"action"` // "block" | "mask"
	Words   []string `json:"words"`
	// PII is personal-information masking; nil (older stored settings) = off.
	PII *PIIConfig `json:"pii,omitempty"`
	// Later additions (guard.go); nil = off.
	Output     *OutputConfig     `json:"output,omitempty"`
	Injection  *InjectionConfig  `json:"injection,omitempty"`
	Moderation *ModerationConfig `json:"moderation,omitempty"`
}

type compiledSafety struct {
	action  string
	matcher *safety.Matcher // nil when keyword screening is off
	pii     *piiPolicy      // nil when PII masking is off

	output      *safety.Matcher // keywords in replies; nil when off
	outputBlock bool
	injection   string      // "log" | "block"; "" when off
	moderation  *moderation // nil when off
}

// SetSafety swaps the active content-safety policy (safe for concurrent requests).
func (g *Gateway) SetSafety(c SafetyConfig) {
	defer g.Cache.Purge() // cached answers were screened under the old settings
	cs := &compiledSafety{action: c.Action, pii: compilePII(c.PII), moderation: compileModeration(c.Moderation)}
	words := safety.New(c.Words)
	if c.Enabled && !words.Empty() {
		cs.matcher = words
	}
	if c.Output != nil && c.Output.Enabled && !words.Empty() {
		cs.output, cs.outputBlock = words, c.Output.Action == "block"
	}
	if c.Injection != nil && c.Injection.Enabled {
		if FindInjection != nil {
			cs.injection = c.Injection.Action
		} else {
			slog.Warn("prompt-injection rules are turned on in the settings, but this edition does not include them")
		}
	}
	if cs.matcher == nil && cs.pii == nil && cs.output == nil && cs.injection == "" && cs.moderation == nil {
		g.safety.Store(nil)
		return
	}
	g.safety.Store(cs)
}

// skipKeys are structural fields whose values are identifiers, not user text.
var skipKeys = map[string]bool{"model": true, "role": true, "type": true, "id": true, "tool_call_id": true,
	"tool_use_id": true, "media_type": true, "encoding_format": true, "response_format": true, "stop": false}

// visitTexts calls fn on every user-supplied string of a request (messages,
// prompts, tool arguments, rerank/score inputs, ...) and stores the result back.
func visitTexts(body map[string]any, fn func(string) string) { walkTexts(body, false, fn) }

// maskTexts is visitTexts for rewriting text. It leaves alone what stops
// working when a word in it changes: tool definitions, output schemas,
// the names of called tools and signed or encrypted reasoning.
func maskTexts(body map[string]any, fn func(string) string) { walkTexts(body, true, fn) }

// definitionKeys are request fields that define how the model must answer.
var definitionKeys = map[string]bool{"tools": true, "functions": true, "tool_choice": true, "function_call": true, "mcp_servers": true,
	"structured_outputs": true, "guided_json": true, "guided_regex": true, "guided_choice": true, "guided_grammar": true,
	"output_format": true, "output_config": true, "chat_template": true}

// fixedField reports whether field k of a message or content part is a tool
// name, an id or a signature.
func fixedField(m map[string]any, k string) bool {
	typ, _ := m["type"].(string)
	switch k {
	case "name":
		role, _ := m["role"].(string)
		return m["arguments"] != nil || strings.HasSuffix(typ, "tool_use") || role == "tool" || role == "function"
	case "thinking":
		return typ == "thinking" && m["signature"] != nil && m["signature"] != "" // must come back as it was signed
	case "signature":
		return typ == "thinking"
	case "thought_signature", "encrypted_content", "call_id":
		return true
	}
	return false
}

// knownRoles are the roles a message can have; others are shown to the model as
// they are by some chat templates, so they are text.
var knownRoles = map[string]bool{"system": true, "developer": true, "user": true, "assistant": true, "tool": true, "function": true}

// skipped reports whether field k of m is structure or media rather than text.
func skipped(m map[string]any, k string) bool {
	if role, ok := m["role"].(string); k == "role" && ok && !knownRoles[role] {
		return false
	}
	return skipKeys[k] || strings.HasPrefix(k, "image") || // ids, roles, image payloads
		k == "data" && m["type"] != "text" // base64 payloads; an Anthropic text document source ({"type":"text","data":...}) is text
}

// isToolInput reports whether field k of m holds the arguments of a tool call:
// all of it is text, whatever its keys are called.
func isToolInput(m map[string]any, k string) bool {
	typ, _ := m["type"].(string)
	return k == "input" && strings.HasSuffix(typ, "tool_use")
}

func walkTexts(body map[string]any, masking bool, fn func(string) string) {
	var visit func(v any, top, args bool) any
	visit = func(v any, top, args bool) any {
		switch tv := v.(type) {
		case string:
			return fn(tv)
		case []any:
			for i, x := range tv {
				tv[i] = visit(x, false, args)
			}
		case map[string]any:
			for k, x := range tv {
				if args {
					if !masking {
						fn(k)
					}
				} else if skipped(tv, k) || masking && (top && definitionKeys[k] || fixedField(tv, k)) {
					continue
				}
				tv[k] = visit(x, false, args || isToolInput(tv, k))
			}
		}
		return v
	}
	visit(body, true, false)
}

// screen applies the content-safety policy; it returns the matched words when
// the request must be blocked.
func (g *Gateway) screen(body map[string]any) []string {
	cs := g.safety.Load()
	if cs == nil || cs.matcher == nil {
		return nil
	}
	if cs.action == "mask" {
		maskTexts(body, func(s string) string {
			out, _ := cs.matcher.Mask(s)
			return out
		})
		return nil
	}
	seen := map[string]bool{}
	var hits []string
	find := func(s string) string {
		for _, w := range cs.matcher.Find(s) {
			if !seen[w] {
				seen[w] = true
				hits = append(hits, w)
			}
		}
		return s
	}
	visitTexts(body, find)
	msgs, _ := body["messages"].([]any)
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		find(joinedText(mm["content"])) // the blocks of a message reach some models as one text
		calls, _ := mm["tool_calls"].([]any)
		for _, c := range calls {
			cm, _ := c.(map[string]any)
			fn, _ := cm["function"].(map[string]any)
			if s, _ := fn["arguments"].(string); strings.Contains(s, "\\") { // JSON escapes hide words
				var args any
				if json.Unmarshal([]byte(s), &args) == nil {
					visitTexts(map[string]any{"type": "tool_use", "input": args}, find)
				}
			}
		}
	}
	return hits
}

// joinedText is the text of a message with several text blocks, "" otherwise.
func joinedText(content any) string {
	parts, _ := content.([]any)
	if len(parts) < 2 {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		if pm, _ := p.(map[string]any); pm["type"] == "text" {
			s, _ := pm["text"].(string)
			b.WriteString(s)
		}
	}
	return b.String()
}

const maxCapture = 64 << 10

// capture accumulates a conversation for projects with record_content.
type capture struct {
	request   string
	response  strings.Builder
	truncated bool
}

func newCapture(raw []byte) *capture {
	c := &capture{request: string(raw)}
	if len(c.request) > maxCapture {
		c.request, c.truncated = c.request[:maxCapture], true
	}
	return c
}

func (c *capture) add(s string) {
	if c == nil || s == "" {
		return
	}
	if room := maxCapture - c.response.Len(); room <= 0 {
		c.truncated = true
		return
	} else if len(s) > room {
		s, c.truncated = s[:room], true
	}
	c.response.WriteString(s)
}

// addChunk extracts generated text from one streamed SSE data payload
// (OpenAI delta.content / text, Anthropic delta.text).
func (c *capture) addChunk(data []byte) {
	if c == nil {
		return
	}
	var ch struct {
		Choices []struct {
			Delta struct {
				Content string `json:"content"`
			} `json:"delta"`
			Text string `json:"text"`
		} `json:"choices"`
		Delta struct {
			Text string `json:"text"`
		} `json:"delta"`
	}
	if json.Unmarshal(data, &ch) != nil {
		return
	}
	for _, x := range ch.Choices {
		c.add(x.Delta.Content)
		c.add(x.Text)
	}
	c.add(ch.Delta.Text)
}

func newRequestID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// prefixKey hashes the leading part of a generation request (system prompt and
// first messages, up to 2KB) for prefix-affinity routing; 0 when there is none.
func prefixKey(body map[string]any) uint64 {
	var b strings.Builder
	add := func(v any) {
		if b.Len() >= 2048 {
			return
		}
		raw, _ := json.Marshal(v)
		b.Write(raw)
	}
	if s, ok := body["system"]; ok {
		add(s)
	}
	if msgs, ok := body["messages"].([]any); ok {
		for _, m := range msgs {
			add(m)
		}
	} else if p, ok := body["prompt"]; ok {
		add(p)
	}
	if b.Len() < 256 { // too short to benefit from prefix caching
		return 0
	}
	s := b.String()
	if len(s) > 2048 {
		s = s[:2048]
	}
	h := uint64(0xcbf29ce484222325)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 0x100000001b3
	}
	if h == 0 {
		h = 1
	}
	return h
}
