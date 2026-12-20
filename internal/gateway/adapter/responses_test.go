// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func mustDecode(t *testing.T, s string) obj {
	t.Helper()
	m, err := decode([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// roundTrip re-encodes v so json.Number and ints compare as JSON.
func roundTrip(t *testing.T, v any) any {
	t.Helper()
	return decodeAny(mustJSON(v))
}

func TestResponsesToChat(t *testing.T) {
	in := mustDecode(t, `{
		"model": "qwen3",
		"instructions": "Be brief.",
		"input": [
			{"role": "developer", "content": "Answer in Chinese."},
			{"type": "message", "role": "user", "content": [
				{"type": "input_text", "text": "What is in this picture?"},
				{"type": "input_image", "image_url": "data:image/png;base64,AAAA", "detail": "low"}]},
			{"type": "reasoning", "id": "rs_1", "summary": [{"type": "summary_text", "text": "thinking"}]},
			{"type": "message", "role": "assistant", "content": [{"type": "output_text", "text": "Let me look."}]},
			{"type": "function_call", "id": "fc_1", "call_id": "call_1", "name": "lookup", "arguments": "{\"q\":1}"},
			{"type": "function_call", "call_id": "call_2", "name": "now", "arguments": ""},
			{"type": "function_call_output", "call_id": "call_1", "output": "a cat"},
			{"type": "function_call_output", "call_id": "call_2", "output": [{"type": "input_text", "text": "noon"}]},
			{"role": "user", "content": "thanks"}
		],
		"max_output_tokens": 256,
		"temperature": 0.2,
		"stream": true,
		"store": false,
		"include": ["reasoning.encrypted_content"],
		"reasoning": {"effort": "high", "summary": "auto"},
		"text": {"format": {"type": "json_schema", "name": "out", "schema": {"type": "object"}, "strict": true}},
		"tools": [
			{"type": "function", "name": "lookup", "description": "Look up", "parameters": {"type": "object"}, "strict": true},
			{"type": "web_search"},
			{"type": "function", "function": {"name": "legacy", "parameters": {"type": "object"}}}
		],
		"tool_choice": {"type": "function", "name": "lookup"},
		"parallel_tool_calls": false,
		"safety_identifier": "u-1"
	}`)
	got, err := ResponsesToChat(in)
	if err != nil {
		t.Fatal(err)
	}
	want := mustDecode(t, `{
		"messages": [
			{"role": "system", "content": "Be brief.\n\nAnswer in Chinese."},
			{"role": "user", "content": [
				{"type": "text", "text": "What is in this picture?"},
				{"type": "image_url", "image_url": {"url": "data:image/png;base64,AAAA", "detail": "low"}}]},
			{"role": "assistant", "content": "Let me look.", "tool_calls": [
				{"id": "call_1", "type": "function", "function": {"name": "lookup", "arguments": "{\"q\":1}"}},
				{"id": "call_2", "type": "function", "function": {"name": "now", "arguments": "{}"}}]},
			{"role": "tool", "tool_call_id": "call_1", "content": "a cat"},
			{"role": "tool", "tool_call_id": "call_2", "content": "noon"},
			{"role": "user", "content": "thanks"}
		],
		"max_tokens": 256,
		"temperature": 0.2,
		"stream": true,
		"user": "u-1",
		"reasoning_effort": "high",
		"response_format": {"type": "json_schema", "json_schema": {"name": "out", "schema": {"type": "object"}, "strict": true}},
		"tools": [
			{"type": "function", "function": {"name": "lookup", "description": "Look up", "parameters": {"type": "object"}, "strict": true}},
			{"type": "function", "function": {"name": "legacy", "parameters": {"type": "object"}}}
		],
		"tool_choice": {"type": "function", "function": {"name": "lookup"}},
		"parallel_tool_calls": false
	}`)
	if g, w := roundTrip(t, got), roundTrip(t, want); !reflect.DeepEqual(g, w) {
		t.Errorf("chat body\n got %s\nwant %s", mustJSON(g), mustJSON(w))
	}
}

func TestResponsesToChatToolCallTurns(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"sequential calls get one assistant turn each",
			`[{"role":"user","content":"x"},
			  {"type":"function_call","call_id":"a","name":"f","arguments":"{}"},
			  {"type":"function_call_output","call_id":"a","output":"ra"},
			  {"type":"function_call","call_id":"b","name":"g","arguments":"{}"},
			  {"type":"function_call_output","call_id":"b","output":"rb"}]`,
			`[{"role":"user","content":"x"},
			  {"role":"assistant","content":null,"tool_calls":[{"id":"a","type":"function","function":{"name":"f","arguments":"{}"}}]},
			  {"role":"tool","tool_call_id":"a","content":"ra"},
			  {"role":"assistant","content":null,"tool_calls":[{"id":"b","type":"function","function":{"name":"g","arguments":"{}"}}]},
			  {"role":"tool","tool_call_id":"b","content":"rb"}]`},
		{"parallel calls share one assistant turn",
			`[{"role":"user","content":"x"},
			  {"type":"function_call","call_id":"a","name":"f","arguments":"{}"},
			  {"type":"function_call","call_id":"b","name":"g","arguments":"{}"},
			  {"type":"function_call_output","call_id":"a","output":"ra"},
			  {"type":"function_call_output","call_id":"b","output":"rb"}]`,
			`[{"role":"user","content":"x"},
			  {"role":"assistant","content":null,"tool_calls":[
			    {"id":"a","type":"function","function":{"name":"f","arguments":"{}"}},
			    {"id":"b","type":"function","function":{"name":"g","arguments":"{}"}}]},
			  {"role":"tool","tool_call_id":"a","content":"ra"},
			  {"role":"tool","tool_call_id":"b","content":"rb"}]`},
	} {
		got, err := ResponsesToChat(mustDecode(t, `{"input":`+tc.input+`}`))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if g, w := roundTrip(t, got["messages"]), decodeAny([]byte(tc.want)); !reflect.DeepEqual(g, w) {
			t.Errorf("%s\n got %s\nwant %s", tc.name, mustJSON(g), mustJSON(w))
		}
	}
}

