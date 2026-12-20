// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// /v1/responses end to end through handle: the upstream gets a chat
// completion, the client gets a Response, metering and capture see chat.

func streamReply(chunks ...string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range chunks {
			_, _ = w.Write([]byte("data: " + c + "\n\n"))
			w.(http.Flusher).Flush()
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}
}

func TestResponsesJSON(t *testing.T) {
	h := newPIIHarness(t, SafetyConfig{}, jsonReply("你好！"))
	w, l := h.do(t, "/v1/responses", `{"model":"m","instructions":"简短回答","input":"你好","max_output_tokens":64}`)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var up map[string]any
	if err := json.Unmarshal([]byte(h.received[0]), &up); err != nil {
		t.Fatal(err)
	}
	msgs, _ := up["messages"].([]any)
	if up["model"] != "m" || up["max_tokens"] != float64(64) || len(msgs) != 2 || up["input"] != nil {
		t.Errorf("upstream body = %s", h.received[0])
	}
	var r map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatalf("client body %s: %v", w.Body, err)
	}
	out, _ := r["output"].([]any)
	if r["object"] != "response" || r["status"] != "completed" || r["model"] != "m" || len(out) != 1 ||
		!strings.Contains(w.Body.String(), `"text":"你好！","type":"output_text"`) {
		t.Errorf("client body = %s", w.Body)
	}
	if u, _ := r["usage"].(map[string]any); u["input_tokens"] != float64(5) || u["output_tokens"] != float64(3) {
		t.Errorf("usage = %v", r["usage"])
	}
	if l.StatusCode != 200 || l.PromptTokens != 5 || l.CompletionTokens != 3 || l.Model != "m" {
		t.Errorf("log = status %d tokens %d/%d model %q", l.StatusCode, l.PromptTokens, l.CompletionTokens, l.Model)
	}
	if l.Content == nil || l.Content.Response == "" || !strings.Contains(l.Content.Request, `"messages"`) {
		t.Errorf("captured = %+v", l.Content)
	}
}

func TestResponsesStream(t *testing.T) {
	h := newPIIHarness(t, SafetyConfig{}, streamReply(
		`{"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"content":"你"},"finish_reason":null}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"content":"好"},"finish_reason":"stop"}]}`,
		`{"id":"c1","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":2}}`,
	))
	w, l := h.do(t, "/v1/responses", `{"model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}],"stream":true}`)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("status %d %q: %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	if !strings.Contains(h.received[0], `"include_usage":true`) || !strings.Contains(h.received[0], `"content":"hi"`) {
		t.Errorf("upstream body = %s", h.received[0])
	}
	body := w.Body.String()
	for _, want := range []string{"event: response.created\n", `"type":"response.output_text.delta"`, `"delta":"你"`,
		"event: response.completed\n", `"input_tokens":7`, `"text":"你好"`} {
		if !strings.Contains(body, want) {
			t.Errorf("client stream lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "[DONE]") || strings.Contains(body, "chat.completion") {
		t.Errorf("chat format leaked to the client:\n%s", body)
	}
	if l.PromptTokens != 7 || l.CompletionTokens != 2 || l.TTFTMS == nil || !l.Stream {
		t.Errorf("log = tokens %d/%d ttft %v stream %v", l.PromptTokens, l.CompletionTokens, l.TTFTMS, l.Stream)
	}
	if l.Content == nil || l.Content.Response != "你好" {
		t.Errorf("captured = %+v", l.Content)
	}
}

func TestResponsesErrors(t *testing.T) {
	h := newPIIHarness(t, SafetyConfig{}, func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad temperature","type":"BadRequestError","code":400}}`))
	})
	// Unsupported: answered by the gateway, nothing sent upstream.
	w, l := h.do(t, "/v1/responses", `{"model":"m","input":"hi","previous_response_id":"resp_1"}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"unsupported_parameter"`) || len(h.received) != 0 || l.StatusCode != 400 {
		t.Errorf("previous_response_id: %d %s (upstream calls %d)", w.Code, w.Body, len(h.received))
	}
	// Upstream errors pass through in the OpenAI error shape.
	w, _ = h.do(t, "/v1/responses", `{"model":"m","input":"hi","temperature":9}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "bad temperature") {
		t.Errorf("upstream error: %d %s", w.Code, w.Body)
	}
	// Unknown model.
	w, _ = h.do(t, "/v1/responses", `{"model":"nope","input":"hi"}`)
	if w.Code != 404 || !strings.Contains(w.Body.String(), "model_not_found") {
		t.Errorf("unknown model: %d %s", w.Code, w.Body)
	}
}

func TestResponsesPII(t *testing.T) {
	// Input is screened after conversion; output is masked on the chat stream before conversion.
	h := newPIIHarness(t, piiOn("mask", true), streamReply(
		`{"id":"c1","choices":[{"index":0,"delta":{"content":"电话 138"},"finish_reason":null}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{"content":"12345678"},"finish_reason":"stop"}]}`,
		`{"id":"c1","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":4}}`,
	))
	w, l := h.do(t, "/v1/responses", `{"model":"m","instructions":"客户电话 `+tPhone+`","input":"卡号 `+tCard+`","stream":true}`)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	assertNoRaw(t, "upstream request", h.received[0])
	assertNoRaw(t, "client stream", w.Body.String())
	assertNoRaw(t, "log", l.Content.Request+l.Content.Response)
	if !strings.Contains(w.Body.String(), "[手机号]") {
		t.Errorf("client stream not masked:\n%s", w.Body)
	}
}
