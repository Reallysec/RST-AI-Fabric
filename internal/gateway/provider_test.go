// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// End-to-end through serve/relay/pipeStream with fake provider servers: the
// client gets its own format back, and metering, TTFT and content capture
// work as with passthrough.

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("adapter/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
}

func testGateway() *Gateway {
	return &Gateway{Scheduler: NewScheduler(), Balancer: NewBalancer(), HTTP: &http.Client{Timeout: 5 * time.Second},
		Metrics: NewMetrics(), QueueTimeout: time.Second}
}

func endpointFor(path string) endpoint {
	for _, ep := range endpoints {
		if ep.path == path {
			return ep
		}
	}
	panic(path)
}

// run sends body to path through g.serve and returns the recorder and request state.
func run(t *testing.T, g *Gateway, path, body string, m *store.Model) (*httptest.ResponseRecorder, *request, int, string) {
	t.Helper()
	var parsed map[string]any
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		t.Fatal(err)
	}
	ep := endpointFor(path)
	req := &request{ep: ep, key: &store.APIKey{ID: "k", Priority: "normal"}, body: parsed,
		stream: parsed["stream"] == true, log: store.RequestLog{CreatedAt: time.Now()}, capture: newCapture([]byte(body)), promptBytes: len(body)}
	if ep.chat && req.stream && !ep.anthropic { // as handle() does
		parsed["stream_options"] = map[string]any{"include_usage": true}
	}
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("anthropic-version", "2023-06-01")
	rec := httptest.NewRecorder()
	status, _, code, _ := g.serve(rec, r, req, m)
	return rec, req, status, code
}

func model(ups ...store.Upstream) *store.Model {
	for i := range ups {
		ups[i].Enabled, ups[i].Weight = true, 1
		if ups[i].ID == "" {
			ups[i].ID = "u" + string(rune('a'+i))
		}
	}
	return &store.Model{ID: "m", Name: "public", Upstreams: ups}
}

func checkUsage(t *testing.T, req *request, in, out int) {
	t.Helper()
	if req.tok.prompt != in || req.tok.completion != out || !req.gotUsage {
		t.Errorf("metered %d/%d (got usage %v), want %d/%d", req.tok.prompt, req.tok.completion, req.gotUsage, in, out)
	}
}

func TestE2EOpenAIClientToAnthropic(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "sk-ant" || r.Header.Get("anthropic-version") == "" || r.Header.Get("Authorization") != "Bearer sk-ant" { // non-anthropic.com host: both headers
			t.Errorf("bad upstream request %s %v", r.URL, r.Header)
		}
		got = nil
		_ = json.NewDecoder(r.Body).Decode(&got)
		if got["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write(fixture(t, "anthropic_stream.sse"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture(t, "anthropic_response.json"))
	}))
	defer srv.Close()
	m := model(store.Upstream{Provider: "anthropic", URL: srv.URL + "/v1", APIKey: "sk-ant", UpstreamModel: "claude-x"})
	g := testGateway()

	rec, req, status, _ := run(t, g, "/v1/chat/completions",
		`{"model":"public","stream":true,"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"weather?"}]}`, m)
	if status != 0 || rec.Code != 200 {
		t.Fatalf("status %d / %d: %s", status, rec.Code, rec.Body)
	}
	if got["model"] != "claude-x" || got["system"] != "be brief" || got["max_tokens"] == nil || got["stream_options"] != nil {
		t.Errorf("upstream body = %v", got)
	}
	body := rec.Body.String()
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(body, `"object":"chat.completion.chunk"`) || !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Errorf("client stream:\n%s", body)
	}
	checkUsage(t, req, 30, 37)
	if req.log.TTFTMS == nil || req.capture.response.String() != "Let me check." {
		t.Errorf("ttft %v capture %q", req.log.TTFTMS, req.capture.response.String())
	}

	rec, req, _, _ = run(t, g, "/v1/chat/completions", `{"model":"public","messages":[{"role":"user","content":"weather?"}]}`, m)
	if !strings.Contains(rec.Body.String(), `"finish_reason":"tool_calls"`) {
		t.Errorf("client json: %s", rec.Body)
	}
	checkUsage(t, req, 150, 42)
}

func TestE2EAnthropicClientToGemini(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models/gemini-2.5-flash:streamGenerateContent" || r.URL.Query().Get("alt") != "sse" || r.Header.Get("x-goog-api-key") != "g-key" {
			t.Errorf("bad upstream request %s %v", r.URL, r.Header)
		}
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b["contents"] == nil || b["systemInstruction"] == nil || b["model"] != nil {
			t.Errorf("upstream body = %v", b)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(fixture(t, "gemini_stream.sse"))
	}))
	defer srv.Close()
	m := model(store.Upstream{Provider: "gemini", URL: srv.URL, APIKey: "g-key", UpstreamModel: "gemini-2.5-flash"})
	rec, req, status, _ := run(t, testGateway(), "/v1/messages",
		`{"model":"public","max_tokens":100,"stream":true,"system":"be brief","messages":[{"role":"user","content":"weather?"}]}`, m)
	if status != 0 || rec.Code != 200 {
		t.Fatalf("status %d / %d: %s", status, rec.Code, rec.Body)
	}
	body := rec.Body.String()
	for _, want := range []string{"event: message_start", `"type":"tool_use"`, `"stop_reason":"tool_use"`, "event: message_stop"} {
		if !strings.Contains(body, want) {
			t.Errorf("client stream lacks %s:\n%s", want, body)
		}
	}
	checkUsage(t, req, 30, 37)
	if req.capture.response.String() != "Let me check." {
		t.Errorf("capture %q", req.capture.response.String())
	}
}

