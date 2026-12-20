// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// fakeUpstream answers /v1/chat/completions per served model name and
// records the order in which models were called.
type fakeUpstream struct {
	*httptest.Server
	mu       sync.Mutex
	hits     []string
	behavior map[string]http.HandlerFunc
}

func newFakeUpstream(t *testing.T) *fakeUpstream {
	f := &fakeUpstream{behavior: map[string]http.HandlerFunc{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.hits = append(f.hits, body.Model)
		h := f.behavior[body.Model]
		f.mu.Unlock()
		if h == nil {
			h = okAnswer(body.Model)
		}
		h(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeUpstream) calls() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.hits, ",")
}

func okAnswer(model string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"model":%q,"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2}}`, model)
	}
}

func status(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}
}

func testModel(name, baseURL string) *store.Model {
	return &store.Model{ID: "mdl_" + name, Name: name, Enabled: true, Aliases: []string{}, FallbackModels: []string{},
		Upstreams: []store.Upstream{{ID: "ups_" + name, URL: baseURL + "/v1", UpstreamModel: name, Weight: 1, Enabled: true}}}
}

func newRoutingGateway(models ...*store.Model) *Gateway {
	c := NewCatalog(nil)
	byName := map[string]*store.Model{}
	for _, m := range models {
		byName[m.Name] = m
	}
	c.models, c.modelList, c.budgets, c.loadedAt = byName, models, map[string]store.ProjectBudget{}, time.Now()
	return New(c, NewRecorder(nil), nil, 100*time.Millisecond, nil)
}

