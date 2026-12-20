// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
)

// OpenAI Responses API (POST /v1/responses) on top of chat completions.
//
// The gateway serves Responses statelessly: the request is converted to a
// chat completion before anything else looks at it (content safety, PII,
// limits, routing, any upstream provider), and the chat completion that comes
// back is converted into a Response only when it is written to the client.
// So metering, content capture and output masking keep working on the chat
// format. Nothing is stored: previous_response_id, conversations and
// background mode are rejected, and clients send the whole conversation in
// input (as with store=false).

// ResponsesToChat converts a Responses request body into a chat completions
// body. The error is a client-facing reason for an unsupported request.
func ResponsesToChat(in map[string]any) (map[string]any, error) {
	if id := str(in["previous_response_id"]); id != "" {
		return nil, errors.New("previous_response_id is not supported: responses are not stored; send the whole conversation in input")
	}
	if c := in["conversation"]; c != nil && c != "" {
		return nil, errors.New("conversation is not supported: responses are not stored; send the whole conversation in input")
	}
	if in["background"] == true {
		return nil, errors.New("background mode is not supported")
	}
	out := obj{}
	var msgs []any
	if s := textOf(in["instructions"]); s != "" {
		msgs = append(msgs, obj{"role": "system", "content": s})
	}
	switch v := in["input"].(type) {
	case string:
		msgs = append(msgs, obj{"role": "user", "content": v})
	case []any:
		var err error
		if msgs, err = responsesItems(msgs, v); err != nil {
			return nil, err
		}
	case nil:
	default:
		return nil, errors.New("input must be a string or an array of items")
	}
	msgs = leadingSystem(msgs)
	if msgs == nil {
		msgs = []any{}
	}
	out["messages"] = msgs

	if v := in["max_output_tokens"]; v != nil {
		out["max_tokens"] = v
	}
	copyKeys(out, in, "temperature", "top_p", "parallel_tool_calls", "seed",
		// vLLM sampling extras clients may send along
		"top_k", "min_p", "presence_penalty", "frequency_penalty", "repetition_penalty", "stop", "chat_template_kwargs")
	if in["stream"] == true {
		out["stream"] = true
	}
	if u := str(in["user"]); u != "" {
		out["user"] = u
	} else if u := str(in["safety_identifier"]); u != "" {
		out["user"] = u
	}
	if r := asObj(in["reasoning"]); r != nil {
		switch e := str(r["effort"]); e {
		case "low", "medium", "high": // the values OpenAI-compatible servers accept
			out["reasoning_effort"] = e
		}
	}
	if f := asObj(asObj(in["text"])["format"]); f != nil {
		switch str(f["type"]) {
		case "json_object":
			out["response_format"] = obj{"type": "json_object"}
		case "json_schema":
			js := obj{"name": str(f["name"]), "schema": f["schema"]}
			if js["name"] == "" {
				js["name"] = "response"
			}
			copyKeys(js, f, "strict", "description")
			out["response_format"] = obj{"type": "json_schema", "json_schema": js}
		}
	}

	if tools := chatTools(asArr(in["tools"])); len(tools) > 0 {
		out["tools"] = tools
		switch tc := in["tool_choice"].(type) {
		case string:
			if tc == "auto" || tc == "none" || tc == "required" {
				out["tool_choice"] = tc
			}
		case map[string]any:
			if t := str(tc["type"]); (t == "function" || t == "custom") && str(tc["name"]) != "" {
				out["tool_choice"] = obj{"type": "function", "function": obj{"name": chatToolName(str(tc["namespace"]), str(tc["name"]))}}
			}
		}
	} else {
		delete(out, "parallel_tool_calls")
	}
	return out, nil
}

// Tools. Chat completions only know flat function tools, so the Responses
// tool kinds Codex and other agents use are mapped onto them:
//   - function: as is;
//   - namespace (a named group of tools, e.g. one MCP server): each member
//     becomes a function named "<namespace>__<name>";
//   - custom (free-form text input, optionally constrained by a grammar,
//     e.g. apply_patch): a function with one string argument "input", the
//     grammar added to its description.
// Hosted tools (web_search, file_search, code_interpreter, mcp, ...) need
// OpenAI's servers and are left out. The model's calls are mapped back with
// toolRefs built from the same request.

// toolRef is the Responses tool behind a chat function name.
type toolRef struct {
	namespace, name string
	custom          bool
}

