// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata")

// deterministic makes generated ids and timestamps stable for goldens.
func deterministic(t *testing.T) {
	t.Helper()
	oldID, oldNow := randomID, now
	seq := 0
	randomID = func(p string) string { seq++; return fmt.Sprintf("%sgen%d", p, seq) }
	now = func() int64 { return 1700000000 }
	t.Cleanup(func() { randomID, now = oldID, oldNow })
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) // core.autocrlf checkouts
}

func readJSON(t *testing.T, name string) obj {
	t.Helper()
	m, err := decode(readTestdata(t, name))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}

func indent(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Indent(&buf, b, "", "  "); err != nil {
		t.Fatalf("invalid JSON %s: %v", b, err)
	}
	buf.WriteByte('\n')
	return buf.Bytes()
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want := readTestdata(t, name)
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch (run go test -update to accept)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestRequestGolden(t *testing.T) {
	deterministic(t)
	cases := []struct {
		in, golden string
		conv       func(obj) obj
	}{
		{"openai_chat_request.json", "o2a_request.golden.json", openAIToAnthropicRequest},
		{"openai_chat_request.json", "o2g_request.golden.json", openAIToGeminiRequest},
		{"anthropic_request.json", "a2o_request.golden.json", anthropicToOpenAIRequest},
		{"anthropic_request.json", "a2g_request.golden.json", func(m obj) obj { return openAIToGeminiRequest(anthropicToOpenAIRequest(m)) }},
	}
	for _, c := range cases {
		t.Run(c.golden, func(t *testing.T) {
			in := readJSON(t, c.in)
			before := mustJSON(in)
			out := c.conv(in)
			if !bytes.Equal(before, mustJSON(in)) {
				t.Fatal("converter mutated its input")
			}
			golden(t, c.golden, indent(t, mustJSON(out)))
		})
	}
}

func TestResponseGolden(t *testing.T) {
	deterministic(t)
	cases := []struct {
		in, golden string
		conv       func([]byte, string) ([]byte, error)
	}{
		{"anthropic_response.json", "a2o_response.golden.json", anthropicToOpenAIResponse},
		{"openai_chat_response.json", "o2a_response.golden.json", openAIToAnthropicResponse},
		{"gemini_response.json", "g2o_response.golden.json", geminiToOpenAIResponse},
		{"gemini_response.json", "g2a_response.golden.json", func(b []byte, m string) ([]byte, error) {
			o, err := geminiToOpenAIResponse(b, m)
			if err != nil {
				return nil, err
			}
			return openAIToAnthropicResponse(o, m)
		}},
	}
	for _, c := range cases {
		t.Run(c.golden, func(t *testing.T) {
			out, err := c.conv(readTestdata(t, c.in), "upstream-model")
			if err != nil {
				t.Fatal(err)
			}
			golden(t, c.golden, indent(t, out))
		})
	}
}

// meter re-implements the gateway's stream metering (max of usage seen in
// OpenAI chunks and Anthropic message_start / message_delta).
func meter(t *testing.T, sse []byte) (in, out int) {
	t.Helper()
	sc := bufio.NewScanner(bytes.NewReader(sse))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var c struct {
			Usage   map[string]int `json:"usage"`
			Message *struct {
				Usage map[string]int `json:"usage"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatalf("bad chunk %s: %v", data, err)
		}
		for _, u := range []map[string]int{c.Usage, func() map[string]int {
			if c.Message != nil {
				return c.Message.Usage
			}
			return nil
		}()} {
			in = max(in, u["prompt_tokens"], u["input_tokens"])
			out = max(out, u["completion_tokens"], u["output_tokens"])
		}
	}
	return in, out
}

func runStream(t *testing.T, fixture string, conv eventConv) []byte {
	t.Helper()
	body := newStreamBody(io.NopCloser(bytes.NewReader(readTestdata(t, fixture))), conv)
	out, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStreamGolden(t *testing.T) {
	deterministic(t)
	cases := []struct {
		in, golden string
		conv       func() eventConv
	}{
		{"anthropic_stream.sse", "a2o_stream.golden.sse", func() eventConv { return newAnthropicToOpenAIStream() }},
		{"openai_stream.sse", "o2a_stream.golden.sse", func() eventConv { return newOpenAIToAnthropicStream("upstream-model") }},
		{"gemini_stream.sse", "g2o_stream.golden.sse", func() eventConv { return newGeminiToOpenAIStream("upstream-model") }},
		{"gemini_stream.sse", "g2a_stream.golden.sse", func() eventConv {
			return chain{newGeminiToOpenAIStream("upstream-model"), newOpenAIToAnthropicStream("upstream-model")}
		}},
	}
	for _, c := range cases {
		t.Run(c.golden, func(t *testing.T) {
			out := runStream(t, c.in, c.conv())
			golden(t, c.golden, out)
			// Every fixture reports 30 prompt and 37 completion tokens.
			if in, o := meter(t, out); in != 30 || o != 37 {
				t.Errorf("metered usage = %d/%d, want 30/37", in, o)
			}
		})
	}
}

// Tool-call arguments must reassemble into the same JSON on the client side.
func TestStreamToolArgsRoundTrip(t *testing.T) {
	out := runStream(t, "anthropic_stream.sse", newAnthropicToOpenAIStream())
	var args strings.Builder
	for _, line := range strings.Split(string(out), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var c struct {
			Choices []struct {
				Delta struct {
					ToolCalls []struct {
						Function struct{ Arguments string } `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		_ = json.Unmarshal([]byte(data), &c)
		for _, ch := range c.Choices {
			for _, tc := range ch.Delta.ToolCalls {
				args.WriteString(tc.Function.Arguments)
			}
		}
	}
	var v map[string]string
	if err := json.Unmarshal([]byte(args.String()), &v); err != nil || v["city"] != "Paris" {
		t.Fatalf("arguments %q did not reassemble: %v", args.String(), err)
	}
}

func TestStreamInterrupted(t *testing.T) {
	// An OpenAI stream cut before finish_reason/[DONE] must not end with a
	// clean message_stop (the gateway then estimates usage).
	cut := "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hel\"}}]}\n\n"
	body := newStreamBody(io.NopCloser(strings.NewReader(cut)), newOpenAIToAnthropicStream("m"))
	out, _ := io.ReadAll(body)
	if !strings.Contains(string(out), "message_start") || strings.Contains(string(out), "message_stop") {
		t.Fatalf("interrupted stream output:\n%s", out)
	}
	// A Gemini stream without finishReason emits no usage/[DONE].
	body = newStreamBody(io.NopCloser(strings.NewReader("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Hi\"}]}}]}\r\n\r\n")), newGeminiToOpenAIStream("m"))
	out, _ = io.ReadAll(body)
	if strings.Contains(string(out), "[DONE]") || !strings.Contains(string(out), `"content":"Hi"`) {
		t.Fatalf("interrupted gemini output:\n%s", out)
	}
}

func TestOpenAIDefaults(t *testing.T) {
	out := openAIToAnthropicRequest(obj{"messages": []any{obj{"role": "user", "content": "hi"}}})
	if out["max_tokens"] != DefaultMaxTokens {
		t.Fatalf("max_tokens = %v, want default", out["max_tokens"])
	}
	out = openAIToAnthropicRequest(obj{"max_completion_tokens": json.Number("77"), "messages": []any{}})
	if out["max_tokens"] != json.Number("77") {
		t.Fatalf("max_completion_tokens not mapped: %v", out["max_tokens"])
	}
	a := anthropicToOpenAIRequest(obj{"stream": true, "messages": []any{}})
	if !reflect.DeepEqual(a["stream_options"], obj{"include_usage": true}) {
		t.Fatalf("stream usage not requested: %v", a)
	}
}

// Claude Code 2.1.3xx puts a system-role entry inside messages; Qwen-style
// chat templates reject a system message that is not first.
func TestAnthropicMidConversationSystem(t *testing.T) {
	out := anthropicToOpenAIRequest(obj{
		"system": []any{obj{"type": "text", "text": "A"}, obj{"type": "text", "text": "B"}},
		"messages": []any{
			obj{"role": "user", "content": []any{obj{"type": "text", "text": "hi"}}},
			obj{"role": "system", "content": []any{obj{"type": "text", "text": "C"}}},
			obj{"role": "assistant", "content": "ok"},
			obj{"role": "system", "content": "D"},
			obj{"role": "user", "content": "go"},
		},
	})
	want := []any{
		obj{"role": "system", "content": "A\n\nB\n\nC\n\nD"},
		obj{"role": "user", "content": "hi"},
		obj{"role": "assistant", "content": "ok"},
		obj{"role": "user", "content": "go"},
	}
	if !reflect.DeepEqual(out["messages"], want) {
		t.Fatalf("messages = %s", mustJSON(out["messages"]))
	}
	out = anthropicToOpenAIRequest(obj{"messages": []any{
		obj{"role": "user", "content": "hi"},
		obj{"role": "system", "content": []any{obj{"type": "text", "text": "only"}}},
	}})
	want = []any{obj{"role": "system", "content": "only"}, obj{"role": "user", "content": "hi"}}
	if !reflect.DeepEqual(out["messages"], want) {
		t.Fatalf("no top-level system: %s", mustJSON(out["messages"]))
	}
}

// /v1/messages served by a vLLM (OpenAI) upstream keeps the key's priority;
// Azure, which rejects it, still drops it.
func TestAnthropicClientKeepsPriority(t *testing.T) {
	body := obj{"model": "public", "max_tokens": 10, "priority": -1, "messages": []any{obj{"role": "user", "content": "hi"}}}
	call, err := Prepare(Upstream{Provider: OpenAI, URL: "http://h/v1", Model: "m"}, "/v1/messages", body, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(call.Body), `"priority":-1`) {
		t.Errorf("priority lost in conversion: %s", call.Body)
	}
	call, err = Prepare(Upstream{Provider: Azure, URL: "https://r.openai.azure.com/openai/v1", Model: "m"}, "/v1/messages", body, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(call.Body), "priority") {
		t.Errorf("azure body has priority: %s", call.Body)
	}
	if _, ok := anthropicToOpenAIRequest(obj{"messages": []any{}})["priority"]; ok {
		t.Error("priority added when the gateway did not set one")
	}
}

func TestPrepare(t *testing.T) {
	body := obj{"model": "public", "stream": true, "priority": 0, "messages": []any{obj{"role": "user", "content": "hi"}}}
	before := string(mustJSON(body))
	hdr := http.Header{"Anthropic-Version": {"2024-01-01"}, "Anthropic-Beta": {"tools-2024"}}
	cases := []struct {
		name     string
		u        Upstream
		path     string
		wantURL  string
		wantHdr  map[string]string
		noHdr    []string
		convert  bool
		bodyHas  string
		bodyLack string
	}{
		{name: "openai passthrough", u: Upstream{Provider: "", URL: "http://h:8000/v1/", APIKey: "k", Model: "m"}, path: "/v1/chat/completions",
			wantURL: "http://h:8000/v1/chat/completions", wantHdr: map[string]string{"Authorization": "Bearer k"}, bodyHas: `"priority":0`},
		{name: "openai embeddings", u: Upstream{Provider: OpenAI, URL: "http://h/v1", Model: "m"}, path: "/v1/embeddings",
			wantURL: "http://h/v1/embeddings", noHdr: []string{"Authorization"}},
		{name: "openai serves anthropic clients by conversion", u: Upstream{Provider: OpenAI, URL: "http://h/v1", Model: "m"}, path: "/v1/messages",
			wantURL: "http://h/v1/chat/completions", convert: true, bodyHas: `"include_usage":true`},
		{name: "azure deployment", u: Upstream{Provider: Azure, URL: "https://r.openai.azure.com/openai/deployments/gpt4o", APIKey: "az", Model: "gpt-4o"}, path: "/v1/chat/completions",
			wantURL: "https://r.openai.azure.com/openai/deployments/gpt4o/chat/completions?api-version=" + DefaultAzureAPIVersion,
			wantHdr: map[string]string{"api-key": "az"}, noHdr: []string{"Authorization"}, bodyLack: "priority"},
		{name: "azure keeps admin api-version", u: Upstream{Provider: Azure, URL: "https://r.openai.azure.com/openai/deployments/emb?api-version=2025-01-01-preview", Model: "e"}, path: "/v1/embeddings",
			wantURL: "https://r.openai.azure.com/openai/deployments/emb/embeddings?api-version=2025-01-01-preview"},
		{name: "azure v1 api", u: Upstream{Provider: Azure, URL: "https://r.openai.azure.com/openai/v1", Model: "gpt-4o"}, path: "/v1/chat/completions",
			wantURL: "https://r.openai.azure.com/openai/v1/chat/completions"},
		{name: "anthropic passthrough", u: Upstream{Provider: Anthropic, URL: "https://api.anthropic.com", APIKey: "sk-ant", Model: "claude-x"}, path: "/v1/messages",
			wantURL: "https://api.anthropic.com/v1/messages", wantHdr: map[string]string{"x-api-key": "sk-ant", "anthropic-version": "2024-01-01", "anthropic-beta": "tools-2024"},
			noHdr: []string{"Authorization"}, bodyLack: "priority"},
		{name: "anthropic from openai client", u: Upstream{Provider: Anthropic, URL: "https://api.anthropic.com/v1", APIKey: "sk-ant", Model: "claude-x"}, path: "/v1/chat/completions",
			wantURL: "https://api.anthropic.com/v1/messages", wantHdr: map[string]string{"anthropic-version": DefaultAnthropicVersion}, noHdr: []string{"anthropic-beta"},
			convert: true, bodyHas: `"max_tokens":4096`},
		{name: "gemini stream", u: Upstream{Provider: Gemini, URL: "https://generativelanguage.googleapis.com", APIKey: "g", Model: "models/gemini-2.5-flash"}, path: "/v1/chat/completions",
			wantURL: "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:streamGenerateContent?alt=sse",
			wantHdr: map[string]string{"x-goog-api-key": "g"}, convert: true, bodyHas: `"contents"`},
		{name: "gemini for anthropic clients", u: Upstream{Provider: Gemini, URL: "https://generativelanguage.googleapis.com/v1beta", Model: "gemini-2.5-pro"}, path: "/v1/messages",
			wantURL: "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-pro:streamGenerateContent?alt=sse", convert: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			call, err := Prepare(c.u, c.path, body, hdr)
			if err != nil {
				t.Fatal(err)
			}
			if call.URL != c.wantURL {
				t.Errorf("url = %s, want %s", call.URL, c.wantURL)
			}
			for k, v := range c.wantHdr {
				if got := call.Header.Get(k); got != v {
					t.Errorf("header %s = %q, want %q", k, got, v)
				}
			}
			for _, k := range c.noHdr {
				if call.Header.Get(k) != "" {
					t.Errorf("unexpected header %s", k)
				}
			}
			if call.Converted() != c.convert {
				t.Errorf("converted = %v", call.Converted())
			}
			if c.bodyHas != "" && !strings.Contains(string(call.Body), c.bodyHas) {
				t.Errorf("body lacks %s: %s", c.bodyHas, call.Body)
			}
			if c.bodyLack != "" && strings.Contains(string(call.Body), c.bodyLack) {
				t.Errorf("body has %s: %s", c.bodyLack, call.Body)
			}
			if c.u.Provider != Gemini && !strings.Contains(string(call.Body), `"model":"`+c.u.Model+`"`) {
				t.Errorf("model not replaced: %s", call.Body)
			}
		})
	}
	if string(mustJSON(body)) != before {
		t.Fatal("Prepare mutated the client body")
	}
	for _, c := range []struct{ p, path string }{{Anthropic, "/v1/embeddings"}, {Gemini, "/v1/completions"}, {Azure, "/v1/rerank"}, {"bogus", "/v1/chat/completions"}} {
		if _, err := Prepare(Upstream{Provider: c.p, URL: "http://h"}, c.path, body, nil); err != ErrUnsupported {
			t.Errorf("%s %s: err = %v, want ErrUnsupported", c.p, c.path, err)
		}
	}
}

func TestConvertError(t *testing.T) {
	cases := []struct {
		body   string
		to     format
		status int
		want   string
	}{
		{`{"error":{"code":400,"message":"API key not valid","status":"INVALID_ARGUMENT"}}`, fmtChat, 400,
			`{"error":{"code":null,"message":"API key not valid","type":"invalid_request_error"}}`},
		{`[{"error":{"code":429,"message":"Quota exceeded"}}]`, fmtAnthropic, 429,
			`{"error":{"message":"Quota exceeded","type":"rate_limit_error"},"type":"error"}`},
		{`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, fmtChat, 529,
			`{"error":{"code":null,"message":"Overloaded","type":"server_error"}}`},
		{`upstream exploded`, fmtAnthropic, 500,
			`{"error":{"message":"upstream exploded","type":"api_error"},"type":"error"}`},
	}
	for _, c := range cases {
		if got := string(convertError([]byte(c.body), c.status, c.to)); got != c.want {
			t.Errorf("convertError(%s) = %s, want %s", c.body, got, c.want)
		}
	}
}

func TestProbeRequest(t *testing.T) {
	cases := []struct {
		u       Upstream
		url     string
		hdr     string
		hdrWant string
	}{
		{Upstream{URL: "http://h:8000/v1", APIKey: "k"}, "http://h:8000/v1/models", "Authorization", "Bearer k"},
		{Upstream{Provider: Azure, URL: "https://r.openai.azure.com/openai/deployments/d?api-version=2025-01-01", APIKey: "az"},
			"https://r.openai.azure.com/openai/models?api-version=2025-01-01", "api-key", "az"},
		{Upstream{Provider: Azure, URL: "https://r.openai.azure.com/openai/v1", APIKey: "az"}, "https://r.openai.azure.com/openai/v1/models", "api-key", "az"},
		{Upstream{Provider: Anthropic, URL: "https://api.anthropic.com/v1", APIKey: "a", Model: "claude-x"},
			"https://api.anthropic.com/v1/models/claude-x", "x-api-key", "a"},
		{Upstream{Provider: Gemini, URL: "https://generativelanguage.googleapis.com", APIKey: "g", Model: "gemini-2.5-flash"},
			"https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash", "x-goog-api-key", "g"},
	}
	for _, c := range cases {
		req, err := ProbeRequest(context.Background(), c.u)
		if err != nil {
			t.Fatal(err)
		}
		if req.URL.String() != c.url || req.Header.Get(c.hdr) != c.hdrWant {
			t.Errorf("%s probe = %s %s=%q", c.u.Provider, req.URL, c.hdr, req.Header.Get(c.hdr))
		}
	}
}

func TestConversionApplyJSONAndError(t *testing.T) {
	deterministic(t)
	call, err := Prepare(Upstream{Provider: Anthropic, URL: "https://a/v1", Model: "claude-x"}, "/v1/chat/completions", obj{"messages": []any{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(bytes.NewReader(readTestdata(t, "anthropic_response.json")))}
	call.Response(resp)
	b, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(b), `"object":"chat.completion"`) || !strings.Contains(string(b), `"prompt_tokens":150`) {
		t.Fatalf("converted body: %s", b)
	}
	resp = &http.Response{StatusCode: 401, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`))}
	call.Response(resp)
	b, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != 401 || string(b) != `{"error":{"code":null,"message":"invalid x-api-key","type":"authentication_error"}}` {
		t.Fatalf("converted error %d: %s", resp.StatusCode, b)
	}
	resp = &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader("<html>"))}
	call.Response(resp)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("unparseable body status = %d", resp.StatusCode)
	}
}