// call runs one chat completion through handle and returns the response and its log.
func call(t *testing.T, g *Gateway, k *store.APIKey, body string) (*httptest.ResponseRecorder, store.RequestLog) {
	t.Helper()
	if k == nil {
		k = &store.APIKey{ID: "key", ProjectID: "p", Status: "active", Priority: "normal"}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	g.handle(w, r, endpoints[0], k)
	select {
	case l := <-g.Recorder.ch:
		return w, l
	default:
		t.Fatal("no request log recorded")
	}
	return nil, store.RequestLog{}
}

func note(l store.RequestLog) string {
	if l.RouteNote == nil {
		return ""
	}
	return *l.RouteNote
}

const chatBody = `{"model":"a","messages":[{"role":"user","content":"hi"}]}`

func TestFallbackChainOrder(t *testing.T) {
	up := newFakeUpstream(t)
	a, b, c := testModel("a", up.URL), testModel("b", up.URL), testModel("c", up.URL)
	a.FallbackModels = []string{"b", "c"}
	up.behavior["a"] = status(500, `{"error":"boom"}`)       // 5xx: held, not relayed
	up.behavior["b"] = status(503, `{"error":"overloaded"}`) // 503 exhausts upstream retries
	g := newRoutingGateway(a, b, c)

	w, l := call(t, g, nil, chatBody)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"model":"c"`) {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if got := up.calls(); got != "a,b,c" {
		t.Fatalf("calls = %s, want a,b,c", got)
	}
	if l.Model != "c" || l.StatusCode != 200 || l.Error != nil {
		t.Fatalf("log = model %s status %d err %v", l.Model, l.StatusCode, l.Error)
	}
	if want := "fallback:upstream_5xx from a; fallback:upstream_unavailable from b"; note(l) != want {
		t.Fatalf("route_note = %q, want %q", note(l), want)
	}
}

func TestFallbackChainsComposeAndCyclesStop(t *testing.T) {
	up := newFakeUpstream(t)
	a, b, c := testModel("a", up.URL), testModel("b", up.URL), testModel("c", up.URL)
	a.FallbackModels = []string{"b"}
	b.FallbackModels = []string{"a", "c"} // cycle back to a, then c
	c.FallbackModels = []string{"b", "a"}
	for _, n := range []string{"a", "b", "c"} {
		up.behavior[n] = status(500, `{"error":"down `+n+`"}`)
	}
	g := newRoutingGateway(a, b, c)

	w, l := call(t, g, nil, chatBody)
	if got := up.calls(); got != "a,b,c" {
		t.Fatalf("calls = %s, want each model once", got)
	}
	// Nothing left: the last upstream error is relayed as is.
	if w.Code != 500 || w.Body.String() != `{"error":"down c"}` || l.StatusCode != 500 || l.Model != "c" {
		t.Fatalf("got %d %q, log %d %s", w.Code, w.Body, l.StatusCode, l.Model)
	}
}

func TestFallbackSkipsModelsTheKeyCannotUse(t *testing.T) {
	up := newFakeUpstream(t)
	a, b, c := testModel("a", up.URL), testModel("b", up.URL), testModel("c", up.URL)
	a.FallbackModels = []string{"b", "c", "missing"}
	up.behavior["a"] = status(502, `bad gateway`)
	g := newRoutingGateway(a, b, c)
	k := &store.APIKey{ID: "key", ProjectID: "p", Status: "active", Priority: "normal", Models: []string{"a", "c"}}

	w, l := call(t, g, k, chatBody)
	if w.Code != 200 || up.calls() != "a,c" || l.Model != "c" {
		t.Fatalf("got %d calls %s model %s", w.Code, up.calls(), l.Model)
	}
}

func TestFallbackOnModelBusy(t *testing.T) {
	up := newFakeUpstream(t)
	a, b := testModel("a", up.URL), testModel("b", up.URL)
	a.MaxConcurrency = 1
	a.FallbackModels = []string{"b"}
	g := newRoutingGateway(a, b)
	release, _, err := g.Scheduler.Acquire(context.Background(), a.ID, 1, 1, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	w, l := call(t, g, nil, chatBody)
	if w.Code != 200 || up.calls() != "b" || note(l) != "fallback:model_busy from a" {
		t.Fatalf("got %d calls %s note %q", w.Code, up.calls(), note(l))
	}
}

func TestNoFallbackOnceStreamStarted(t *testing.T) {
	up := newFakeUpstream(t)
	a, b := testModel("a", up.URL), testModel("b", up.URL)
	a.FallbackModels = []string{"b"}
	up.behavior["a"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"he\"}}]}\n\n"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // upstream dies mid-stream
	}
	g := newRoutingGateway(a, b)

	w, l := call(t, g, nil, `{"model":"a","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if up.calls() != "a" {
		t.Fatalf("calls = %s: fell back after bytes were written", up.calls())
	}
	if !strings.Contains(w.Body.String(), `"he"`) || l.Model != "a" || note(l) != "" || l.Error == nil {
		t.Fatalf("body %q model %s note %q err %v", w.Body, l.Model, note(l), l.Error)
	}
}

func TestClientErrorsAreNotRerouted(t *testing.T) {
	up := newFakeUpstream(t)
	a, b := testModel("a", up.URL), testModel("b", up.URL)
	a.FallbackModels = []string{"b"}
	a.LongContextModel = "b"
	up.behavior["a"] = status(400, `{"error":{"message":"temperature must be >= 0"}}`)
	g := newRoutingGateway(a, b)

	w, l := call(t, g, nil, chatBody)
	if w.Code != 400 || up.calls() != "a" || !strings.Contains(w.Body.String(), "temperature") || l.StatusCode != 400 {
		t.Fatalf("got %d %q calls %s", w.Code, w.Body, up.calls())
	}
}

func TestLongContextPreRouting(t *testing.T) {
	up := newFakeUpstream(t)
	a, long := testModel("a", up.URL), testModel("long", up.URL)
	a.ContextWindow = 1000
	a.LongContextModel = "long"
	g := newRoutingGateway(a, long)

	// 1200 Han characters count 1200 tokens: over a's window.
	big := fmt.Sprintf(`{"model":"a","max_tokens":10,"messages":[{"role":"user","content":%q}]}`, strings.Repeat("长", 1200))
	w, l := call(t, g, nil, big)
	if w.Code != 200 || up.calls() != "long" || l.Model != "long" || note(l) != "long_context from a" {
		t.Fatalf("got %d calls %s model %s note %q", w.Code, up.calls(), l.Model, note(l))
	}

	// A small request stays; so does one whose output reservation fits.
	up.hits = nil
	if _, l := call(t, g, nil, chatBody); up.calls() != "a" || note(l) != "" {
		t.Fatalf("small request routed: calls %s note %q", up.calls(), note(l))
	}
	// A large max_tokens alone pushes the request over the window.
	up.hits = nil
	if _, l := call(t, g, nil, `{"model":"a","max_tokens":2000,"messages":[{"role":"user","content":"hi"}]}`); up.calls() != "long" || l.Model != "long" {
		t.Fatalf("max_tokens not counted: calls %s", up.calls())
	}
}

func TestContextLengthErrorRetries(t *testing.T) {
	ctxErr := `{"object":"error","message":"This model's maximum context length is 4096 tokens. However, you requested 5000 tokens.","type":"BadRequestError","code":400}`

	t.Run("long_context_model", func(t *testing.T) {
		up := newFakeUpstream(t)
		a, long := testModel("a", up.URL), testModel("long", up.URL)
		a.LongContextModel = "long" // window unknown: no pre-routing
		up.behavior["a"] = status(400, ctxErr)
		g := newRoutingGateway(a, long)
		w, l := call(t, g, nil, chatBody)
		if w.Code != 200 || up.calls() != "a,long" || l.Model != "long" || note(l) != "long_context:context_length from a" {
			t.Fatalf("got %d calls %s model %s note %q", w.Code, up.calls(), l.Model, note(l))
		}
	})

	t.Run("larger_fallback", func(t *testing.T) {
		up := newFakeUpstream(t)
		a, small, big := testModel("a", up.URL), testModel("small", up.URL), testModel("big", up.URL)
		a.ContextWindow, small.ContextWindow, big.ContextWindow = 4096, 2048, 32768
		a.FallbackModels = []string{"small", "big"}
		up.behavior["a"] = status(400, ctxErr)
		g := newRoutingGateway(a, small, big)
		w, l := call(t, g, nil, chatBody)
		if w.Code != 200 || up.calls() != "a,big" || l.Model != "big" {
			t.Fatalf("got %d calls %s model %s", w.Code, up.calls(), l.Model)
		}
	})

	t.Run("nowhere_to_go", func(t *testing.T) {
		up := newFakeUpstream(t)
		a := testModel("a", up.URL)
		up.behavior["a"] = status(400, ctxErr)
		g := newRoutingGateway(a)
		w, l := call(t, g, nil, chatBody)
		if w.Code != 400 || w.Body.String() != ctxErr || l.StatusCode != 400 || l.Error == nil || note(l) != "" {
			t.Fatalf("got %d %q", w.Code, w.Body)
		}
	})
}

func TestEstimatePromptTokens(t *testing.T) {
	body := map[string]any{
		"system": "You are terse.", // 14 bytes -> 4
		"messages": []any{
			map[string]any{"role": "user", "content": "你好世界"}, // 4 + role 1 + 4 Han
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": "abcdefgh"},                                                 // type 1 + 2
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": strings.Repeat("x", 4000)}}, // type 3, image skipped
			}},
		},
	}
	// messages: 2*4 framing + (1+4) + (1 + 1+2 + 3) = 20; system 4.
	if got := estimatePromptTokens(body); got != 24 {
		t.Fatalf("estimate = %d, want 24", got)
	}
	if got := routeOutput(map[string]any{}); got != defaultRouteOutput {
		t.Fatalf("default output = %d", got)
	}
	for _, s := range []string{
		`{"message":"This model's maximum context length is 32768 tokens. However, you requested 40000 tokens"}`,
		`{"error":{"code":"context_length_exceeded"}}`,
		`{"error":{"message":"prompt is too long: 210000 tokens > 200000 maximum"}}`,
		`{"message":"The decoder prompt (length 9000) is longer than the maximum model length of 8192."}`,
	} {
		if !isContextLengthError([]byte(s)) {
			t.Errorf("not detected: %s", s)
		}
	}
	if isContextLengthError([]byte(`{"message":"temperature must be non-negative"}`)) {
		t.Error("false positive")
	}
}

