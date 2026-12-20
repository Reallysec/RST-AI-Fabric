// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"encoding/json"
	"strings"
)

// thoughtSkip is Gemini's documented placeholder signature for function
// calls that come from another model or an earlier turn whose real thought
// signature was not kept (Gemini 3 rejects unsigned function calls).
const thoughtSkip = "skip_thought_signature_validator"

// maxToolResults bounds the memory of the JSON tool results decoded for one request.
const maxToolResults = 8 << 20

// openAIToGeminiRequest converts an OpenAI chat completions body into a
// Gemini generateContent body.
func openAIToGeminiRequest(in obj) obj {
	out := obj{}
	var system []string
	var contents []obj
	push := func(role string, parts ...obj) {
		if len(parts) == 0 {
			return
		}
		if n := len(contents); n > 0 && contents[n-1]["role"] == role {
			contents[n-1]["parts"] = append(contents[n-1]["parts"].([]any), toAny(parts)...)
			return
		}
		contents = append(contents, obj{"role": role, "parts": toAny(parts)})
	}
	toolNames := map[string]string{} // tool_call_id -> function name, for functionResponse
	results := int64(maxToolResults)
	for _, raw := range asArr(in["messages"]) {
		m := asObj(raw)
		switch str(m["role"]) {
		case "system", "developer":
			if t := textOf(m["content"]); t != "" {
				system = append(system, t)
			}
		case "user":
			push("user", openAIPartsToGemini(m["content"])...)
		case "assistant":
			var parts []obj
			if t := textOf(m["content"]); t != "" {
				parts = append(parts, obj{"text": t})
			}
			signed := false
			for _, tc := range asArr(m["tool_calls"]) {
				tcm := asObj(tc)
				fn := asObj(tcm["function"])
				name := str(fn["name"])
				toolNames[str(tcm["id"])] = name
				p := obj{"functionCall": obj{"name": name, "args": parseArgs(str(fn["arguments"]))}}
				if !signed { // only the first call of a turn carries a signature
					p["thoughtSignature"] = thoughtSkip
					signed = true
				}
				parts = append(parts, p)
			}
			push("model", parts...)
		case "tool", "function":
			id := str(m["tool_call_id"])
			name := toolNames[id]
			if name == "" {
				name = str(m["name"])
			}
			if name == "" {
				name = id
			}
			text := textOf(m["content"])
			resp := obj{"content": text}
			if n := JSONSize([]byte(text)); n <= results { // the rest is sent as text
				if parsed, err := decode([]byte(text)); err == nil && parsed != nil {
					resp, results = parsed, results-n
				}
			}
			push("user", obj{"functionResponse": obj{"name": name, "response": resp}})
		}
	}
	if contents == nil {
		contents = []obj{}
	}
	out["contents"] = contents
	if len(system) > 0 {
		out["systemInstruction"] = obj{"parts": []any{obj{"text": strings.Join(system, "\n\n")}}}
	}

	gc := obj{}
	copyKeys(gc, in, "temperature", "seed")
	if v := in["top_p"]; v != nil {
		gc["topP"] = v
	}
	if v := in["top_k"]; v != nil {
		gc["topK"] = v
	}
	if v := in["max_completion_tokens"]; v != nil {
		gc["maxOutputTokens"] = v
	}
	if v := in["max_tokens"]; v != nil {
		gc["maxOutputTokens"] = v
	}
	if v := in["presence_penalty"]; v != nil {
		gc["presencePenalty"] = v
	}
	if v := in["frequency_penalty"]; v != nil {
		gc["frequencyPenalty"] = v
	}
	switch s := in["stop"].(type) {
	case string:
		if s != "" {
			gc["stopSequences"] = []string{s}
		}
	case []any:
		if len(s) > 0 {
			gc["stopSequences"] = s
		}
	}
	if rf := asObj(in["response_format"]); rf != nil {
		switch str(rf["type"]) {
		case "json_object":
			gc["responseMimeType"] = "application/json"
		case "json_schema":
			gc["responseMimeType"] = "application/json"
			if schema := asObj(rf["json_schema"])["schema"]; schema != nil {
				gc["responseJsonSchema"] = schema
			}
		}
	}
	if len(gc) > 0 {
		out["generationConfig"] = gc
	}

	var decls []any
	for _, t := range asArr(in["tools"]) {
		fn := asObj(asObj(t)["function"])
		if fn == nil {
			continue
		}
		d := obj{"name": str(fn["name"])}
		if desc := str(fn["description"]); desc != "" {
			d["description"] = desc
		}
		if p := fn["parameters"]; p != nil {
			d["parametersJsonSchema"] = p // full JSON Schema, no OpenAPI-subset rewriting needed
		}
		decls = append(decls, d)
	}
	if len(decls) > 0 {
		out["tools"] = []any{obj{"functionDeclarations": decls}}
		var fcc obj
		switch tc := in["tool_choice"].(type) {
		case string:
			if mode := map[string]string{"auto": "AUTO", "none": "NONE", "required": "ANY"}[tc]; mode != "" {
				fcc = obj{"mode": mode}
			}
		case map[string]any:
			if name := str(asObj(tc["function"])["name"]); name != "" {
				fcc = obj{"mode": "ANY", "allowedFunctionNames": []string{name}}
			}
		}
		if fcc != nil {
			out["toolConfig"] = obj{"functionCallingConfig": fcc}
		}
	}
	return out
}

