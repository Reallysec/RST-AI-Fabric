// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// Content safety beyond keywords and PII in requests: reply screening
// (guard_output.go), prompt-injection rules and an external moderation
// service. Everything here is off until an administrator turns it on.
//
// ScreenBody is the one place a request is screened. Every entry point that
// sends user content to a model must call it, or ScreenText for bare text.

// OutputConfig applies the keyword list to model replies. It does not depend
// on SafetyConfig.Enabled, which is about requests.
type OutputConfig struct {
	Enabled bool   `json:"enabled"`
	Action  string `json:"action"` // "mask" | "block"
}

// InjectionConfig turns on the built-in prompt-injection rules (FindInjection).
type InjectionConfig struct {
	Enabled bool   `json:"enabled"`
	Action  string `json:"action"` // "log" | "block"
}

// ModerationConfig is an external HTTP service asked to judge text.
type ModerationConfig struct {
	Enabled   bool   `json:"enabled"`
	URL       string `json:"url"`
	Input     bool   `json:"input"`  // ask about requests
	Output    bool   `json:"output"` // ask about replies (not streamed ones)
	TimeoutMS int    `json:"timeout_ms"`
	OnError   string `json:"on_error"` // no usable answer: "allow" (fail open) | "block" (fail closed)
	// TokenSealed is the bearer token as stored (keyvault); the API never returns it.
	TokenSealed string `json:"token_sealed,omitempty"`
	// Token is the decrypted token, set by the control plane at load time only.
	Token string `json:"-"`
}

// The two checks below are implemented outside the gateway (ee/guard) and set
// before it loads its settings; nil = not part of this edition.
var (
	// FindInjection returns the names of the prompt-injection rules text matches.
	FindInjection func(text string) []string
	// NewModerator connects to an external moderation service.
	NewModerator func(ModerationConfig) Moderator
)

// Moderator asks an external service about the text of a request ("input") or
// reply ("output").
type Moderator interface {
	Check(ctx context.Context, stage, text, project, model string) Verdict
}

// Verdict is what the service said; at most one of the flags is set, none
// means allowed.
type Verdict struct {
	Blocked     bool
	Reason      string // from the service, shortened; only with Blocked
	Unavailable bool   // no usable answer
	Canceled    bool   // the client went away meanwhile
}

// moderation is a Moderator with the parts of its setting the gateway applies.
type moderation struct {
	Moderator
	input, output, failClosed bool
}

func compileModeration(c *ModerationConfig) *moderation {
	if c == nil || !c.Enabled || c.URL == "" || !c.Input && !c.Output {
		return nil
	}
	if NewModerator == nil {
		slog.Warn("external moderation is turned on in the settings, but this edition does not include it")
		return nil
	}
	return &moderation{Moderator: NewModerator(*c), input: c.Input, output: c.Output, failClosed: c.OnError == "block"}
}

const (
	DefaultModerationTimeoutMS = 3000
	MinModerationTimeoutMS     = 200
	MaxModerationTimeoutMS     = 10000
)

// ---------- requests ----------

// Screening is the outcome of screening input. The zero value means the text
// may be sent (possibly masked in place).
type Screening struct {
	// Set when the request must be refused; pass them to writeError.
	Status             int
	Type, Code, Reason string
	// Notes are findings that did not stop the request, for RequestLog.SafetyNote.
	Notes []string
	// PIIMasked counts masked personal-information values (X-PII-Masked).
	PIIMasked int
}

// Blocked reports whether the request must be refused.
func (s *Screening) Blocked() bool { return s.Code != "" }

func (s *Screening) block(code, reason string) {
	s.Status, s.Type, s.Code, s.Reason = http.StatusBadRequest, "invalid_request_error", code, reason
}