func chatToolName(namespace, name string) string {
	if namespace == "" {
		return name
	}
	return namespace + "__" + name
}

// eachTool calls f for every function or custom tool, members of namespaces
// included, with its chat function name.
func eachTool(tools []any, f func(chatName string, ref toolRef, t obj)) {
	for _, raw := range tools {
		t := asObj(raw)
		switch str(t["type"]) {
		case "function", "custom":
			ref := toolRef{name: str(t["name"]), custom: str(t["type"]) == "custom"}
			if fn := asObj(t["function"]); fn != nil { // chat-style tool sent to /v1/responses
				ref.name = str(fn["name"])
			}
			f(ref.name, ref, t)
		case "namespace":
			ns := str(t["name"])
			for _, m := range asArr(t["tools"]) {
				mt := asObj(m)
				if typ := str(mt["type"]); typ == "function" || typ == "custom" {
					ref := toolRef{namespace: ns, name: str(mt["name"]), custom: typ == "custom"}
					f(chatToolName(ns, ref.name), ref, mt)
				}
			}
		}
	}
}

// chatTools converts Responses tools into chat function tools.
func chatTools(tools []any) []any {
	var out []any
	eachTool(tools, func(name string, ref toolRef, t obj) {
		if fn := asObj(t["function"]); fn != nil {
			out = append(out, obj{"type": "function", "function": fn})
			return
		}
		fn := obj{"name": name}
		copyKeys(fn, t, "description")
		if ref.custom {
			desc := str(t["description"])
			if f := asObj(t["format"]); str(f["type"]) == "grammar" && str(f["definition"]) != "" {
				desc += "\n\nThe input must follow this " + firstNonEmpty(str(f["syntax"]), "formal") + " grammar:\n" + str(f["definition"])
			}
			fn["description"] = strings.TrimSpace(desc)
			fn["parameters"] = obj{"type": "object", "required": []any{"input"},
				"properties": obj{"input": obj{"type": "string", "description": "The raw input of the tool, exactly as its description specifies."}}}
		} else {
			copyKeys(fn, t, "strict")
			if p := t["parameters"]; p != nil {
				fn["parameters"] = p
			} else {
				fn["parameters"] = obj{"type": "object", "properties": obj{}}
			}
		}
		out = append(out, obj{"type": "function", "function": fn})
	})
	return out
}

// toolRefs maps the chat function names of a request's tools back to them.
func toolRefs(req map[string]any) map[string]toolRef {
	refs := map[string]toolRef{}
	eachTool(asArr(req["tools"]), func(name string, ref toolRef, _ obj) { refs[name] = ref })
	return refs
}

// customInput is the free-form input of a custom tool call from the chat
// function arguments {"input": "..."}; arguments that are not that object
// are passed on as they are.
func customInput(args string) string {
	if m, err := decode([]byte(args)); err == nil {
		if v, ok := m["input"].(string); ok {
			return v
		}
	}
	return args
}

// leadingSystem merges every system message (instructions, and system or
// developer items anywhere in the input: Codex adds developer messages
// mid-conversation) into one leading system message, in order. Qwen-style
// chat templates reject a system message that is not first.
func leadingSystem(msgs []any) []any {
	var system []string
	rest := make([]any, 0, len(msgs))
	for _, m := range msgs {
		mm := asObj(m)
		if str(mm["role"]) != "system" {
			rest = append(rest, m)
			continue
		}
		if t := textOf(mm["content"]); t != "" {
			system = append(system, t)
		}
	}
	if len(system) == 0 {
		return rest
	}
	return append([]any{obj{"role": "system", "content": strings.Join(system, "\n\n")}}, rest...)
}

