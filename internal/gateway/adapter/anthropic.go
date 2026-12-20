// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"encoding/json"
	"strings"
)

// ---------------------------------------------------------------------------
// Requests

// openAIToAnthropicRequest converts an OpenAI chat completions body into an
// Anthropic messages body (model is set by the caller).
func openAIToAnthropicRequest(in obj) obj {
	out := obj{}
	var system []string
	var msgs []obj // {role, content: []block}
	push := func(role string, blocks ...obj) {
		if len(blocks) == 0 {
			return
		}
		if n := len(msgs); n > 0 && msgs[n-1]["role"] == role { // Anthropic wants alternating turns
			msgs[n-1]["content"] = append(msgs[n-1]["content"].([]any), toAny(blocks)...)
			return
		}
		msgs = append(msgs, obj{"role": role, "content": toAny(blocks)})
	}
	for _, raw := range asArr(in["messages"]) {
		m := asObj(raw)
		switch str(m["role"]) {
		case "system", "developer":
			if t := textOf(m["content"]); t != "" {
				system = append(system, t)
			}
		case "user":
			push("user", openAIPartsToAnthropic(m["content"])...)
		case "assistant":
			var blocks []obj
			if t := textOf(m["content"]); t != "" {
				blocks = append(blocks, obj{"type": "text", "text": t})
			}
			for _, tc := range asArr(m["tool_calls"]) {
				tcm := asObj(tc)
				fn := asObj(tcm["function"])
				id := str(tcm["id"])
				if id == "" {
					id = randomID("toolu_")
				}
				blocks = append(blocks, obj{"type": "tool_use", "id": id, "name": str(fn["name"]), "input": parseArgs(str(fn["arguments"]))})
			}
			if fc := asObj(m["function_call"]); fc != nil { // legacy functions API
				blocks = append(blocks, obj{"type": "tool_use", "id": str(fc["name"]), "name": str(fc["name"]), "input": parseArgs(str(fc["arguments"]))})
			}
			push("assistant", blocks...)
		case "tool", "function":
			id := str(m["tool_call_id"])
			if id == "" {
				id = str(m["name"])
			}
			res := obj{"type": "tool_result", "tool_use_id": id}
			if s, ok := m["content"].(string); ok {
				res["content"] = s
			} else if parts := openAIPartsToAnthropic(m["content"]); len(parts) > 0 {
				res["content"] = toAny(parts)
			} else {
				res["content"] = ""
			}
			push("user", res)
		}
	}
	if len(system) > 0 {
		out["system"] = strings.Join(system, "\n\n")
	}
	if msgs == nil {
		msgs = []obj{}
	}
	out["messages"] = msgs

	switch {
	case in["max_tokens"] != nil:
		out["max_tokens"] = in["max_tokens"]
	case in["max_completion_tokens"] != nil:
		out["max_tokens"] = in["max_completion_tokens"]
	default:
		out["max_tokens"] = DefaultMaxTokens
	}
	if v, ok := toFloat(in["temperature"]); ok {
		if v > 1 { // OpenAI allows 0..2, Anthropic 0..1
			out["temperature"] = 1
		} else {
			out["temperature"] = in["temperature"]
		}
	}
	copyKeys(out, in, "top_p", "top_k")
	switch s := in["stop"].(type) {
	case string:
		if s != "" {
			out["stop_sequences"] = []string{s}
		}
	case []any:
		if len(s) > 0 {
			out["stop_sequences"] = s
		}
	}
	if in["stream"] == true {
		out["stream"] = true
	}
	if u := str(in["user"]); u != "" {
		out["metadata"] = obj{"user_id": u}
	}

	var tools []any
	for _, t := range asArr(in["tools"]) {
		fn := asObj(asObj(t)["function"])
		if fn == nil {
			continue
		}
		schema := fn["parameters"]
		if schema == nil {
			schema = obj{"type": "object", "properties": obj{}}
		}
		tool := obj{"name": str(fn["name"]), "input_schema": schema}
		if d := str(fn["description"]); d != "" {
			tool["description"] = d
		}
		tools = append(tools, tool)
	}
	for _, f := range asArr(in["functions"]) { // legacy functions API
		fm := asObj(f)
		schema := fm["parameters"]
		if schema == nil {
			schema = obj{"type": "object", "properties": obj{}}
		}
		tools = append(tools, obj{"name": str(fm["name"]), "description": str(fm["description"]), "input_schema": schema})
	}
	if len(tools) > 0 {
		out["tools"] = tools
		var choice obj
		switch tc := in["tool_choice"].(type) {
		case string:
			choice = map[string]obj{"auto": {"type": "auto"}, "none": {"type": "none"}, "required": {"type": "any"}}[tc]
		case map[string]any:
			if name := str(asObj(tc["function"])["name"]); name != "" {
				choice = obj{"type": "tool", "name": name}
			}
		}
		if in["parallel_tool_calls"] == false {
			if choice == nil {
				choice = obj{"type": "auto"}
			}
			if choice["type"] != "none" {
				choice["disable_parallel_tool_use"] = true
			}
		}
		if choice != nil {
			out["tool_choice"] = choice
		}
	}
	return out
}

