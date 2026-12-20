// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
)

func countBody() map[string]any {
	return map[string]any{
		"model":      "public",
		"max_tokens": 1024,
		"system":     "be brief",
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
		"tools": []any{map[string]any{"name": "read", "description": "read a file",
			"input_schema": map[string]any{"type": "object"}}},
	}
}

func decodeReq(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestCountTokensRequestVLLM(t *testing.T) {
	u := Upstream{Provider: OpenAI, URL: "http://10.0.0.5:8000/v1/", APIKey: "inner", Model: "qwen3-8b", Thinking: "off"}
	r, err := CountTokensRequest(context.Background(), u, countBody(), http.Header{})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.URL.String(); got != "http://10.0.0.5:8000/tokenize" {
		t.Errorf("url %s", got)
	}
	if r.Header.Get("Authorization") != "Bearer inner" {
		t.Errorf("auth %q", r.Header.Get("Authorization"))
	}
	v := decodeReq(t, r)
	if v["model"] != "qwen3-8b" || v["add_generation_prompt"] != true {
		t.Errorf("body %v", v)
	}
	msgs, _ := v["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" {
		t.Errorf("messages %v", msgs)
	}
	if tools, _ := v["tools"].([]any); len(tools) != 1 {
		t.Errorf("tools %v", v["tools"])
	}
	if _, ok := v["max_tokens"]; ok {
		t.Error("max_tokens sent to /tokenize")
	}
	if kw, _ := v["chat_template_kwargs"].(map[string]any); kw["enable_thinking"] != false {
		t.Errorf("thinking %v", v["chat_template_kwargs"])
	}
}

func TestCountTokensRequestAnthropic(t *testing.T) {
	u := Upstream{Provider: Anthropic, URL: "https://api.anthropic.com", APIKey: "sk-ant", Model: "claude-x"}
	client := http.Header{"Anthropic-Beta": {"b1"}}
	r, err := CountTokensRequest(context.Background(), u, countBody(), client)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.URL.String(); got != "https://api.anthropic.com/v1/messages/count_tokens" {
		t.Errorf("url %s", got)
	}
	if r.Header.Get("x-api-key") != "sk-ant" || r.Header.Get("anthropic-beta") != "b1" || r.Header.Get("anthropic-version") != DefaultAnthropicVersion {
		t.Errorf("headers %v", r.Header)
	}
	v := decodeReq(t, r)
	if v["model"] != "claude-x" || v["system"] != "be brief" {
		t.Errorf("body %v", v)
	}
	if _, ok := v["max_tokens"]; ok {
		t.Error("max_tokens sent to count_tokens")
	}
}

func TestCountTokensRequestUnsupported(t *testing.T) {
	for _, p := range []string{Azure, Gemini} {
		if _, err := CountTokensRequest(context.Background(), Upstream{Provider: p, URL: "https://x"}, countBody(), http.Header{}); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: err %v", p, err)
		}
	}
}

func TestParseTokenCount(t *testing.T) {
	cases := []struct {
		provider, body string
		want           int
		ok             bool
	}{
		{OpenAI, `{"count": 42, "max_model_len": 32768, "tokens": [1, 2]}`, 42, true},
		{"", `{"count": 0, "tokens": []}`, 0, true},
		{Anthropic, `{"input_tokens": 17}`, 17, true},
		{Anthropic, `{"count": 17}`, 0, false},
		{OpenAI, `{"object": "error"}`, 0, false},
		{OpenAI, `<html>`, 0, false},
	}
	for _, c := range cases {
		n, err := ParseTokenCount(c.provider, []byte(c.body))
		if (err == nil) != c.ok || n != c.want {
			t.Errorf("%s %s: %d %v", c.provider, c.body, n, err)
		}
	}
}