func openAIPartsToGemini(content any) []obj {
	switch c := content.(type) {
	case string:
		if c == "" {
			return nil
		}
		return []obj{{"text": c}}
	case []any:
		var out []obj
		for _, p := range c {
			pm := asObj(p)
			switch str(pm["type"]) {
			case "text", "input_text":
				if t := str(pm["text"]); t != "" {
					out = append(out, obj{"text": t})
				}
			case "image_url":
				u := str(pm["image_url"])
				if u == "" {
					u = str(asObj(pm["image_url"])["url"])
				}
				if mt, data, ok := parseDataURL(u); ok {
					out = append(out, obj{"inlineData": obj{"mimeType": mt, "data": data}})
				} else if u != "" {
					out = append(out, obj{"fileData": obj{"mimeType": guessImageType(u), "fileUri": u}})
				}
			}
		}
		return out
	}
	return nil
}

func mapGeminiFinish(s string) string {
	switch s {
	case "":
		return ""
	case "MAX_TOKENS":
		return "length"
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY":
		return "content_filter"
	}
	return "stop"
}

// geminiUsage returns prompt and completion tokens; thinking tokens are billed as output.
func geminiUsage(u obj) (int, int) {
	return toInt(u["promptTokenCount"]), toInt(u["candidatesTokenCount"]) + toInt(u["thoughtsTokenCount"])
}

// geminiParts splits a candidate's parts into text, thoughts and tool calls
// (tool call indexes start at firstTool).
func geminiParts(cand obj, firstTool int) (text, thought string, calls []any) {
	var tb, th strings.Builder
	for _, raw := range asArr(asObj(cand["content"])["parts"]) {
		p := asObj(raw)
		if fc := asObj(p["functionCall"]); fc != nil {
			args := fc["args"]
			if args == nil {
				args = obj{}
			}
			calls = append(calls, obj{"index": firstTool + len(calls), "id": randomID("call_"), "type": "function",
				"function": obj{"name": str(fc["name"]), "arguments": string(mustJSON(args))}})
			continue
		}
		if p["thought"] == true {
			th.WriteString(str(p["text"]))
		} else {
			tb.WriteString(str(p["text"]))
		}
	}
	return tb.String(), th.String(), calls
}