func TestResponsesToChatSimpleAndUnsupported(t *testing.T) {
	got, err := ResponsesToChat(mustDecode(t, `{"model":"m","input":"hi","tools":[{"type":"web_search"}],"tool_choice":"required","parallel_tool_calls":true,"reasoning":{"effort":"minimal"}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"messages":[{"content":"hi","role":"user"}]}` // hosted tools and their settings dropped; minimal effort not forwarded
	if string(mustJSON(got)) != want {
		t.Errorf("got %s", mustJSON(got))
	}
	// A function call with no assistant text before it opens its own assistant turn.
	got, _ = ResponsesToChat(mustDecode(t, `{"input":[{"role":"user","content":"x"},{"type":"function_call","call_id":"c","name":"f","arguments":"{}"}]}`))
	msgs := asArr(got["messages"])
	if len(msgs) != 2 || asObj(msgs[1])["content"] != nil || len(asArr(asObj(msgs[1])["tool_calls"])) != 1 {
		t.Errorf("messages = %s", mustJSON(msgs))
	}
	for _, body := range []string{
		`{"input":"hi","previous_response_id":"resp_1"}`,
		`{"input":"hi","conversation":"conv_1"}`,
		`{"input":"hi","background":true}`,
		`{"input":[{"type":"item_reference","id":"msg_1"}]}`,
		`{"input":42}`,
	} {
		if _, err := ResponsesToChat(mustDecode(t, body)); err == nil {
			t.Errorf("%s: want an error", body)
		}
	}
}

func TestChatToResponse(t *testing.T) {
	deterministic(t)
	req := mustDecode(t, `{"model":"public","input":"hi","max_output_tokens":100,"tools":[{"type":"function","name":"get_weather"}]}`)
	b, err := ChatToResponse(readTestdata(t, "openai_chat_response.json"), req)
	if err != nil {
		t.Fatal(err)
	}
	r := mustDecode(t, string(b))
	if r["id"] != "resp_xyz" || r["object"] != "response" || r["status"] != "completed" || r["model"] != "public" ||
		toInt(r["max_output_tokens"]) != 100 || len(asArr(r["tools"])) != 0 {
		t.Errorf("response = %s", b)
	}
	out := asArr(r["output"])
	types := []string{}
	for _, it := range out {
		types = append(types, str(asObj(it)["type"]))
	}
	if strings.Join(types, ",") != "reasoning,message,function_call,function_call" {
		t.Fatalf("output types = %v", types)
	}
	if s := asObj(firstOf(asObj(out[0])["summary"])); s["text"] != "User wants weather." {
		t.Errorf("reasoning = %v", out[0])
	}
	if c := asObj(firstOf(asObj(out[1])["content"])); c["type"] != "output_text" || c["text"] != "Let me check." {
		t.Errorf("message = %v", out[1])
	}
	if fc := asObj(out[2]); fc["call_id"] != "call_9" || fc["name"] != "get_weather" || fc["arguments"] != `{"city":"Paris","days":2}` || fc["status"] != "completed" {
		t.Errorf("function_call = %v", fc)
	}
	u := asObj(r["usage"])
	if toInt(u["input_tokens"]) != 150 || toInt(u["output_tokens"]) != 42 || toInt(u["total_tokens"]) != 192 {
		t.Errorf("usage = %v", u)
	}

	b, _ = ChatToResponse([]byte(`{"id":"chatcmpl-2","model":"x","choices":[{"message":{"role":"assistant","content":"cut"},"finish_reason":"length"}],"usage":{"prompt_tokens":1,"completion_tokens":5}}`), req)
	r = mustDecode(t, string(b))
	if r["status"] != "incomplete" || asObj(r["incomplete_details"])["reason"] != "max_output_tokens" {
		t.Errorf("length response = %s", b)
	}
	if _, err := ChatToResponse([]byte(`{"choices":[]}`), req); err == nil {
		t.Error("want error for a chat completion without choices")
	}
}

type sseEvent struct {
	name string
	data obj
}

func parseSSE(t *testing.T, b []byte) []sseEvent {
	t.Helper()
	var out []sseEvent
	for _, block := range strings.Split(strings.TrimSpace(string(b)), "\n\n") {
		var ev sseEvent
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				ev.name = v
			} else if v, ok := strings.CutPrefix(line, "data: "); ok {
				ev.data = mustDecode(t, v)
			}
		}
		if ev.name != str(ev.data["type"]) {
			t.Errorf("event %q carries type %v", ev.name, ev.data["type"])
		}
		out = append(out, ev)
	}
	return out
}