// responsesItems appends the chat messages for Responses input items.
func responsesItems(msgs []any, items []any) ([]any, error) {
	// lastAssistant is the assistant message function calls attach to: chat
	// wants tool calls on the assistant turn, followed by their tool messages.
	var lastAssistant obj
	for _, raw := range items {
		it := asObj(raw)
		if it == nil {
			continue
		}
		typ := str(it["type"])
		if typ == "" && it["role"] != nil {
			typ = "message"
		}
		switch typ {
		case "message":
			role := str(it["role"])
			if role == "developer" {
				role = "system" // not every chat template knows the developer role
			}
			if role == "assistant" {
				lastAssistant = obj{"role": "assistant", "content": textOf(responsesParts(it["content"]))}
				msgs = append(msgs, lastAssistant)
				continue
			}
			lastAssistant = nil
			content := it["content"]
			if _, ok := content.(string); !ok {
				parts := responsesParts(content)
				if len(parts) == 0 {
					continue
				}
				if role == "system" {
					content = textOf(parts)
				} else {
					content = simplifyParts(parts)
				}
			}
			msgs = append(msgs, obj{"role": role, "content": content})
		case "function_call", "custom_tool_call":
			args := firstNonEmpty(str(it["arguments"]), "{}")
			if typ == "custom_tool_call" {
				b, _ := marshalNoEscape(obj{"input": str(it["input"])})
				args = string(b)
			}
			call := obj{"id": firstNonEmpty(str(it["call_id"]), str(it["id"])), "type": "function",
				"function": obj{"name": chatToolName(str(it["namespace"]), str(it["name"])), "arguments": args}}
			if lastAssistant == nil {
				lastAssistant = obj{"role": "assistant", "content": nil}
				msgs = append(msgs, lastAssistant)
			}
			calls, _ := lastAssistant["tool_calls"].([]any)
			lastAssistant["tool_calls"] = append(calls, call)
			if lastAssistant["content"] == "" {
				lastAssistant["content"] = nil
			}
		case "function_call_output", "custom_tool_call_output":
			out := it["output"]
			if _, ok := out.(string); !ok {
				out = textOf(responsesParts(out))
			}
			msgs = append(msgs, obj{"role": "tool", "tool_call_id": str(it["call_id"]), "content": out})
			// Anything after a tool result starts a new turn: a function_call
			// after an output is a sequential call the model made having seen
			// the result, so it gets its own assistant message. Parallel calls
			// (all calls before any output) still share one assistant turn.
			lastAssistant = nil
		case "item_reference":
			return nil, errors.New("item_reference is not supported: responses are not stored; send the items themselves")
		default:
			// reasoning items, hosted tool calls: nothing a chat completion can take
		}
	}
	return msgs, nil
}