// openAIPartsToAnthropic converts OpenAI message content into Anthropic blocks.
func openAIPartsToAnthropic(content any) []obj {
	switch c := content.(type) {
	case string:
		if c == "" {
			return nil
		}
		return []obj{{"type": "text", "text": c}}
	case []any:
		var out []obj
		for _, p := range c {
			pm := asObj(p)
			switch str(pm["type"]) {
			case "text", "input_text":
				if t := str(pm["text"]); t != "" {
					out = append(out, obj{"type": "text", "text": t})
				}
			case "image_url":
				u := str(pm["image_url"])
				if u == "" {
					u = str(asObj(pm["image_url"])["url"])
				}
				if mt, data, ok := parseDataURL(u); ok {
					out = append(out, obj{"type": "image", "source": obj{"type": "base64", "media_type": mt, "data": data}})
				} else if u != "" {
					out = append(out, obj{"type": "image", "source": obj{"type": "url", "url": u}})
				}
			}
		}
		return out
	}
	return nil
}

// systemText joins the text of a string or text-block system value.
func systemText(v any) []string {
	if s, ok := v.(string); ok {
		if s == "" {
			return nil
		}
		return []string{s}
	}
	var parts []string
	for _, b := range asArr(v) {
		if t := str(asObj(b)["text"]); t != "" {
			parts = append(parts, t)
		}
	}
	return parts
}