// feed runs a chat SSE fixture through a ResponsesStream.
func feed(t *testing.T, s *ResponsesStream, sse []byte) []sseEvent {
	t.Helper()
	var out bytes.Buffer
	for _, line := range strings.Split(string(sse), "\n") {
		if d, ok := strings.CutPrefix(line, "data: "); ok {
			out.Write(s.Feed([]byte(d)))
		}
	}
	out.Write(s.Close())
	return parseSSE(t, out.Bytes())
}

func TestResponsesStream(t *testing.T) {
	deterministic(t)
	evs := feed(t, NewResponsesStream(mustDecode(t, `{"model":"public","stream":true}`)), readTestdata(t, "openai_stream.sse"))
	var names []string
	for i, e := range evs {
		names = append(names, e.name)
		if toInt(e.data["sequence_number"]) != i {
			t.Errorf("event %d (%s) has sequence_number %v", i, e.name, e.data["sequence_number"])
		}
	}
	want := []string{
		"response.created", "response.in_progress",
		"response.output_item.added", "response.reasoning_summary_part.added", "response.reasoning_summary_text.delta",
		"response.reasoning_summary_text.done", "response.reasoning_summary_part.done", "response.output_item.done",
		"response.output_item.added", "response.content_part.added", "response.output_text.delta", "response.output_text.delta",
		"response.output_text.done", "response.content_part.done", "response.output_item.done",
		"response.output_item.added", "response.function_call_arguments.delta", "response.function_call_arguments.delta",
		"response.output_item.added", "response.function_call_arguments.delta",
		"response.function_call_arguments.done", "response.output_item.done",
		"response.function_call_arguments.done", "response.output_item.done",
		"response.completed",
	}
	if strings.Join(names, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s", strings.Join(names, "\n"))
	}
	final := asObj(evs[len(evs)-1].data["response"])
	out := asArr(final["output"])
	if final["status"] != "completed" || final["model"] != "public" || len(out) != 4 {
		t.Fatalf("final response = %s", mustJSON(final))
	}
	for i, it := range out { // output_index of each item matches its position
		for _, e := range evs {
			if e.name == "response.output_item.added" && str(asObj(e.data["item"])["id"]) == str(asObj(it)["id"]) && toInt(e.data["output_index"]) != i {
				t.Errorf("item %d announced at output_index %v", i, e.data["output_index"])
			}
		}
	}
	if asObj(out[1])["content"] == nil || str(asObj(firstOf(asObj(out[1])["content"]))["text"]) != "Let me check." {
		t.Errorf("message item = %v", out[1])
	}
	if fc := asObj(out[2]); fc["arguments"] != `{"city": "Paris"}` || fc["call_id"] != "call_a" {
		t.Errorf("first call = %v", fc)
	}
	if fc := asObj(out[3]); fc["arguments"] != `{}` || fc["name"] != "get_time" {
		t.Errorf("second call = %v", fc)
	}
	if u := asObj(final["usage"]); toInt(u["input_tokens"]) != 30 || toInt(u["output_tokens"]) != 37 {
		t.Errorf("usage = %v", u)
	}
}