// responsesParts converts Responses content parts into chat content parts.
func responsesParts(content any) []any {
	if s, ok := content.(string); ok {
		if s == "" {
			return nil
		}
		return []any{obj{"type": "text", "text": s}}
	}
	var out []any
	for _, p := range asArr(content) {
		pm := asObj(p)
		switch str(pm["type"]) {
		case "input_text", "output_text", "text", "summary_text", "reasoning_text":
			if t := str(pm["text"]); t != "" {
				out = append(out, obj{"type": "text", "text": t})
			}
		case "refusal":
			if t := str(pm["refusal"]); t != "" {
				out = append(out, obj{"type": "text", "text": t})
			}
		case "input_image":
			u := str(pm["image_url"])
			if u == "" {
				u = str(asObj(pm["image_url"])["url"])
			}
			if u != "" {
				img := obj{"url": u}
				copyKeys(img, pm, "detail")
				out = append(out, obj{"type": "image_url", "image_url": img})
			}
		case "input_file":
			if d := str(pm["file_data"]); d != "" {
				f := obj{"file_data": d}
				copyKeys(f, pm, "filename")
				out = append(out, obj{"type": "file", "file": f})
			}
		}
	}
	return out
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Responses

// responseBase is the Response object without output and usage, echoing the
// request's settings the way the Responses API does.
func responseBase(id string, created int64, req map[string]any, status string) obj {
	r := obj{
		"id": id, "object": "response", "created_at": created, "status": status,
		"error": nil, "incomplete_details": nil, "model": str(req["model"]), "output": []any{},
		"parallel_tool_calls": req["parallel_tool_calls"] != false, "previous_response_id": nil,
		"store": false, "truncation": "disabled", "metadata": obj{}, "usage": nil,
		"instructions": nil, "max_output_tokens": nil, "temperature": nil, "top_p": nil, "user": nil,
		"tool_choice": "auto", "tools": []any{}, "text": obj{"format": obj{"type": "text"}},
		"reasoning": obj{"effort": nil, "summary": nil},
	}
	// Only settings are echoed. Fields holding user text (instructions, tools,
	// user, metadata) stay empty: req is the body as the client sent it, before
	// content-safety and PII masking, and must not hand raw values back.
	for _, k := range []string{"max_output_tokens", "temperature", "top_p", "tool_choice", "text", "reasoning"} {
		if v, ok := req[k]; ok && v != nil {
			r[k] = v
		}
	}
	return r
}

// responsesUsage converts chat usage into Responses usage.
func responsesUsage(u obj) obj {
	in, out := toInt(u["prompt_tokens"]), toInt(u["completion_tokens"])
	return obj{
		"input_tokens": in, "input_tokens_details": obj{"cached_tokens": toInt(asObj(u["prompt_tokens_details"])["cached_tokens"])},
		"output_tokens": out, "output_tokens_details": obj{"reasoning_tokens": toInt(asObj(u["completion_tokens_details"])["reasoning_tokens"])},
		"total_tokens": in + out,
	}
}

// finishStatus maps a chat finish_reason to a Response status and incomplete reason.
func finishStatus(finish string) (string, any) {
	switch finish {
	case "length":
		return "incomplete", obj{"reason": "max_output_tokens"}
	case "content_filter":
		return "incomplete", obj{"reason": "content_filter"}
	}
	return "completed", nil
}

func reasoningItem(id, text string) obj {
	return obj{"id": id, "type": "reasoning", "summary": []any{obj{"type": "summary_text", "text": text}}}
}

func messageItem(id, text, status string) obj {
	return obj{"id": id, "type": "message", "status": status, "role": "assistant",
		"content": []any{obj{"type": "output_text", "text": text, "annotations": []any{}, "logprobs": []any{}}}}
}

func functionCallItem(id, callID, name, args, status string) obj {
	return obj{"id": id, "type": "function_call", "status": status, "call_id": callID, "name": name, "arguments": args}
}

// toolCallItem is the output item for a call of the chat function name: a
// function_call (with its namespace) or a custom_tool_call.
func toolCallItem(refs map[string]toolRef, id, callID, name, args, status string) obj {
	ref, ok := refs[name]
	if !ok {
		return functionCallItem(id, callID, name, args, status)
	}
	if ref.custom {
		input := ""
		if status == "completed" {
			input = customInput(args)
		}
		return obj{"id": id, "type": "custom_tool_call", "status": status, "call_id": callID, "name": ref.name, "input": input}
	}
	item := functionCallItem(id, callID, ref.name, args, status)
	if ref.namespace != "" {
		item["namespace"] = ref.namespace
	}
	return item
}

// ChatToResponse converts a chat completion into a Response for the request req.
func ChatToResponse(b []byte, req map[string]any) ([]byte, error) {
	m, err := decode(b)
	if err != nil {
		return nil, err
	}
	choice := asObj(firstOf(m["choices"]))
	if choice == nil {
		return nil, errors.New("chat completion without choices")
	}
	msg := asObj(choice["message"])
	output := []any{}
	if r := reasoningOf(msg); r != "" {
		output = append(output, reasoningItem(randomID("rs_"), r))
	}
	calls := asArr(msg["tool_calls"])
	refs := toolRefs(req)
	if t := textOf(msg["content"]); t != "" || len(calls) == 0 {
		output = append(output, messageItem(randomID("msg_"), t, "completed"))
	}
	for _, tc := range calls {
		tcm := asObj(tc)
		fn := asObj(tcm["function"])
		output = append(output, toolCallItem(refs, randomID("fc_"), firstNonEmpty(str(tcm["id"]), randomID("call_")),
			str(fn["name"]), firstNonEmpty(str(fn["arguments"]), "{}"), "completed"))
	}
	status, incomplete := finishStatus(str(choice["finish_reason"]))
	id := "resp_" + strings.TrimPrefix(firstNonEmpty(str(m["id"]), randomID("")), "chatcmpl-")
	created := int64(toInt(m["created"]))
	if created == 0 {
		created = now()
	}
	r := responseBase(id, created, req, status)
	r["incomplete_details"] = incomplete
	r["output"] = output
	r["usage"] = responsesUsage(asObj(m["usage"]))
	if r["model"] == "" {
		r["model"] = str(m["model"])
	}
	return marshalNoEscape(r)
}

func marshalNoEscape(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// ResponsesStream turns chat completion chunks into Responses stream events
// (response.created ... response.completed). Feed takes the payload of one
// "data:" line; both methods return ready-to-write SSE bytes.
type ResponsesStream struct {
	req     map[string]any
	refs    map[string]toolRef
	id      string
	created int64
	seq     int
	started bool
	done    bool

	output []any // finished output items, in order
	cur    *streamItem
	tools  map[int]*streamItem // chat tool_calls index -> item
	usage  obj
	finish string
	buf    bytes.Buffer
}

type streamItem struct {
	kind         string // "reasoning", "message" or "function_call"
	id           string
	index        int
	text         strings.Builder
	callID, name string
	closed       bool
}

// NewResponsesStream starts a converter for the Responses request req.
func NewResponsesStream(req map[string]any) *ResponsesStream {
	return &ResponsesStream{req: req, refs: toolRefs(req), id: randomID("resp_"), created: now(), tools: map[int]*streamItem{}}
}

func (s *ResponsesStream) emit(typ string, v obj) {
	v["type"] = typ
	v["sequence_number"] = s.seq
	s.seq++
	b, _ := marshalNoEscape(v)
	s.buf.WriteString("event: ")
	s.buf.WriteString(typ)
	s.buf.WriteString("\ndata: ")
	s.buf.Write(b)
	s.buf.WriteString("\n\n")
}

func (s *ResponsesStream) take() []byte {
	out := append([]byte(nil), s.buf.Bytes()...)
	s.buf.Reset()
	return out
}

func (s *ResponsesStream) start() {
	if s.started {
		return
	}
	s.started = true
	s.emit("response.created", obj{"response": responseBase(s.id, s.created, s.req, "in_progress")})
	s.emit("response.in_progress", obj{"response": responseBase(s.id, s.created, s.req, "in_progress")})
}

// open starts a new output item, closing the current text/reasoning item.
func (s *ResponsesStream) open(kind string) *streamItem {
	s.closeCurrent()
	prefix := map[string]string{"reasoning": "rs_", "message": "msg_", "function_call": "fc_"}[kind]
	it := &streamItem{kind: kind, id: randomID(prefix), index: len(s.output) + s.openCount()}
	return it
}

// openCount is the number of items opened but not yet in output.
func (s *ResponsesStream) openCount() int {
	n := 0
	if s.cur != nil && !s.cur.closed {
		n++
	}
	for _, t := range s.tools {
		if !t.closed {
			n++
		}
	}
	return n
}

func (s *ResponsesStream) textItem(kind string) *streamItem {
	if s.cur != nil && !s.cur.closed && s.cur.kind == kind {
		return s.cur
	}
	s.closeTools()
	it := s.open(kind)
	s.cur = it
	if kind == "reasoning" {
		s.emit("response.output_item.added", obj{"output_index": it.index, "item": obj{"id": it.id, "type": "reasoning", "summary": []any{}}})
		s.emit("response.reasoning_summary_part.added", obj{"item_id": it.id, "output_index": it.index, "summary_index": 0,
			"part": obj{"type": "summary_text", "text": ""}})
	} else {
		s.emit("response.output_item.added", obj{"output_index": it.index,
			"item": obj{"id": it.id, "type": "message", "status": "in_progress", "role": "assistant", "content": []any{}}})
		s.emit("response.content_part.added", obj{"item_id": it.id, "output_index": it.index, "content_index": 0,
			"part": obj{"type": "output_text", "text": "", "annotations": []any{}, "logprobs": []any{}}})
	}
	return it
}

func (s *ResponsesStream) closeItem(it *streamItem) {
	if it == nil || it.closed {
		return
	}
	it.closed = true
	text := it.text.String()
	var item obj
	switch it.kind {
	case "reasoning":
		s.emit("response.reasoning_summary_text.done", obj{"item_id": it.id, "output_index": it.index, "summary_index": 0, "text": text})
		s.emit("response.reasoning_summary_part.done", obj{"item_id": it.id, "output_index": it.index, "summary_index": 0,
			"part": obj{"type": "summary_text", "text": text}})
		item = reasoningItem(it.id, text)
	case "message":
		s.emit("response.output_text.done", obj{"item_id": it.id, "output_index": it.index, "content_index": 0, "text": text, "logprobs": []any{}})
		s.emit("response.content_part.done", obj{"item_id": it.id, "output_index": it.index, "content_index": 0,
			"part": obj{"type": "output_text", "text": text, "annotations": []any{}, "logprobs": []any{}}})
		item = messageItem(it.id, text, "completed")
	case "function_call":
		args := firstNonEmpty(text, "{}")
		item = toolCallItem(s.refs, it.id, it.callID, it.name, args, "completed")
		if item["type"] == "custom_tool_call" {
			s.emit("response.custom_tool_call_input.done", obj{"item_id": it.id, "output_index": it.index, "input": item["input"]})
		} else {
			s.emit("response.function_call_arguments.done", obj{"item_id": it.id, "output_index": it.index, "name": item["name"], "arguments": args})
		}
	}
	s.emit("response.output_item.done", obj{"output_index": it.index, "item": item})
	s.output = append(s.output, item)
}

func (s *ResponsesStream) closeCurrent() {
	s.closeItem(s.cur)
}

func (s *ResponsesStream) closeTools() {
	for _, i := range slices.Sorted(maps.Keys(s.tools)) { // in tool index order, as they were opened
		s.closeItem(s.tools[i])
	}
}

// Feed converts one chat completion chunk ("data:" payload).
func (s *ResponsesStream) Feed(data []byte) []byte {
	if s.done {
		return nil
	}
	data = bytes.TrimSpace(data)
	if string(data) == "[DONE]" {
		s.finalize()
		return s.take()
	}
	d, err := decode(data)
	if err != nil {
		return nil
	}
	s.start()
	if er := d["error"]; er != nil {
		msg := str(asObj(er)["message"])
		if msg == "" {
			msg = str(er)
		}
		code := asObj(er)["code"]
		s.emit("error", obj{"code": code, "message": msg, "param": nil})
		r := responseBase(s.id, s.created, s.req, "failed")
		r["error"] = obj{"code": "server_error", "message": msg}
		r["output"] = s.output
		s.emit("response.failed", obj{"response": r})
		s.done = true
		return s.take()
	}
	if u := asObj(d["usage"]); u != nil {
		s.usage = u
	}
	choice := asObj(firstOf(d["choices"]))
	delta := asObj(choice["delta"])
	if r := reasoningOf(delta); r != "" {
		it := s.textItem("reasoning")
		it.text.WriteString(r)
		s.emit("response.reasoning_summary_text.delta", obj{"item_id": it.id, "output_index": it.index, "summary_index": 0, "delta": r})
	}
	if t := str(delta["content"]); t != "" {
		it := s.textItem("message")
		it.text.WriteString(t)
		s.emit("response.output_text.delta", obj{"item_id": it.id, "output_index": it.index, "content_index": 0, "delta": t, "logprobs": []any{}})
	}
	for _, tc := range asArr(delta["tool_calls"]) {
		tcm := asObj(tc)
		fn := asObj(tcm["function"])
		idx := toInt(tcm["index"])
		it := s.tools[idx]
		if it == nil {
			s.closeCurrent()
			it = s.open("function_call")
			it.callID = firstNonEmpty(str(tcm["id"]), randomID("call_"))
			it.name = str(fn["name"])
			s.tools[idx] = it
			s.emit("response.output_item.added", obj{"output_index": it.index,
				"item": toolCallItem(s.refs, it.id, it.callID, it.name, "", "in_progress")})
		}
		if args := str(fn["arguments"]); args != "" && !it.closed {
			it.text.WriteString(args)
			// A custom tool's input is the "input" string inside the JSON
			// arguments; it is sent whole when the call is done.
			if !s.refs[it.name].custom {
				s.emit("response.function_call_arguments.delta", obj{"item_id": it.id, "output_index": it.index, "delta": args})
			}
		}
	}
	if f := str(choice["finish_reason"]); f != "" {
		s.finish = f
	}
	return s.take()
}

func (s *ResponsesStream) finalize() {
	if s.done {
		return
	}
	s.start()
	s.closeCurrent()
	s.closeTools()
	if len(s.output) == 0 { // an empty answer is still a message
		it := s.textItem("message")
		s.closeItem(it)
	}
	status, incomplete := finishStatus(s.finish)
	r := responseBase(s.id, s.created, s.req, status)
	r["incomplete_details"] = incomplete
	r["output"] = s.output
	if s.usage != nil {
		r["usage"] = responsesUsage(s.usage)
	}
	s.done = true
	s.emit("response."+status, obj{"response": r})
}

// Close finishes a stream that ended without [DONE]: if the upstream said
// why it stopped, the response completes; otherwise it is reported failed.
func (s *ResponsesStream) Close() []byte {
	if s.done {
		return nil
	}
	if s.finish != "" {
		s.finalize()
		return s.take()
	}
	s.start()
	s.closeCurrent()
	s.closeTools()
	r := responseBase(s.id, s.created, s.req, "failed")
	r["error"] = obj{"code": "server_error", "message": "upstream stream ended unexpectedly"}
	r["output"] = s.output
	s.done = true
	s.emit("response.failed", obj{"response": r})
	return s.take()
}