// geminiToOpenAIResponse converts a GenerateContentResponse into a chat completion.
func geminiToOpenAIResponse(b []byte, model string) ([]byte, error) {
	m, err := decode(b)
	if err != nil {
		return nil, err
	}
	cand := asObj(firstOf(m["candidates"]))
	text, thought, calls := geminiParts(cand, 0)
	msg := obj{"role": "assistant", "content": text}
	if text == "" && len(calls) > 0 {
		msg["content"] = nil
	}
	if thought != "" {
		msg["reasoning_content"] = thought
	}
	finish := mapGeminiFinish(str(cand["finishReason"]))
	if len(calls) > 0 {
		for _, c := range calls {
			delete(asObj(c), "index")
		}
		msg["tool_calls"] = calls
		if finish == "stop" || finish == "" {
			finish = "tool_calls"
		}
	}
	if cand == nil && asObj(m["promptFeedback"])["blockReason"] != nil {
		finish = "content_filter"
	}
	if finish == "" {
		finish = "stop"
	}
	if v := str(m["modelVersion"]); v != "" {
		model = v
	}
	id := str(m["responseId"])
	if id == "" {
		id = randomID("")
	}
	in, out := geminiUsage(asObj(m["usageMetadata"]))
	return json.Marshal(obj{
		"id": "chatcmpl-" + id, "object": "chat.completion", "created": now(), "model": model,
		"choices": []any{obj{"index": 0, "message": msg, "finish_reason": finish}},
		"usage":   openAIUsage(in, out),
	})
}

// geminiToOpenAIStream turns streamGenerateContent (alt=sse) chunks into chat
// completion chunks. Gemini has no terminal event: the finish chunk, usage
// chunk and [DONE] are emitted at EOF once a finishReason has been seen.
type geminiToOpenAIStream struct {
	id, model string
	created   int64
	started   bool
	nTools    int
	finish    string
	in, out   int
	done      bool
}

func newGeminiToOpenAIStream(model string) *geminiToOpenAIStream {
	return &geminiToOpenAIStream{model: model, created: now(), id: randomID("chatcmpl-")}
}

func (s *geminiToOpenAIStream) chunk(delta obj, finish any) event {
	return event{data: mustJSON(obj{"id": s.id, "object": "chat.completion.chunk", "created": s.created, "model": s.model,
		"choices": []any{obj{"index": 0, "delta": delta, "finish_reason": finish}}})}
}

func (s *geminiToOpenAIStream) event(e event) []event {
	if s.done {
		return nil
	}
	var d obj
	switch v := decodeAny(e.data).(type) {
	case map[string]any:
		d = v
	case []any: // some proxies send a JSON array per event
		d = asObj(firstOf(v))
	}
	if d == nil {
		return nil
	}
	if er := asObj(d["error"]); er != nil {
		return []event{{data: mustJSON(obj{"error": obj{"message": str(er["message"]), "type": "server_error"}})}}
	}
	var evs []event
	if !s.started {
		s.started = true
		if v := str(d["responseId"]); v != "" {
			s.id = "chatcmpl-" + v
		}
		if v := str(d["modelVersion"]); v != "" {
			s.model = v
		}
		evs = append(evs, s.chunk(obj{"role": "assistant", "content": ""}, nil))
	}
	if u := asObj(d["usageMetadata"]); u != nil {
		s.in, s.out = geminiUsage(u)
	}
	cand := asObj(firstOf(d["candidates"]))
	text, thought, calls := geminiParts(cand, s.nTools)
	if thought != "" {
		evs = append(evs, s.chunk(obj{"reasoning_content": thought}, nil))
	}
	if text != "" {
		evs = append(evs, s.chunk(obj{"content": text}, nil))
	}
	if len(calls) > 0 {
		s.nTools += len(calls)
		evs = append(evs, s.chunk(obj{"tool_calls": calls}, nil))
	}
	if f := mapGeminiFinish(str(cand["finishReason"])); f != "" {
		s.finish = f
	}
	if cand == nil && asObj(d["promptFeedback"])["blockReason"] != nil {
		s.finish = "content_filter"
	}
	return evs
}

func (s *geminiToOpenAIStream) close() []event {
	if s.done || s.finish == "" {
		return nil // interrupted: no usage, the gateway estimates
	}
	s.done = true
	finish := s.finish
	if finish == "stop" && s.nTools > 0 {
		finish = "tool_calls"
	}
	return []event{
		s.chunk(obj{}, finish),
		{data: mustJSON(obj{"id": s.id, "object": "chat.completion.chunk", "created": s.created, "model": s.model,
			"choices": []any{}, "usage": openAIUsage(s.in, s.out)})},
		{data: []byte("[DONE]")},
	}
}