// ScreenBody runs every input check on a request body in a client format
// (chat, completions, Anthropic messages, embeddings, ...): blocked words, PII,
// prompt injection, then the external service. Masking edits body in place.
// project is the project ID. ctx is the client's: when it ends, the request is
// refused with client_closed.
func (g *Gateway) ScreenBody(ctx context.Context, project, model string, body map[string]any) Screening {
	s := g.screenLocal(body)
	cs := g.safety.Load()
	if s.Blocked() || cs == nil || cs.moderation == nil || !cs.moderation.input {
		return s
	}
	text := moderationText(body)
	if text == "" {
		return s
	}
	v := cs.moderation.Check(ctx, "input", text, project, model)
	switch {
	case v.Canceled:
		s.Status, s.Type, s.Code, s.Reason = 499, "invalid_request_error", "client_closed", "client closed the request"
	case v.Unavailable && cs.moderation.failClosed:
		s.Status, s.Type, s.Code, s.Reason = http.StatusServiceUnavailable, "server_error", codeModerationUnavailable, "the content moderation service is unavailable, retry later"
	case v.Unavailable:
		s.Notes = append(s.Notes, "moderation_failed:input")
	case v.Blocked:
		s.block(codeModerationBlocked, withReason("request was blocked by the content moderation service", v.Reason))
	}
	return s
}

// ScreenText is ScreenBody for one piece of untrusted text outside a chat
// request: an image prompt, text to speak, a tool call's arguments or result.
// It returns the text to use, masked where the policy says so. JSON text stays
// valid when PII in it is masked.
func (g *Gateway) ScreenText(ctx context.Context, project, model, text string) (string, Screening) {
	body := map[string]any{"prompt": text}
	s := g.ScreenBody(ctx, project, model, body)
	return body["prompt"].(string), s
}

// screenLocal runs the checks that need no external call. Token counting
// (count_tokens.go) uses it alone: it must answer fast, and the request it
// precedes is screened in full.
func (g *Gateway) screenLocal(body map[string]any) Screening {
	var s Screening
	cs := g.safety.Load()
	if cs == nil {
		return s
	}
	// Let through even when a check is set to block: embedding clients such as
	// LangChain's OpenAIEmbeddings send token ids by default.
	if cs.screensRequests() && hasTokenIDs(body) {
		s.Notes = append(s.Notes, "unscreened:token_ids")
	}
	if cs.screensReplies() { // these make vLLM spell the reply out in token ids, past any masking
		delete(body, "return_token_ids")
		delete(body, "return_tokens_as_token_ids")
	}
	if hits := g.screen(body); len(hits) > 0 {
		s.block("content_blocked", "request contains blocked words: "+strings.Join(hits, ", "))
		return s
	}
	kinds, masked := g.screenPII(body)
	if s.PIIMasked = masked; len(kinds) > 0 {
		s.block("pii_blocked", piiBlockMessage(kinds))
		return s
	}
	if cs.injection == "" {
		return s
	}
	typed, other := findInjection(body)
	if cs.injection == "block" && len(typed) > 0 {
		s.block(codeInjectionBlocked, "request looks like a prompt injection (rule: "+injectionRules(typed)+")")
		return s
	}
	maps.Copy(typed, other)
	if len(typed) > 0 {
		s.Notes = append(s.Notes, "injection:"+injectionRules(typed))
	}
	return s
}

// screensRequests reports whether any check reads the text of requests.
func (cs *compiledSafety) screensRequests() bool {
	return cs.matcher != nil || cs.pii != nil || cs.injection != "" || cs.moderation != nil && cs.moderation.input
}

// screensReplies reports whether any check reads or rewrites replies.
func (cs *compiledSafety) screensReplies() bool {
	return cs.output != nil || cs.pii != nil && cs.pii.output || cs.moderation != nil && cs.moderation.output
}

// promptFields take text in completions, embeddings, rerank and score requests.
var promptFields = []string{"prompt", "input", "query", "queries", "documents", "items", "text_1", "text_2", "data_1", "data_2"}

// hasTokenIDs reports whether a request gives its text in a form no check can
// read: token ids ([1,2] or [[1,2],[3]]), or vLLM's prompt_embeds. An array in
// an array is refused whatever it holds: only token ids are written that way,
// and a server may read [["1","2"]] as numbers too.
func hasTokenIDs(body map[string]any) bool {
	if body["prompt_embeds"] != nil {
		return true
	}
	for _, f := range promptFields {
		list, _ := body[f].([]any)
		for _, v := range list {
			switch v.(type) {
			case json.Number, float64, bool, []any:
				return true
			}
		}
	}
	return false
}