func TestResponsesStreamEnds(t *testing.T) {
	deterministic(t)
	chunk := func(delta, finish string) string {
		f := "null"
		if finish != "" {
			f = `"` + finish + `"`
		}
		return `data: {"id":"c","choices":[{"index":0,"delta":` + delta + `,"finish_reason":` + f + `}]}` + "\n"
	}
	last := func(evs []sseEvent) sseEvent { return evs[len(evs)-1] }

	// Truncated by max_tokens; no [DONE]: still completes, as incomplete.
	evs := feed(t, NewResponsesStream(obj{}), []byte(chunk(`{"content":"abc"}`, "")+chunk(`{}`, "length")))
	if e := last(evs); e.name != "response.incomplete" || asObj(asObj(e.data["response"])["incomplete_details"])["reason"] != "max_output_tokens" {
		t.Errorf("last event = %s %v", e.name, e.data)
	}
	// Cut off mid-stream: failed.
	evs = feed(t, NewResponsesStream(obj{}), []byte(chunk(`{"content":"abc"}`, "")))
	if e := last(evs); e.name != "response.failed" {
		t.Errorf("last event = %s", e.name)
	}
	// Upstream error chunk: error event, then failed.
	evs = feed(t, NewResponsesStream(obj{}), []byte(`data: {"error":{"message":"boom","code":"x"}}`+"\n"))
	if len(evs) < 2 || evs[len(evs)-2].name != "error" || evs[len(evs)-2].data["message"] != "boom" || last(evs).name != "response.failed" {
		t.Errorf("events = %v", evs)
	}
	// Empty answer: one empty message item.
	evs = feed(t, NewResponsesStream(obj{}), []byte(chunk(`{}`, "stop")+"data: [DONE]\n"))
	out := asArr(asObj(last(evs).data["response"])["output"])
	if last(evs).name != "response.completed" || len(out) != 1 || asObj(out[0])["type"] != "message" {
		t.Errorf("empty answer = %v", last(evs).data)
	}
}