// anthropicToOpenAIRequest converts an Anthropic messages body into an
// OpenAI chat completions body (model is set by the caller).
//
// Anthropic accepts system-role entries inside messages (Claude Code 2.1.3xx
// sends one after the first user turn), but OpenAI-style chat templates such
// as Qwen's reject any system message that is not first. All system text is
// therefore merged, in order, into a single leading system message.
func anthropicToOpenAIRequest(in obj) obj {
	out := obj{}
	var msgs []any
	system := systemText(in["system"])
	for _, raw := range asArr(in["messages"]) {
		m := asObj(raw)
		role := str(m["role"])
		if role == "system" || role == "developer" {
			system = append(system, systemText(m["content"])...)
			continue
		}
		blocks := asArr(m["content"])
		if s, ok := m["content"].(string); ok {
			msgs = append(msgs, obj{"role": role, "content": s})
			continue
		}
		if role == "assistant" {
			var text []string
			var calls []any
			for _, b := range blocks {
				bm := asObj(b)
				switch str(bm["type"]) {
				case "text":
					text = append(text, str(bm["text"]))
				case "tool_use", "server_tool_use":
					args := mustJSON(bm["input"])
					if bm["input"] == nil {
						args = []byte("{}")
					}
					calls = append(calls, obj{"id": str(bm["id"]), "type": "function",
						"function": obj{"name": str(bm["name"]), "arguments": string(args)}})
				}
			}
			msg := obj{"role": "assistant"}
			if len(text) > 0 {
				msg["content"] = strings.Join(text, "")
			} else {
				msg["content"] = nil
			}
			if len(calls) > 0 {
				msg["tool_calls"] = calls
			}
			msgs = append(msgs, msg)
			continue
		}
		// user: tool results become tool messages, which must directly follow
		// the assistant's tool calls, so they go before the remaining parts.
		var parts []any
		for _, b := range blocks {
			bm := asObj(b)
			switch str(bm["type"]) {
			case "tool_result":
				content := toolResultText(bm["content"])
				if bm["is_error"] == true && content != "" {
					content = "Error: " + content
				}
				msgs = append(msgs, obj{"role": "tool", "tool_call_id": str(bm["tool_use_id"]), "content": content})
			case "text":
				if t := str(bm["text"]); t != "" {
					parts = append(parts, obj{"type": "text", "text": t})
				}
			case "image":
				src := asObj(bm["source"])
				switch str(src["type"]) {
				case "base64":
					parts = append(parts, obj{"type": "image_url", "image_url": obj{"url": "data:" + str(src["media_type"]) + ";base64," + str(src["data"])}})
				case "url":
					parts = append(parts, obj{"type": "image_url", "image_url": obj{"url": str(src["url"])}})
				}
			case "document":
				if src := asObj(bm["source"]); str(src["type"]) == "text" {
					parts = append(parts, obj{"type": "text", "text": str(src["data"])})
				}
			}
		}
		if len(parts) == 0 {
			continue
		}
		msgs = append(msgs, obj{"role": role, "content": simplifyParts(parts)})
	}
	if len(system) > 0 {
		msgs = append([]any{obj{"role": "system", "content": strings.Join(system, "\n\n")}}, msgs...)
	}
	if msgs == nil {
		msgs = []any{}
	}
	out["messages"] = msgs
	// priority is the gateway's vLLM scheduling hint, set from the key; without
	// it /v1/messages traffic would run at the default priority.
	copyKeys(out, in, "max_tokens", "temperature", "top_p", "priority")
	if s := asArr(in["stop_sequences"]); len(s) > 0 {
		out["stop"] = s
	}
	if in["stream"] == true {
		out["stream"] = true
		out["stream_options"] = obj{"include_usage": true} // needed for metering
	}
	if u := str(asObj(in["metadata"])["user_id"]); u != "" {
		out["user"] = u
	}
	var tools []any
	for _, t := range asArr(in["tools"]) {
		tm := asObj(t)
		if typ := str(tm["type"]); typ != "" && typ != "custom" {
			continue // Anthropic server tools (web search, bash, ...) have no OpenAI equivalent
		}
		fn := obj{"name": str(tm["name"])}
		if d := str(tm["description"]); d != "" {
			fn["description"] = d
		}
		if s := tm["input_schema"]; s != nil {
			fn["parameters"] = s
		} else {
			fn["parameters"] = obj{"type": "object", "properties": obj{}}
		}
		tools = append(tools, obj{"type": "function", "function": fn})
	}
	if len(tools) > 0 {
		out["tools"] = tools
		if tc := asObj(in["tool_choice"]); tc != nil {
			switch str(tc["type"]) {
			case "auto":
				out["tool_choice"] = "auto"
			case "any":
				out["tool_choice"] = "required"
			case "none":
				out["tool_choice"] = "none"
			case "tool":
				out["tool_choice"] = obj{"type": "function", "function": obj{"name": str(tc["name"])}}
			}
			if tc["disable_parallel_tool_use"] == true {
				out["parallel_tool_calls"] = false
			}
		}
	}
	return out
}

// toolResultText flattens an Anthropic tool_result content (string or blocks).
func toolResultText(c any) string {
	if s, ok := c.(string); ok {
		return s
	}
	var parts []string
	for _, b := range asArr(c) {
		bm := asObj(b)
		switch str(bm["type"]) {
		case "text":
			parts = append(parts, str(bm["text"]))
		case "image":
			parts = append(parts, "[image]")
		}
	}
	return strings.Join(parts, "\n")
}

// simplifyParts sends text-only content as a plain string, which every
// OpenAI-compatible server accepts.
func simplifyParts(parts []any) any {
	var text []string
	for _, p := range parts {
		pm := asObj(p)
		if pm["type"] != "text" {
			return parts
		}
		text = append(text, str(pm["text"]))
	}
	return strings.Join(text, "\n")
}

func toAny(blocks []obj) []any {
	out := make([]any, len(blocks))
	for i, b := range blocks {
		out[i] = b
	}
	return out
}

// ---------------------------------------------------------------------------
// Non-streaming responses

var anthropicStopToOpenAI = map[string]string{
	"end_turn": "stop", "stop_sequence": "stop", "pause_turn": "stop",
	"max_tokens": "length", "model_context_window_exceeded": "length",
	"tool_use": "tool_calls", "refusal": "content_filter",
}

func mapAnthropicStop(s string) string {
	if v, ok := anthropicStopToOpenAI[s]; ok {
		return v
	}
	return "stop"
}

var openAIFinishToAnthropic = map[string]string{
	"stop": "end_turn", "length": "max_tokens", "tool_calls": "tool_use",
	"function_call": "tool_use", "content_filter": "refusal",
}

