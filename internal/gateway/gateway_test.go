// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Upstream error bodies: error JSON is relayed as is, anything else (an HTML
// proxy page naming internal hosts) is replaced by the gateway's own error.
func TestRelayUpstreamErrorBody(t *testing.T) {
	reply := func(status int, ctype, body string) func(http.ResponseWriter, string) {
		return func(w http.ResponseWriter, _ string) {
			w.Header().Set("Content-Type", ctype)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	html := `<html><body>403 Forbidden<hr>nginx at gpu-node-07.internal</body></html>`
	h := newPIIHarness(t, SafetyConfig{Action: "block"}, reply(403, "text/html", html))
	w, l := h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 403 || strings.Contains(w.Body.String(), "gpu-node-07") || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("html relayed: %d %s %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	var e struct {
		Error struct{ Message, Code string } `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Error.Message != "upstream returned HTTP 403" || e.Error.Code != "upstream_error" {
		t.Fatalf("body %s (%v)", w.Body, err)
	}
	if l.Error == nil || !strings.Contains(*l.Error, "gpu-node-07") || l.StatusCode != 403 {
		t.Errorf("log must keep the original: %v %d", l.Error, l.StatusCode)
	}

	// Anthropic clients get the Anthropic error shape.
	h = newPIIHarness(t, SafetyConfig{Action: "block"}, reply(404, "text/plain", "no route to backend 10.0.0.5")).anthropicUpstream()
	w, _ = h.do(t, "/v1/messages", `{"model":"m","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 404 || !strings.Contains(w.Body.String(), `"type":"error"`) || !strings.Contains(w.Body.String(), "upstream returned HTTP 404") || strings.Contains(w.Body.String(), "10.0.0.5") {
		t.Fatalf("anthropic: %d %s", w.Code, w.Body)
	}

	// vLLM error JSON passes through unchanged.
	vllm := `{"object":"error","message":"invalid tool_choice","type":"BadRequestError","param":null,"code":400}`
	h = newPIIHarness(t, SafetyConfig{Action: "block"}, reply(400, "application/json", vllm))
	w, _ = h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 400 || w.Body.String() != vllm {
		t.Fatalf("json error rewritten: %d %s", w.Code, w.Body)
	}
}

func TestSchedulerPriorityAndTimeout(t *testing.T) {
	s := NewScheduler()
	ctx := context.Background()
	rel1, _, err := s.Acquire(ctx, "m", 1, 1, time.Second)
	if err != nil {
		t.Fatal(err)
	}

	// Queue low first, then high: high must be granted first.
	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	start := func(name string, prio int) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel, _, err := s.Acquire(ctx, "m", 1, prio, 2*time.Second)
			if err != nil {
				t.Errorf("%s: %v", name, err)
				return
			}
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			rel()
		}()
	}
	start("low", 0)
	time.Sleep(20 * time.Millisecond)
	start("high", 2)
	time.Sleep(20 * time.Millisecond)
	if q := s.Queued("m"); q != 2 {
		t.Fatalf("queued = %d, want 2", q)
	}
	rel1()
	wg.Wait()
	if len(order) != 2 || order[0] != "high" {
		t.Fatalf("order = %v, want high first", order)
	}

	// Timeout while full.
	hold, _, _ := s.Acquire(ctx, "m", 1, 1, time.Second)
	if _, q, err := s.Acquire(ctx, "m", 1, 1, 50*time.Millisecond); err != ErrQueueTimeout || q < 50*time.Millisecond {
		t.Fatalf("want queue timeout, got %v after %v", err, q)
	}
	if s.Queued("m") != 0 {
		t.Fatal("timed-out waiter left in queue")
	}
	hold()
	hold() // idempotent
	if _, _, err := s.Acquire(ctx, "m", 1, 1, 10*time.Millisecond); err != nil {
		t.Fatalf("slot not returned: %v", err)
	}
}

func TestBalancer(t *testing.T) {
	b := NewBalancer()
	ups := []store.Upstream{
		{ID: "a", URL: "http://a:8000/v1", Weight: 1, Enabled: true},
		{ID: "b", URL: "http://b:8000/v1", Weight: 1, Enabled: true},
		{ID: "c", URL: "http://c:8000/v1", Weight: 1, Enabled: false},
	}
	now := time.Now()
	// Least in-flight spreads load across a and b, never c.
	u1, d1, _ := b.Pick(ups, nil, now)
	u2, d2, _ := b.Pick(ups, nil, now)
	if u1.ID == u2.ID || u1.ID == "c" || u2.ID == "c" {
		t.Fatalf("picked %s and %s", u1.ID, u2.ID)
	}
	d1()
	d2()

	// Ejected upstream is skipped; tried set is honoured.
	b.MarkFailed("a", now)
	for i := 0; i < 5; i++ {
		u, d, _ := b.Pick(ups, nil, now)
		d()
		if u.ID != "b" {
			t.Fatalf("picked ejected upstream %s", u.ID)
		}
	}
	if _, _, ok := b.Pick(ups, map[string]bool{"b": true, "a": true}, now); ok {
		t.Fatal("picked despite all tried")
	}
	// All ejected: still try the one recovering soonest.
	b.MarkFailed("b", now.Add(time.Second))
	if u, d, ok := b.Pick(ups, nil, now); !ok || u.ID != "a" {
		t.Fatalf("fallback pick = %v %v", u.ID, ok)
	} else {
		d()
	}
	// Ejection expires.
	if h, _ := b.Status("a", now.Add(ejectFor+time.Second)); !h {
		t.Fatal("ejection did not expire")
	}
	// Weight: heavier upstream takes more concurrent load.
	w := []store.Upstream{{ID: "x", Weight: 3, Enabled: true}, {ID: "y", Weight: 1, Enabled: true}}
	counts := map[string]int{}
	var dones []func()
	for i := 0; i < 8; i++ {
		u, d, _ := b.Pick(w, nil, now)
		counts[u.ID]++
		dones = append(dones, d)
	}
	if counts["x"] != 6 || counts["y"] != 2 {
		t.Fatalf("weighted split = %v, want x:6 y:2", counts)
	}
	for _, d := range dones {
		d()
	}
}

func TestCapMaxTokens(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{}`, `{"max_tokens":100}`},
		{`{"max_tokens":50}`, `{"max_tokens":50}`},
		{`{"max_tokens":500}`, `{"max_tokens":100}`},
		{`{"max_completion_tokens":900}`, `{"max_completion_tokens":100}`},
	}
	for _, c := range cases {
		var body map[string]any
		dec := json.NewDecoder(stringsReader(c.in))
		dec.UseNumber()
		_ = dec.Decode(&body)
		capMaxTokens(body, 100, 1)
		got, _ := json.Marshal(body)
		if string(got) != c.want {
			t.Errorf("%s -> %s, want %s", c.in, got, c.want)
		}
	}
}

// n, best_of and a list of prompts multiply the output: the cap and the
// prepaid reservation cover all completions, not one.
func TestCapMaxTokensAcrossCompletions(t *testing.T) {
	decode := func(s string) map[string]any {
		var body map[string]any
		dec := json.NewDecoder(stringsReader(s))
		dec.UseNumber()
		if err := dec.Decode(&body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	for _, c := range []struct {
		path, in string
		want     int
	}{
		{"/v1/chat/completions", `{}`, 1},
		{"/v1/chat/completions", `{"n":4}`, 4},
		{"/v1/chat/completions", `{"n":2,"best_of":5}`, 5},
		{"/v1/chat/completions", `{"n":0,"best_of":-3}`, 1},
		{"/v1/completions", `{"prompt":"hi","n":3}`, 3},
		{"/v1/completions", `{"prompt":["a","b","c"],"n":2}`, 6},
		{"/v1/completions", `{"prompt":[[1,2],[3]]}`, 2},
		{"/v1/completions", `{"prompt":[1,2,3]}`, 1}, // one tokenized prompt
		{"/v1/chat/completions", `{"prompt":["a","b"]}`, 1},
		{"/v1/chat/completions", `{"n":1e30}`, maxCompletionsParam},
	} {
		if got := completions(decode(c.in), c.path); got != c.want {
			t.Errorf("completions(%s %s) = %d, want %d", c.path, c.in, got, c.want)
		}
	}

	body := decode(`{"max_tokens":500}`)
	if !capMaxTokens(body, 100, 4) || outputLimit(body) != 25 {
		t.Errorf("cap 100 over 4 completions: max_tokens = %v, want 25", body["max_tokens"])
	}
	body = decode(`{"max_tokens":10}`)
	if !capMaxTokens(body, 100, 4) || outputLimit(body) != 10 {
		t.Errorf("a request below the split cap is kept: max_tokens = %v", body["max_tokens"])
	}
	body = decode(`{"max_tokens":10}`)
	if capMaxTokens(body, 3, 4) || outputLimit(body) != 10 {
		t.Errorf("cap 3 over 4 completions must be refused, body untouched: %v", body)
	}

	m := &store.Model{OutputPrice: 8}
	if got, one := estimateCost(m, 0, 100, 6), estimateCost(m, 0, 100, 1); math.Abs(got-6*one) > 1e-12 {
		t.Errorf("reservation for 6 completions = %v, want 6 x %v", got, one)
	}
}

func TestClientIPAndAllowlist(t *testing.T) {
	trusted, err := ParseCIDRs("10.0.0.0/8, 127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	r.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.9, 10.1.2.3")
	if ip := ClientIP(r, trusted); ip != "203.0.113.9" {
		t.Fatalf("via trusted proxy = %s", ip)
	}
	r.RemoteAddr = "198.51.100.1:5555" // untrusted peer: header ignored
	if ip := ClientIP(r, trusted); ip != "198.51.100.1" {
		t.Fatalf("untrusted peer = %s", ip)
	}
	if !ipAllowed("192.168.1.20", []string{"192.168.1.0/24"}) || ipAllowed("192.168.2.1", []string{"192.168.1.0/24", "10.0.0.1"}) {
		t.Fatal("allowlist mismatch")
	}
	if !ValidIPEntry("2001:db8::/32") || ValidIPEntry("nope") {
		t.Fatal("ValidIPEntry")
	}
}

func TestUsageNormalisation(t *testing.T) {
	var tk tokens
	tk.merge(&usage{InputTokens: 12}) // anthropic message_start
	tk.merge(&usage{OutputTokens: 5}) // message_delta
	tk.merge(&usage{OutputTokens: 9}) // cumulative
	if tk.prompt != 12 || tk.completion != 9 {
		t.Fatalf("anthropic = %+v", tk)
	}
	var rr tokens
	rr.merge(&usage{TotalTokens: 40}) // rerank
	if rr.prompt != 40 || rr.completion != 0 {
		t.Fatalf("rerank = %+v", rr)
	}
}

func stringsReader(s string) *strings.Reader { return strings.NewReader(s) }

func TestEngineStatsRouting(t *testing.T) {
	body := `# HELP vllm:num_requests_running x
vllm:num_requests_running{engine="0",model_name="m"} 3.0
vllm:num_requests_waiting{engine="0",model_name="m"} 2.0
vllm:kv_cache_usage_perc{engine="0",model_name="m"} 0.95
vllm:num_requests_running{engine="0",model_name="other"} 50.0`
	st, ok := parseEngineMetrics(body, "m")
	if !ok || st.Running != 3 || st.Waiting != 2 || st.KVCache != 0.95 {
		t.Fatalf("parsed %+v %v", st, ok)
	}
	if metricsURL("http://h:8000/v1/") != "http://h:8000/metrics" {
		t.Fatal("metricsURL")
	}
	// An upstream that is busy with other clients' traffic loses to an idle one,
	// even though the gateway has no requests in flight on either.
	b := NewBalancer()
	now := time.Now()
	b.SetStats("busy", EngineStats{Running: 8, Waiting: 4, KVCache: 0.97, At: now})
	b.SetStats("idle", EngineStats{Running: 0, At: now})
	ups := []store.Upstream{{ID: "busy", Weight: 1, Enabled: true}, {ID: "idle", Weight: 1, Enabled: true}}
	for i := 0; i < 4; i++ {
		u, d, _ := b.Pick(ups, nil, now)
		d()
		if u.ID != "idle" {
			t.Fatalf("picked %s", u.ID)
		}
	}
	// Stale stats are ignored.
	if _, fresh := b.Stats("busy", now.Add(statsTTL+time.Second)); fresh {
		t.Fatal("stale stats reported fresh")
	}
}

func TestPrefixAffinity(t *testing.T) {
	b := NewBalancer()
	now := time.Now()
	ups := []store.Upstream{{ID: "u1", Weight: 1, Enabled: true}, {ID: "u2", Weight: 1, Enabled: true}, {ID: "u3", Weight: 1, Enabled: true}}
	body := func(sys string) map[string]any {
		return map[string]any{"messages": []any{map[string]any{"role": "system", "content": sys}, map[string]any{"role": "user", "content": "hi"}}}
	}
	long := strings.Repeat("You are a helpful assistant for ACME. ", 10)
	k := prefixKey(body(long))
	if k == 0 || prefixKey(body("short")) != 0 {
		t.Fatal("prefixKey thresholds")
	}
	// Same prefix sticks to one upstream.
	first, d, _ := b.PickAffine(ups, nil, now, k)
	d()
	for i := 0; i < 10; i++ {
		u, d, _ := b.PickAffine(ups, nil, now, k)
		d()
		if u.ID != first.ID {
			t.Fatalf("affinity broke: %s then %s", first.ID, u.ID)
		}
	}
	// Different prefixes spread across upstreams.
	seen := map[string]bool{}
	for i := 0; i < 30; i++ {
		u, d, _ := b.PickAffine(ups, nil, now, prefixKey(body(fmt.Sprintf("%s tenant-%d", long, i))))
		d()
		seen[u.ID] = true
	}
	if len(seen) < 3 {
		t.Fatalf("prefixes not spread: %v", seen)
	}
	// An overloaded affine upstream is abandoned for the least-loaded one.
	b.SetStats(first.ID, EngineStats{Running: 10, Waiting: 5, At: now})
	u, d, _ := b.PickAffine(ups, nil, now, k)
	d()
	if u.ID == first.ID {
		t.Fatal("affinity kept an overloaded upstream")
	}
}