func TestE2EAzure(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Header.Get("api-key") != "az" || r.Header.Get("Authorization") != "" || r.URL.Query().Get("api-version") == "" {
			t.Errorf("bad upstream request %s %v", r.URL, r.Header)
		}
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		if _, ok := b["priority"]; ok {
			t.Error("vLLM priority sent to Azure")
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/embeddings"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"object":"list","data":[{"embedding":[0.1]}],"usage":{"prompt_tokens":4,"total_tokens":4}}`)
		case b["stream"] == true:
			if so, _ := b["stream_options"].(map[string]any); so["include_usage"] != true {
				t.Error("usage not requested from Azure stream")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write(fixture(t, "openai_stream.sse"))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(fixture(t, "openai_chat_response.json"))
		}
	}))
	defer srv.Close()
	m := model(store.Upstream{Provider: "azure", URL: srv.URL + "/openai/deployments/gpt4o", APIKey: "az", UpstreamModel: "gpt-4o"})
	m.PriorityScheduling = true
	g := testGateway()

	// OpenAI client: passthrough body, Azure URL and auth.
	rec, req, _, _ := run(t, g, "/v1/chat/completions", `{"model":"public","stream":true,"messages":[{"role":"user","content":"hi"}]}`, m)
	if !strings.Contains(rec.Body.String(), `"reasoning_content":"Weather?"`) {
		t.Errorf("passthrough stream altered:\n%s", rec.Body)
	}
	checkUsage(t, req, 30, 37)

	// Anthropic client: converted both ways.
	rec, req, _, _ = run(t, g, "/v1/messages", `{"model":"public","max_tokens":50,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, m)
	if !strings.Contains(rec.Body.String(), "event: message_delta") || !strings.Contains(rec.Body.String(), `"partial_json":"ris\"}"`) {
		t.Errorf("anthropic client stream:\n%s", rec.Body)
	}
	checkUsage(t, req, 30, 37)
	rec, req, _, _ = run(t, g, "/v1/messages", `{"model":"public","max_tokens":50,"messages":[{"role":"user","content":"hi"}]}`, m)
	if !strings.Contains(rec.Body.String(), `"type":"message"`) {
		t.Errorf("anthropic client json: %s", rec.Body)
	}
	checkUsage(t, req, 150, 42)

	_, req, _, _ = run(t, g, "/v1/embeddings", `{"model":"public","input":"hi"}`, m)
	checkUsage(t, req, 4, 0)
	want := []string{"/openai/deployments/gpt4o/chat/completions", "/openai/deployments/gpt4o/chat/completions",
		"/openai/deployments/gpt4o/chat/completions", "/openai/deployments/gpt4o/embeddings"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Errorf("paths = %v", paths)
	}
}

func TestE2EUnsupportedAndErrors(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if strings.HasSuffix(r.URL.Path, "/embeddings") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[],"usage":{"prompt_tokens":2,"total_tokens":2}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: too large"}}`)
	}))
	defer srv.Close()
	g := testGateway()

	// Gemini-only model cannot serve embeddings: 400, nothing sent.
	gem := model(store.Upstream{Provider: "gemini", URL: srv.URL, UpstreamModel: "gemini-2.5-flash"})
	if _, _, status, code := run(t, g, "/v1/embeddings", `{"model":"public","input":"x"}`, gem); status != 400 || code != "unsupported_endpoint" || hits != 0 {
		t.Fatalf("unsupported = %d %s (hits %d)", status, code, hits)
	}
	// Mixed model: only the OpenAI-compatible upstream gets embeddings.
	mixed := model(store.Upstream{Provider: "anthropic", URL: srv.URL + "/anthropic"}, store.Upstream{Provider: "openai", URL: srv.URL + "/v1", UpstreamModel: "e"})
	for i := 0; i < 4; i++ {
		rec, _, status, _ := run(t, g, "/v1/embeddings", `{"model":"public","input":"x"}`, mixed)
		if status != 0 || rec.Code != 200 {
			t.Fatalf("mixed embeddings = %d %d", status, rec.Code)
		}
	}
	// Upstream errors come back in the client's format.
	ant := model(store.Upstream{Provider: "anthropic", URL: srv.URL + "/v1", UpstreamModel: "claude-x"})
	rec, req, _, _ := run(t, g, "/v1/chat/completions", `{"model":"public","messages":[{"role":"user","content":"x"}]}`, ant)
	if rec.Code != 400 || rec.Body.String() != `{"error":{"code":null,"message":"max_tokens: too large","type":"invalid_request_error"}}` {
		t.Fatalf("error = %d %s", rec.Code, rec.Body)
	}
	if req.log.Error == nil || !strings.Contains(*req.log.Error, "max_tokens") {
		t.Errorf("logged error = %v", req.log.Error)
	}
}