type injectionKinds = map[string]bool

// findInjection checks the untrusted text of a request: user and tool
// messages, and a bare prompt. System prompts are the application's own, and
// assistant turns are the model's.
//
// typed is what was found in the words of the latest user turn, or in a bare
// prompt. Only that may refuse a request: a match in an older turn (other)
// would fail every later turn of the conversation, and tool results and
// documents often just quote such phrases.
func findInjection(body map[string]any) (typed, other injectionKinds) {
	typed, other = injectionKinds{}, injectionKinds{}
	check := func(seen injectionKinds, v any) {
		// One message is checked as a whole: its parts reach the model together.
		for _, k := range FindInjection(strings.Join(texts(v), " ")) {
			seen[k] = true
		}
	}
	msgs, _ := body["messages"].([]any)
	role := func(i int) string {
		m, _ := msgs[i].(map[string]any)
		r, _ := m["role"].(string)
		return r
	}
	latest := len(msgs)
	for latest > 0 && role(latest-1) == "assistant" { // the beginning of the answer, given by the client
		latest--
	}
	for latest > 0 && role(latest-1) != "assistant" {
		latest--
	}
	for i, m := range msgs {
		mm, _ := m.(map[string]any)
		switch role(i) {
		case "system", "developer", "assistant":
		case "tool", "function":
			check(other, mm["content"])
		default:
			words, quoted := splitContent(mm["content"])
			if i >= latest {
				check(typed, words)
			} else {
				check(other, words)
			}
			check(other, quoted)
		}
	}
	check(typed, body["prompt"])
	return typed, other
}

// splitContent separates the text of a user message from what came with it:
// tool results, documents and other parts.
func splitContent(content any) (words, quoted []any) {
	parts, ok := content.([]any)
	if !ok {
		return []any{content}, nil
	}
	for _, p := range parts {
		pm, isMap := p.(map[string]any)
		if typ, _ := pm["type"].(string); isMap && typ != "text" && typ != "" {
			quoted = append(quoted, p)
		} else {
			words = append(words, p)
		}
	}
	return words, quoted
}

// injectionRules lists the rules found, in a fixed order.
func injectionRules(seen injectionKinds) string {
	return strings.Join(slices.Sorted(maps.Keys(seen)), ",")
}

// texts lists the strings of v that visitTexts would visit, in a fixed order.
func texts(v any) []string { return textsIn(v, false) }

func textsIn(v any, args bool) []string {
	var out []string
	switch tv := v.(type) {
	case string:
		if tv != "" {
			out = append(out, tv)
		}
	case []any:
		for _, x := range tv {
			out = append(out, textsIn(x, args)...)
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(tv)) {
			if !args && skipped(tv, k) {
				continue
			}
			out = append(out, textsIn(tv[k], args || isToolInput(tv, k))...)
		}
	}
	return out
}

// notPromptKeys are top-level request fields that never reach the model as text.
var notPromptKeys = map[string]bool{"user": true, "metadata": true, "tool_choice": true, "reasoning_effort": true,
	"service_tier": true, "safety_identifier": true, "prompt_cache_key": true, "stream_options": true}

// moderationText is the text of a request sent to the external service:
// everything the model would read, tool definitions included.
func moderationText(body map[string]any) string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(body)) {
		if !notPromptKeys[k] && !skipKeys[k] {
			out = append(out, texts(body[k])...)
		}
	}
	return strings.Join(out, "\n")
}

// Error codes and log prefixes of this file's checks.
const (
	codeInjectionBlocked      = "prompt_injection_blocked"
	codeModerationBlocked     = "moderation_blocked"
	codeModerationUnavailable = "moderation_unavailable"
	codeOutputBlocked         = "output_blocked"
)

func withReason(msg, reason string) string {
	if reason == "" {
		return msg
	}
	return msg + ": " + reason
}