// A held 5xx relayed at the end of the chain still reaches the client in the
// client's format, not the provider's.
func TestHeldErrorIsConverted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"overloaded"}}`))
	}))
	t.Cleanup(srv.Close)
	a := testModel("a", srv.URL)
	a.Upstreams[0].Provider = "anthropic"
	g := newRoutingGateway(a)

	w, _ := call(t, g, nil, chatBody)
	if w.Code != 500 || w.Body.String() != `{"error":{"code":null,"message":"overloaded","type":"server_error"}}` {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
}

// A 500 moves on to the model's next upstream; a 503 ejects the upstream and
// a 5xx never marks it healthy.
func TestUpstream5xxRetryAndHealth(t *testing.T) {
	var hits500, hits503 int
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits500++
		http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(bad.Close)
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits503++
		http.Error(w, `{"error":"overloaded"}`, http.StatusServiceUnavailable)
	}))
	t.Cleanup(busy.Close)
	good := newFakeUpstream(t)
	a := testModel("a", bad.URL)
	a.Upstreams = append(a.Upstreams,
		store.Upstream{ID: "ups_busy", URL: busy.URL + "/v1", UpstreamModel: "a", Weight: 1, Enabled: true},
		store.Upstream{ID: "ups_good", URL: good.URL + "/v1", UpstreamModel: "a", Weight: 1, Enabled: true})
	g := newRoutingGateway(a)

	w, _ := call(t, g, nil, chatBody)
	if w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	now := time.Now()
	if ok, _ := g.Balancer.Status("ups_busy", now); hits503 > 0 && ok {
		t.Error("503 upstream still healthy")
	}
	if ok, _ := g.Balancer.Status("ups_a", now); !ok {
		t.Error("a 500 must not eject the upstream")
	}
	// An ejected upstream that answers 500 is not restored.
	g.Balancer.MarkFailed("ups_a", now)
	a.Upstreams = a.Upstreams[:1]
	_, _ = call(t, g, nil, chatBody)
	if ok, _ := g.Balancer.Status("ups_a", time.Now()); ok {
		t.Error("a 500 marked the upstream healthy")
	}
}