func mapOpenAIFinish(s string) string {
	if v, ok := openAIFinishToAnthropic[s]; ok {
		return v
	}
	return "end_turn"
}

// anthropicInputTokens counts all prompt tokens, cached or not, as OpenAI does.
func anthropicInputTokens(u obj) int {
	return toInt(u["input_tokens"]) + toInt(u["cache_creation_input_tokens"]) + toInt(u["cache_read_input_tokens"])
}

func openAIUsage(in, out int) obj {
	return obj{"prompt_tokens": in, "completion_tokens": out, "total_tokens": in + out}
}

// anthropicToOpenAIResponse converts an Anthropic message into a chat completion.
func anthropicToOpenAIResponse(b []byte, model string) ([]byte, error) {
	m, err := decode(b)
	if err != nil {
		return nil, err
	}
	var text, thinking strings.Builder
	var calls []any
	for _, raw := range asArr(m["content"]) {
		bm := asObj(raw)
		switch str(bm["type"]) {
		case "text":
			text.WriteString(str(bm["text"]))
		case "thinking":
			thinking.WriteString(str(bm["thinking"]))
		case "tool_use":
			args := mustJSON(bm["input"])
			if bm["input"] == nil {
				args = []byte("{}")
			}
			calls = append(calls, obj{"id": str(bm["id"]), "type": "function",
				"function": obj{"name": str(bm["name"]), "arguments": string(args)}})
		}
	}
	msg := obj{"role": "assistant", "content": text.String()}
	if text.Len() == 0 && len(calls) > 0 {
		msg["content"] = nil
	}
	if thinking.Len() > 0 {
		msg["reasoning_content"] = thinking.String()
	}
	if len(calls) > 0 {
		msg["tool_calls"] = calls
	}
	if s := str(m["model"]); s != "" {
		model = s
	}
	u := asObj(m["usage"])
	in, out := anthropicInputTokens(u), toInt(u["output_tokens"])
	return json.Marshal(obj{
		"id": "chatcmpl-" + strings.TrimPrefix(str(m["id"]), "msg_"), "object": "chat.completion", "created": now(), "model": model,
		"choices": []any{obj{"index": 0, "message": msg, "finish_reason": mapAnthropicStop(str(m["stop_reason"]))}},
		"usage":   openAIUsage(in, out),
	})
}

// openAIToAnthropicResponse converts a chat completion into an Anthropic message.
func openAIToAnthropicResponse(b []byte, model string) ([]byte, error) {
	m, err := decode(b)
	if err != nil {
		return nil, err
	}
	choice := asObj(firstOf(m["choices"]))
	msg := asObj(choice["message"])
	content := []any{}
	if r := reasoningOf(msg); r != "" {
		content = append(content, obj{"type": "thinking", "thinking": r, "signature": ""})
	}
	if t := textOf(msg["content"]); t != "" {
		content = append(content, obj{"type": "text", "text": t})
	}
	for _, tc := range asArr(msg["tool_calls"]) {
		tcm := asObj(tc)
		fn := asObj(tcm["function"])
		id := str(tcm["id"])
		if id == "" {
			id = randomID("toolu_")
		}
		content = append(content, obj{"type": "tool_use", "id": id, "name": str(fn["name"]), "input": parseArgs(str(fn["arguments"]))})
	}
	if s := str(m["model"]); s != "" {
		model = s
	}
	u := asObj(m["usage"])
	id := str(m["id"])
	if id == "" {
		id = randomID("")
	}
	return json.Marshal(obj{
		"id": "msg_" + strings.TrimPrefix(id, "chatcmpl-"), "type": "message", "role": "assistant", "model": model,
		"content": content, "stop_reason": mapOpenAIFinish(str(choice["finish_reason"])), "stop_sequence": nil,
		"usage": obj{"input_tokens": toInt(u["prompt_tokens"]), "output_tokens": toInt(u["completion_tokens"])},
	})
}

func firstOf(v any) any {
	if a := asArr(v); len(a) > 0 {
		return a[0]
	}
	return nil
}

// reasoningOf reads the reasoning text vLLM/DeepSeek (reasoning_content) or
// OpenRouter-style servers (reasoning) attach to a message or delta.
func reasoningOf(m obj) string {
	if r := str(m["reasoning_content"]); r != "" {
		return r
	}
	return str(m["reasoning"])
}

// ---------------------------------------------------------------------------
// Streams