// Guard: the converter emits JSON without HTML escaping (as upstreams do).
func TestResponsesNoHTMLEscape(t *testing.T) {
	b, _ := ChatToResponse([]byte(`{"choices":[{"message":{"content":"a<b>&c"},"finish_reason":"stop"}]}`), obj{})
	if !bytes.Contains(b, []byte(`a<b>&c`)) {
		t.Errorf("escaped: %s", b)
	}
	var v any
	if json.Unmarshal(b, &v) != nil {
		t.Error("invalid JSON")
	}
}

// Codex adds developer messages mid-conversation; Qwen-style chat templates
// accept a system message only first, so all of them join the instructions.
func TestResponsesMidConversationSystem(t *testing.T) {
	got, err := ResponsesToChat(mustDecode(t, `{"model":"m","instructions":"A",
		"input":[
			{"type":"message","role":"developer","content":[{"type":"input_text","text":"B"}]},
			{"type":"message","role":"user","content":"hi"},
			{"type":"function_call","call_id":"c1","name":"f","arguments":"{}"},
			{"type":"message","role":"developer","content":"C"},
			{"type":"function_call_output","call_id":"c1","output":"r"},
			{"type":"message","role":"system","content":[{"type":"input_text","text":"D"}]},
			{"type":"message","role":"user","content":"go"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := roundTrip(t, []any{
		obj{"role": "system", "content": "A\n\nB\n\nC\n\nD"},
		obj{"role": "user", "content": "hi"},
		obj{"role": "assistant", "content": nil, "tool_calls": []any{obj{"id": "c1", "type": "function", "function": obj{"name": "f", "arguments": "{}"}}}},
		obj{"role": "tool", "tool_call_id": "c1", "content": "r"},
		obj{"role": "user", "content": "go"},
	})
	if g := roundTrip(t, got["messages"]); !reflect.DeepEqual(g, want) {
		t.Errorf("messages\n got %s\nwant %s", mustJSON(g), mustJSON(want))
	}
}

// Codex sends MCP tools grouped in namespaces and free-form custom tools
// (apply_patch); both become chat functions and calls map back to them.
func TestResponsesCodexTools(t *testing.T) {
	deterministic(t)
	req := mustDecode(t, `{"model":"m","stream":true,
		"tools":[
			{"type":"function","name":"exec_command","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}}},
			{"type":"namespace","name":"mcp__repl","description":"REPL","tools":[
				{"type":"function","name":"js","description":"Run JS","parameters":{"type":"object","properties":{"code":{"type":"string"}}}}]},
			{"type":"custom","name":"apply_patch","description":"Edit files.","format":{"type":"grammar","syntax":"lark","definition":"start: patch"}},
			{"type":"web_search"}],
		"tool_choice":{"type":"function","namespace":"mcp__repl","name":"js"},
		"input":[
			{"type":"message","role":"user","content":"go"},
			{"type":"function_call","call_id":"c1","namespace":"mcp__repl","name":"js","arguments":"{\"code\":\"1\"}"},
			{"type":"function_call_output","call_id":"c1","output":"1"},
			{"type":"custom_tool_call","call_id":"c2","name":"apply_patch","input":"*** Begin Patch\n*** End Patch"},
			{"type":"custom_tool_call_output","call_id":"c2","output":"Done"}]}`)
	got, err := ResponsesToChat(req)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range asArr(got["tools"]) {
		names = append(names, str(asObj(asObj(tl)["function"])["name"]))
	}
	if strings.Join(names, ",") != "exec_command,mcp__repl__js,apply_patch" {
		t.Fatalf("tools = %v", names)
	}
	patch := asObj(asObj(asArr(got["tools"])[2])["function"])
	if !strings.Contains(str(patch["description"]), "lark grammar:\nstart: patch") || asObj(asObj(patch["parameters"])["properties"])["input"] == nil {
		t.Errorf("custom tool = %s", mustJSON(patch))
	}
	if str(asObj(asObj(got["tool_choice"])["function"])["name"]) != "mcp__repl__js" {
		t.Errorf("tool_choice = %v", got["tool_choice"])
	}
	want := roundTrip(t, []any{
		obj{"role": "user", "content": "go"},
		obj{"role": "assistant", "content": nil, "tool_calls": []any{obj{"id": "c1", "type": "function", "function": obj{"name": "mcp__repl__js", "arguments": `{"code":"1"}`}}}},
		obj{"role": "tool", "tool_call_id": "c1", "content": "1"},
		obj{"role": "assistant", "content": nil, "tool_calls": []any{obj{"id": "c2", "type": "function", "function": obj{"name": "apply_patch", "arguments": `{"input":"*** Begin Patch\n*** End Patch"}`}}}},
		obj{"role": "tool", "tool_call_id": "c2", "content": "Done"},
	})
	if g := roundTrip(t, got["messages"]); !reflect.DeepEqual(g, want) {
		t.Errorf("messages\n got %s\nwant %s", mustJSON(g), mustJSON(want))
	}

	// Calls back to the client, as JSON and as a stream.
	chat := `{"id":"c","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[
		{"id":"k1","type":"function","function":{"name":"mcp__repl__js","arguments":"{\"code\":\"2\"}"}},
		{"id":"k2","type":"function","function":{"name":"apply_patch","arguments":"{\"input\":\"*** Begin Patch\\n*** End Patch\"}"}},
		{"id":"k3","type":"function","function":{"name":"exec_command","arguments":"{}"}}]}}]}`
	b, err := ChatToResponse([]byte(chat), req)
	if err != nil {
		t.Fatal(err)
	}
	checkCalls := func(where string, out []any) {
		t.Helper()
		if len(out) != 3 {
			t.Fatalf("%s: output = %s", where, mustJSON(out))
		}
		if js := asObj(out[0]); js["type"] != "function_call" || js["namespace"] != "mcp__repl" || js["name"] != "js" || js["arguments"] != `{"code":"2"}` {
			t.Errorf("%s: namespaced call = %v", where, js)
		}
		if ap := asObj(out[1]); ap["type"] != "custom_tool_call" || ap["name"] != "apply_patch" || ap["input"] != "*** Begin Patch\n*** End Patch" || ap["call_id"] != "k2" {
			t.Errorf("%s: custom call = %v", where, ap)
		}
		if ex := asObj(out[2]); ex["type"] != "function_call" || ex["name"] != "exec_command" || ex["namespace"] != nil {
			t.Errorf("%s: plain call = %v", where, ex)
		}
	}
	checkCalls("json", asArr(mustDecode(t, string(b))["output"]))

	sse := `data: {"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"k1","type":"function","function":{"name":"mcp__repl__js","arguments":"{\"code\":"}}]}}]}
