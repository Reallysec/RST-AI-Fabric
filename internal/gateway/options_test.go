// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// bodyUpstream records the JSON body each served model received; models in
// busy answer 503 so the request falls back.
func bodyUpstream(t *testing.T, busy ...string) (*httptest.Server, func(model string) map[string]any) {
	var mu sync.Mutex
	got := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		model, _ := body["model"].(string)
		mu.Lock()
		got[model] = body
		mu.Unlock()
		for _, b := range busy {
			if b == model {
				status(503, `{"error":"overloaded"}`)(w, r)
				return
			}
		}
		okAnswer(model)(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, func(model string) map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return got[model]
	}
}

func TestModelThinkingAndOutputCap(t *testing.T) {
	srv, received := bodyUpstream(t, "a")
	a, b := testModel("a", srv.URL), testModel("b", srv.URL)
	a.Thinking, a.MaxTokensCap = "off", 100
	a.FallbackModels = []string{"b"}
	g := newRoutingGateway(a, b)

	w, _ := call(t, g, nil, `{"model":"a","max_tokens":500,"chat_template_kwargs":{"foo":1},"messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	ab := received("a")
	kw, _ := ab["chat_template_kwargs"].(map[string]any)
	if ab["max_tokens"] != float64(100) || kw["enable_thinking"] != false || kw["foo"] != float64(1) {
		t.Fatalf("model a received max_tokens %v kwargs %v, want 100 and enable_thinking false with foo kept", ab["max_tokens"], kw)
	}
	// The fallback model has neither option: it gets the request as the client sent it.
	bb := received("b")
	kw, _ = bb["chat_template_kwargs"].(map[string]any)
	if bb["max_tokens"] != float64(500) || len(kw) != 1 || kw["foo"] != float64(1) {
		t.Fatalf("model b received max_tokens %v kwargs %v, want 500 and only foo", bb["max_tokens"], kw)
	}
}

func TestModelOutputCapTooSmallForCompletions(t *testing.T) {
	srv, _ := bodyUpstream(t)
	a := testModel("a", srv.URL)
	a.MaxTokensCap = 2
	g := newRoutingGateway(a)

	w, l := call(t, g, nil, `{"model":"a","n":3,"messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "max_tokens_cap_exceeded") || l.StatusCode != 400 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
}

func TestModelRejectsMediaItDoesNotAccept(t *testing.T) {
	srv, received := bodyUpstream(t)
	a := testModel("a", srv.URL)
	a.BlockImage = true
	g := newRoutingGateway(a)

	image := `{"model":"a","messages":[{"role":"user","content":[{"type":"text","text":"what is this"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AA=="}}]}]}`
	w, l := call(t, g, nil, image)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "unsupported_input") || l.StatusCode != 400 {
		t.Fatalf("image request: got %d %s", w.Code, w.Body)
	}
	if received("a") != nil {
		t.Fatal("a rejected request reached the upstream")
	}

	audio := `{"model":"a","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"AA==","format":"wav"}}]}]}`
	if w, _ := call(t, g, nil, audio); w.Code != 200 {
		t.Fatalf("audio request: got %d %s", w.Code, w.Body)
	}
	if w, _ := call(t, g, nil, chatBody); w.Code != 200 {
		t.Fatalf("text request: got %d %s", w.Code, w.Body)
	}
}

func TestDeniedInputFindsNestedParts(t *testing.T) {
	m := &store.Model{BlockImage: true, BlockAudio: true}
	cases := []struct {
		body string
		want string
	}{
		{`{"messages":[{"role":"user","content":"hi"}]}`, ""},
		{`{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"AA=="}}]}]}`, "image or video"},
		{`{"messages":[{"role":"user","content":[{"type":"tool_result","content":[{"type":"image","source":{}}]}]}]}`, "image or video"},
		{`{"messages":[{"role":"user","content":[{"type":"video_url","video_url":{"url":"http://x/v.mp4"}}]}]}`, "image or video"},
		{`{"messages":[{"role":"user","content":[{"type":"audio_url","audio_url":{"url":"http://x/a.wav"}}]}]}`, "audio"},
		// vLLM takes parts without a type, and media in score inputs.
		{`{"messages":[{"role":"user","content":[{"image_url":"http://x/i.png"}]}]}`, "image or video"},
		{`{"text_1":"a","data_2":{"content":[{"type":"image_url","image_url":{"url":"http://x/i.png"}}]}}`, "image or video"},
		// A tool's own arguments and schema may use the same names.
		{`{"messages":[{"role":"assistant","content":[{"type":"tool_use","input":{"image_url":"http://x/i.png"}}]}],"tools":[{"input_schema":{"properties":{"image_url":{"type":"string"}}}}]}`, ""},
	}
	for _, c := range cases {
		var body map[string]any
		if err := json.Unmarshal([]byte(c.body), &body); err != nil {
			t.Fatal(err)
		}
		if got := deniedInput(m, body); got != c.want {
			t.Errorf("deniedInput(%s) = %q, want %q", c.body, got, c.want)
		}
	}
	if got := deniedInput(&store.Model{}, map[string]any{"messages": []any{map[string]any{"type": "image_url"}}}); got != "" {
		t.Errorf("a model refusing no media denied %q", got)
	}
}

func TestThinkingOnlyForOpenAICompatibleChat(t *testing.T) {
	body := map[string]any{"model": "x", "messages": []any{}}
	prepared := func(provider, path, thinking string) map[string]any {
		t.Helper()
		c, err := adapter.Prepare(adapter.Upstream{Provider: provider, URL: "http://up/v1", Model: "m", Thinking: thinking}, path, body, http.Header{})
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(c.Body, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if kw, _ := prepared("openai", "/v1/chat/completions", "on")["chat_template_kwargs"].(map[string]any); kw["enable_thinking"] != true {
		t.Fatalf("openai chat with thinking on: kwargs %v", kw)
	}
	for _, c := range []struct{ provider, path, thinking string }{
		{"openai", "/v1/chat/completions", ""},
		{"azure", "/v1/chat/completions", "off"},
		{"openai", "/v1/completions", "off"},
	} {
		if kw, ok := prepared(c.provider, c.path, c.thinking)["chat_template_kwargs"]; ok {
			t.Errorf("%+v: unexpected chat_template_kwargs %v", c, kw)
		}
	}
	if _, ok := body["chat_template_kwargs"]; ok {
		t.Fatal("Prepare changed the client's body")
	}
}