// anthropicToOpenAIStream turns Anthropic stream events into chat completion
// chunks, ending with a usage chunk and [DONE].
type anthropicToOpenAIStream struct {
	id, model string
	created   int64
	toolIdx   map[int]int // Anthropic block index -> OpenAI tool_calls index
	nTools    int
	in, out   int
	finish    string
	done      bool
}

func newAnthropicToOpenAIStream() *anthropicToOpenAIStream {
	return &anthropicToOpenAIStream{toolIdx: map[int]int{}, created: now(), id: randomID("chatcmpl-")}
}

func (s *anthropicToOpenAIStream) chunk(delta obj, finish any) event {
	return event{data: mustJSON(obj{"id": s.id, "object": "chat.completion.chunk", "created": s.created, "model": s.model,
		"choices": []any{obj{"index": 0, "delta": delta, "finish_reason": finish}}})}
}

func (s *anthropicToOpenAIStream) event(e event) []event {
	if s.done {
		return nil
	}
	d, err := decode(e.data)
	if err != nil {
		return nil
	}
	switch str(d["type"]) {
	case "message_start":
		msg := asObj(d["message"])
		if id := str(msg["id"]); id != "" {
			s.id = "chatcmpl-" + strings.TrimPrefix(id, "msg_")
		}
		s.model = str(msg["model"])
		u := asObj(msg["usage"])
		s.in, s.out = anthropicInputTokens(u), toInt(u["output_tokens"])
		return []event{s.chunk(obj{"role": "assistant", "content": ""}, nil)}
	case "content_block_start":
		cb := asObj(d["content_block"])
		switch str(cb["type"]) {
		case "tool_use":
			ti := s.nTools
			s.nTools++
			s.toolIdx[toInt(d["index"])] = ti
			return []event{s.chunk(obj{"tool_calls": []any{obj{"index": ti, "id": str(cb["id"]), "type": "function",
				"function": obj{"name": str(cb["name"]), "arguments": ""}}}}, nil)}
		case "text":
			if t := str(cb["text"]); t != "" {
				return []event{s.chunk(obj{"content": t}, nil)}
			}
		}
	case "content_block_delta":
		delta := asObj(d["delta"])
		switch str(delta["type"]) {
		case "text_delta":
			return []event{s.chunk(obj{"content": str(delta["text"])}, nil)}
		case "thinking_delta":
			return []event{s.chunk(obj{"reasoning_content": str(delta["thinking"])}, nil)}
		case "input_json_delta":
			if pj := str(delta["partial_json"]); pj != "" {
				ti := s.toolIdx[toInt(d["index"])]
				return []event{s.chunk(obj{"tool_calls": []any{obj{"index": ti, "function": obj{"arguments": pj}}}}, nil)}
			}
		}
	case "message_delta":
		u := asObj(d["usage"])
		if v := toInt(u["output_tokens"]); v > 0 {
			s.out = v
		}
		if v := anthropicInputTokens(u); v > s.in {
			s.in = v
		}
		if sr := str(asObj(d["delta"])["stop_reason"]); sr != "" {
			s.finish = mapAnthropicStop(sr)
			return []event{s.chunk(obj{}, s.finish)}
		}
	case "message_stop":
		s.done = true
		return []event{
			{data: mustJSON(obj{"id": s.id, "object": "chat.completion.chunk", "created": s.created, "model": s.model,
				"choices": []any{}, "usage": openAIUsage(s.in, s.out)})},
			{data: []byte("[DONE]")},
		}
	case "error":
		e := asObj(d["error"])
		return []event{{data: mustJSON(obj{"error": obj{"message": str(e["message"]), "type": str(e["type"])}})}}
	}
	return nil
}

func (s *anthropicToOpenAIStream) close() []event { return nil }

// openAIToAnthropicStream turns chat completion chunks into Anthropic
// stream events. Input tokens are only known at the end of an OpenAI
// stream, so message_delta carries both input and output tokens.
type openAIToAnthropicStream struct {
	model     string
	id        string
	started   bool
	block     int    // open content block index, -1 if none
	kind      string // "text", "thinking" or "tool"
	nextBlock int
	toolBlock map[int]int // OpenAI tool index -> Anthropic block index
	finish    string
	in, out   int
	haveUsage bool
	deltas    int
	done      bool
}

func newOpenAIToAnthropicStream(model string) *openAIToAnthropicStream {
	return &openAIToAnthropicStream{model: model, block: -1, toolBlock: map[int]int{}}
}