data: {"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"2\"}"}}]}}]}
data: {"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"k2","type":"function","function":{"name":"apply_patch","arguments":"{\"input\":\"*** Begin Patch\\n"}}]}}]}
data: {"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"arguments":"*** End Patch\"}"}}]}}]}
data: {"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":2,"id":"k3","type":"function","function":{"name":"exec_command","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}
data: [DONE]
`
	evs := feed(t, NewResponsesStream(req), []byte(sse))
	out := asArr(asObj(evs[len(evs)-1].data["response"])["output"])
	checkCalls("stream", out)
	customID := str(asObj(out[1])["id"])
	var customDone int
	for _, e := range evs {
		item := asObj(e.data["item"])
		switch e.name {
		case "response.function_call_arguments.delta", "response.function_call_arguments.done":
			if str(e.data["item_id"]) == customID {
				t.Errorf("%s sent for the custom tool call", e.name)
			}
		case "response.custom_tool_call_input.done":
			customDone++
			if e.data["input"] != "*** Begin Patch\n*** End Patch" {
				t.Errorf("custom input = %v", e.data["input"])
			}
		case "response.output_item.added":
			if item["name"] == "js" && item["namespace"] != "mcp__repl" {
				t.Errorf("added item = %v", item)
			}
		}
	}
	if customDone != 1 {
		t.Errorf("custom_tool_call_input.done sent %d times", customDone)
	}
}