// Vendor Anthropic-compatible endpoints are configured with the base URL their
// docs give for Claude Code (ANTHROPIC_BASE_URL), which has no /v1.
func TestAnthropicVendorBases(t *testing.T) {
	cases := []struct{ base, wantURL, wantAuth string }{
		{"https://api.anthropic.com", "https://api.anthropic.com/v1/messages", ""},
		{"https://api.anthropic.com/v1/", "https://api.anthropic.com/v1/messages", ""},
		{"https://ark.cn-beijing.volces.com/api/coding", "https://ark.cn-beijing.volces.com/api/coding/v1/messages", "Bearer k"},
		{"https://api.minimaxi.com/anthropic", "https://api.minimaxi.com/anthropic/v1/messages", "Bearer k"},
		{"https://api.minimaxi.com/anthropic/v1", "https://api.minimaxi.com/anthropic/v1/messages", "Bearer k"},
	}
	for _, c := range cases {
		call, err := Prepare(Upstream{Provider: Anthropic, URL: c.base, APIKey: "k", Model: "m"}, "/v1/messages",
			map[string]any{"model": "x", "max_tokens": 1, "messages": []any{}}, http.Header{})
		if err != nil {
			t.Fatal(err)
		}
		if call.URL != c.wantURL || call.Header.Get("x-api-key") != "k" || call.Header.Get("Authorization") != c.wantAuth {
			t.Errorf("%s: url %s auth %q", c.base, call.URL, call.Header.Get("Authorization"))
		}
	}
}