func anthropicEvent(name string, v obj) event {
	v["type"] = name
	return event{name: name, data: mustJSON(v)}
}

func (s *openAIToAnthropicStream) start(id, model string) []event {
	if s.started {
		return nil
	}
	s.started = true
	if model != "" {
		s.model = model
	}
	if id == "" {
		id = randomID("")
	}
	s.id = "msg_" + strings.TrimPrefix(id, "chatcmpl-")
	return []event{anthropicEvent("message_start", obj{"message": obj{
		"id": s.id, "type": "message", "role": "assistant", "model": s.model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil, "usage": obj{"input_tokens": 0, "output_tokens": 0},
	}})}
}

func (s *openAIToAnthropicStream) closeBlock() []event {
	if s.block < 0 {
		return nil
	}
	ev := anthropicEvent("content_block_stop", obj{"index": s.block})
	s.block, s.kind = -1, ""
	return []event{ev}
}

func (s *openAIToAnthropicStream) open(kind string, block obj) []event {
	evs := s.closeBlock()
	s.block, s.kind = s.nextBlock, kind
	s.nextBlock++
	return append(evs, anthropicEvent("content_block_start", obj{"index": s.block, "content_block": block}))
}

func (s *openAIToAnthropicStream) event(e event) []event {
	if s.done {
		return nil
	}
	if string(e.data) == "[DONE]" {
		return s.finalize()
	}
	d, err := decode(e.data)
	if err != nil {
		return nil
	}
	if er := d["error"]; er != nil {
		msg := str(asObj(er)["message"])
		if msg == "" {
			msg = str(er)
		}
		return []event{anthropicEvent("error", obj{"error": obj{"type": "api_error", "message": msg}})}
	}
	evs := s.start(str(d["id"]), str(d["model"]))
	if u := asObj(d["usage"]); u != nil {
		s.in, s.out, s.haveUsage = toInt(u["prompt_tokens"]), toInt(u["completion_tokens"]), true
	}
	choice := asObj(firstOf(d["choices"]))
	delta := asObj(choice["delta"])
	if r := reasoningOf(delta); r != "" {
		if s.kind != "thinking" {
			evs = append(evs, s.open("thinking", obj{"type": "thinking", "thinking": "", "signature": ""})...)
		}
		s.deltas++
		evs = append(evs, anthropicEvent("content_block_delta", obj{"index": s.block, "delta": obj{"type": "thinking_delta", "thinking": r}}))
	}
	if t := str(delta["content"]); t != "" {
		if s.kind != "text" {
			evs = append(evs, s.open("text", obj{"type": "text", "text": ""})...)
		}
		s.deltas++
		evs = append(evs, anthropicEvent("content_block_delta", obj{"index": s.block, "delta": obj{"type": "text_delta", "text": t}}))
	}
	for _, tc := range asArr(delta["tool_calls"]) {
		tcm := asObj(tc)
		fn := asObj(tcm["function"])
		idx := toInt(tcm["index"])
		bi, ok := s.toolBlock[idx]
		if !ok {
			id := str(tcm["id"])
			if id == "" {
				id = randomID("toolu_")
			}
			evs = append(evs, s.open("tool", obj{"type": "tool_use", "id": id, "name": str(fn["name"]), "input": obj{}})...)
			bi = s.block
			s.toolBlock[idx] = bi
		}
		if args := str(fn["arguments"]); args != "" {
			s.deltas++
			evs = append(evs, anthropicEvent("content_block_delta", obj{"index": bi, "delta": obj{"type": "input_json_delta", "partial_json": args}}))
		}
	}
	if f := str(choice["finish_reason"]); f != "" {
		s.finish = f
	}
	return evs
}

func (s *openAIToAnthropicStream) finalize() []event {
	evs := s.start("", "")
	evs = append(evs, s.closeBlock()...)
	out := s.out
	if !s.haveUsage {
		out = s.deltas // estimate: ~one token per delta
	}
	s.done = true
	return append(evs,
		anthropicEvent("message_delta", obj{"delta": obj{"stop_reason": mapOpenAIFinish(s.finish), "stop_sequence": nil},
			"usage": obj{"input_tokens": s.in, "output_tokens": out}}),
		anthropicEvent("message_stop", obj{}),
	)
}

// close finishes streams from servers that end without [DONE].
func (s *openAIToAnthropicStream) close() []event {
	if !s.done && s.finish != "" {
		return s.finalize()
	}
	return nil
}
