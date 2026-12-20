// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/promtext"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"github.com/reallysec/rst-ai-fabric/internal/telemetry"
)

type memExporter struct {
	mu    sync.Mutex
	spans []*telemetry.SpanData
}

func (m *memExporter) Export(_ context.Context, s []*telemetry.SpanData) error {
	m.mu.Lock()
	m.spans = append(m.spans, s...)
	m.mu.Unlock()
	return nil
}

func (m *memExporter) take() []*telemetry.SpanData {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.spans
	m.spans = nil
	return out
}

const (
	testKey        = "sk-test-SECRETKEY"
	upstreamSecret = "upstream-SECRETKEY"
	promptText     = "SECRET-PROMPT tell me about my medical record"
	responseText   = "SECRET-RESPONSE you have a cold"
)

// testGateway builds a gateway on an in-memory catalog (no database).
func obsGateway(t *testing.T, upstreamURL string, tr *telemetry.Tracer) (*Gateway, http.Handler) {
	t.Helper()
	c := NewCatalog(nil)
	m := &store.Model{ID: "m1", Name: "qwen", Enabled: true, Aliases: []string{"q"}, InputPrice: 1, OutputPrice: 2, MaxConcurrency: 4,
		Upstreams: []store.Upstream{{ID: "u1", URL: upstreamURL + "/v1", UpstreamModel: "Qwen/Qwen2.5-7B", APIKey: upstreamSecret, Weight: 1, Enabled: true}}}
	now := time.Now()
	c.models = map[string]*store.Model{"qwen": m, "q": m}
	c.modelList = []*store.Model{m}
	c.budgets = map[string]store.ProjectBudget{}
	c.loadedAt = now
	c.keys[HashKey(testKey)] = cachedKey{at: now, key: &store.APIKey{ID: "key1", ProjectID: "proj1", Status: "active", Priority: "normal"}}
	g := New(c, NewRecorder(nil), nil, time.Second, nil)
	g.Tracer = tr
	g.Metrics.Version = "1.2.3"
	mux := http.NewServeMux()
	g.Register(mux)
	return g, mux
}

func post(h http.Handler, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+testKey)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func scrape(t *testing.T, g *Gateway) map[string]*promtext.Family {
	t.Helper()
	r := httptest.NewRequest("GET", "/metrics", nil)
	w := httptest.NewRecorder()
	g.MetricsHandler().ServeHTTP(w, r)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("content type %q", ct)
	}
	fams, err := promtext.Parse(w.Body.String())
	if err != nil {
		t.Fatalf("invalid exposition: %v\n%s", err, w.Body.String())
	}
	return fams
}

// value returns the sample of family fam named name whose labels include want.
func value(t *testing.T, fams map[string]*promtext.Family, fam, name string, want map[string]string) float64 {
	t.Helper()
	f := fams[fam]
	if f == nil {
		t.Fatalf("family %s missing", fam)
	}
next:
	for _, s := range f.Samples {
		if s.Name != name {
			continue
		}
		for k, v := range want {
			if s.Labels[k] != v {
				continue next
			}
		}
		return s.Value
	}
	t.Fatalf("no %s%v", name, want)
	return 0
}

func attrsOf(s *telemetry.SpanData) map[string]any {
	m := map[string]any{}
	for _, a := range s.Attrs {
		m[a.Key] = a.Value
	}
	return m
}

func assertNoSecrets(t *testing.T, spans []*telemetry.SpanData) {
	t.Helper()
	for _, s := range spans {
		for _, a := range s.Attrs {
			v := fmt.Sprint(a.Value)
			if strings.Contains(v, "SECRET") {
				t.Errorf("span %q attribute %s leaks %q", s.Name, a.Key, v)
			}
		}
		if strings.Contains(s.Name+s.StatusMessage, "SECRET") {
			t.Errorf("span %q leaks a secret", s.Name)
		}
	}
}

func TestGatewayRequestSpansAndMetrics(t *testing.T) {
	var gotTraceparent, gotAuth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent, gotAuth = r.Header.Get("traceparent"), r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", responseText)
			fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":3}}\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"x","model":"Qwen/Qwen2.5-7B","choices":[{"message":{"role":"assistant","content":%q}}],"usage":{"prompt_tokens":7,"completion_tokens":5}}`, responseText)
	}))
	defer up.Close()
	exp := &memExporter{}
	tr := telemetry.NewTracer(telemetry.ParentBased(telemetry.AlwaysOn()), exp, telemetry.BatchOptions{Interval: time.Hour})
	g, h := obsGateway(t, up.URL, tr)

	const incoming = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	body := fmt.Sprintf(`{"model":"q","max_tokens":64,"messages":[{"role":"user","content":%q}]}`, promptText)
	w := post(h, "/v1/chat/completions", body, map[string]string{"traceparent": incoming})
	if w.Code != 200 || !strings.Contains(w.Body.String(), responseText) {
		t.Fatalf("status %d %s", w.Code, w.Body.String())
	}
	if gotAuth != "Bearer "+upstreamSecret {
		t.Fatal("upstream auth header lost")
	}
	if err := tr.ForceFlush(context.Background()); err != nil {
		t.Fatal(err)
	}
	spans := exp.take()
	assertNoSecrets(t, spans)
	byKind := map[telemetry.SpanKind]*telemetry.SpanData{}
	var queue *telemetry.SpanData
	for _, s := range spans {
		if s.Name == "gateway.queue_wait" {
			queue = s
		} else {
			byKind[s.Kind] = s
		}
	}
	srv, cli := byKind[telemetry.KindServer], byKind[telemetry.KindClient]
	if len(spans) != 3 || srv == nil || cli == nil || queue == nil {
		t.Fatalf("spans: %+v", spans)
	}
	if srv.Name != "POST /v1/chat/completions" || srv.Context.TraceID.String() != "4bf92f3577b34da6a3ce929d0e0e4736" || srv.Parent.String() != "00f067aa0ba902b7" {
		t.Fatalf("server span %+v", srv)
	}
	if cli.Parent != srv.Context.SpanID || queue.Parent != srv.Context.SpanID || cli.Context.TraceID != srv.Context.TraceID {
		t.Fatal("child spans must hang off the server span")
	}
	if want := cli.Context.Traceparent(); gotTraceparent != want {
		t.Fatalf("upstream traceparent %q, want %q (client span)", gotTraceparent, want)
	}
	sa := attrsOf(srv)
	wantSrv := map[string]any{
		"gen_ai.operation.name": "chat", "gen_ai.request.model": "q", "gen_ai.response.model": "qwen",
		"gen_ai.usage.input_tokens": int64(7), "gen_ai.usage.output_tokens": int64(5), "gen_ai.request.max_tokens": int64(64),
		"http.response.status_code": int64(200), "http.route": "/v1/chat/completions", "http.request.method": "POST",
		"fabric.project_id": "proj1", "fabric.request_id": w.Header().Get("X-Request-Id"), "fabric.stream": false,
	}
	for k, v := range wantSrv {
		if sa[k] != v {
			t.Errorf("server %s = %#v, want %#v", k, sa[k], v)
		}
	}
	if _, ok := sa["fabric.queue_ms"]; !ok || srv.Status != telemetry.StatusUnset {
		t.Errorf("server span queue/status: %v %v", sa, srv.Status)
	}
	ca := attrsOf(cli)
	if cli.Name != "chat Qwen/Qwen2.5-7B" || ca["server.address"] != "127.0.0.1" || ca["server.port"] == nil || ca["fabric.attempt"] != int64(1) ||
		ca["http.response.status_code"] != int64(200) || ca["gen_ai.request.model"] != "Qwen/Qwen2.5-7B" {
		t.Errorf("client span %s %v", cli.Name, ca)
	}
	if cli.End.Before(cli.Start) || srv.End.Before(cli.End) {
		t.Error("span timing")
	}

	// Streaming request: TTFT histogram and a client span ended at body close.
	w = post(h, "/v1/chat/completions", `{"model":"qwen","stream":true,"messages":[{"role":"user","content":"hi"}]}`, nil)
	if w.Code != 200 {
		t.Fatalf("stream status %d", w.Code)
	}
	// Unknown model names must not become label values.
	if w := post(h, "/v1/chat/completions", `{"model":"attacker-123","messages":[]}`, nil); w.Code != 404 {
		t.Fatalf("unknown model status %d", w.Code)
	}
	_ = tr.ForceFlush(context.Background())
	assertNoSecrets(t, exp.take())

	fams := scrape(t, g)
	chat := map[string]string{"model": "qwen", "endpoint": "chat", "status": "2xx"}
	if v := value(t, fams, "fabric_requests_total", "fabric_requests_total", map[string]string{"model": "qwen", "endpoint": "chat", "project": "proj1", "status": "2xx"}); v != 2 {
		t.Errorf("requests = %v", v)
	}
	if v := value(t, fams, "fabric_request_duration_seconds", "fabric_request_duration_seconds_count", chat); v != 2 {
		t.Errorf("duration count = %v", v)
	}
	if v := value(t, fams, "fabric_request_duration_seconds", "fabric_request_duration_seconds_bucket", map[string]string{"model": "qwen", "le": "+Inf"}); v != 2 {
		t.Errorf("+Inf bucket = %v", v)
	}
	if v := value(t, fams, "fabric_ttft_seconds", "fabric_ttft_seconds_count", map[string]string{"model": "qwen"}); v != 1 {
		t.Errorf("ttft count = %v", v)
	}
	if v := value(t, fams, "fabric_queue_seconds", "fabric_queue_seconds_count", map[string]string{"model": "qwen", "endpoint": "chat"}); v != 2 {
		t.Errorf("queue count = %v", v)
	}
	if v := value(t, fams, "fabric_tokens_total", "fabric_tokens_total", map[string]string{"model": "qwen", "type": "completion"}); v != 8 {
		t.Errorf("completion tokens = %v", v)
	}
	if v := value(t, fams, "fabric_errors_total", "fabric_errors_total", map[string]string{"model": unknownModel, "code": "model_not_found"}); v != 1 {
		t.Errorf("model_not_found errors = %v", v)
	}
	host := strings.TrimPrefix(up.URL, "http://")
	if v := value(t, fams, "fabric_upstream_attempts_total", "fabric_upstream_attempts_total", map[string]string{"upstream": host}); v != 2 {
		t.Errorf("upstream attempts = %v", v)
	}
	if v := value(t, fams, "fabric_upstream_request_duration_seconds", "fabric_upstream_request_duration_seconds_count", map[string]string{"upstream": host, "status": "2xx"}); v != 2 {
		t.Errorf("upstream duration count = %v", v)
	}
	if v := value(t, fams, "fabric_upstream_up", "fabric_upstream_up", map[string]string{"model": "qwen", "upstream": host}); v != 1 {
		t.Errorf("upstream up = %v", v)
	}
	value(t, fams, "fabric_inflight_requests", "fabric_inflight_requests", map[string]string{"model": "qwen"})
	value(t, fams, "fabric_model_queue_depth", "fabric_model_queue_depth", map[string]string{"model": "qwen"})
	if v := value(t, fams, "fabric_build_info", "fabric_build_info", map[string]string{"version": "1.2.3"}); v != 1 {
		t.Error("build info")
	}
	for _, f := range []string{"fabric_trace_spans_dropped_total", "fabric_trace_spans_exported_total", "go_goroutines", "go_gc_duration_seconds", "process_start_time_seconds", "fabric_license_valid"} {
		if fams[f] == nil {
			t.Errorf("missing %s", f)
		}
	}
	for _, s := range fams["fabric_requests_total"].Samples {
		if strings.Contains(s.Labels["model"], "attacker") {
			t.Fatal("client-supplied model name became a label")
		}
	}
	_ = tr.Shutdown(context.Background())
}

func TestGatewayUpstreamFailureObserved(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "overloaded: "+promptText, http.StatusServiceUnavailable)
	}))
	defer up.Close()
	exp := &memExporter{}
	tr := telemetry.NewTracer(telemetry.AlwaysOn(), exp, telemetry.BatchOptions{Interval: time.Hour})
	g, h := obsGateway(t, up.URL, tr)
	w := post(h, "/v1/chat/completions", fmt.Sprintf(`{"model":"qwen","messages":[{"role":"user","content":%q}]}`, promptText), nil)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status %d", w.Code)
	}
	_ = tr.Shutdown(context.Background())
	spans := exp.take()
	assertNoSecrets(t, spans)
	var srv, cli *telemetry.SpanData
	for _, s := range spans {
		switch s.Kind {
		case telemetry.KindServer:
			srv = s
		case telemetry.KindClient:
			cli = s
		}
	}
	if srv == nil || cli == nil {
		t.Fatalf("spans %+v", spans)
	}
	if srv.Status != telemetry.StatusError || srv.StatusMessage != "upstream_unavailable" || attrsOf(srv)["error.type"] != "upstream_unavailable" {
		t.Errorf("server status %v %q %v", srv.Status, srv.StatusMessage, attrsOf(srv))
	}
	if srv.Parent.IsValid() {
		t.Error("no incoming traceparent: server span must be a root")
	}
	if cli.Status != telemetry.StatusError || attrsOf(cli)["http.response.status_code"] != int64(503) {
		t.Errorf("client span %v %v", cli.Status, attrsOf(cli))
	}
	fams := scrape(t, g)
	host := strings.TrimPrefix(up.URL, "http://")
	if v := value(t, fams, "fabric_upstream_failures_total", "fabric_upstream_failures_total", map[string]string{"upstream": host, "reason": "http_5xx"}); v != 1 {
		t.Errorf("failures = %v", v)
	}
	if v := value(t, fams, "fabric_errors_total", "fabric_errors_total", map[string]string{"model": "qwen", "code": "upstream_unavailable"}); v != 1 {
		t.Errorf("errors = %v", v)
	}
	if v := value(t, fams, "fabric_requests_total", "fabric_requests_total", map[string]string{"model": "qwen", "status": "5xx"}); v != 1 {
		t.Errorf("requests 5xx = %v", v)
	}
}

func TestTracingDisabledIsInert(t *testing.T) {
	var gotTP string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTP = r.Header.Get("traceparent")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer up.Close()
	g, h := obsGateway(t, up.URL, nil)
	w := post(h, "/v1/embeddings", `{"model":"qwen","input":"x"}`, map[string]string{"traceparent": "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"})
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	if gotTP != "" {
		t.Fatal("tracing off must not inject traceparent")
	}
	fams := scrape(t, g)
	if fams["fabric_trace_spans_dropped_total"] != nil {
		t.Fatal("trace metrics without a tracer")
	}
	if v := value(t, fams, "fabric_requests_total", "fabric_requests_total", map[string]string{"endpoint": "embeddings"}); v != 1 {
		t.Fatalf("embeddings requests = %v", v)
	}
}

func TestErrorCodeClassification(t *testing.T) {
	s := func(v string) *string { return &v }
	cases := []struct {
		l    store.RequestLog
		want string
	}{
		{store.RequestLog{StatusCode: 200}, ""},
		{store.RequestLog{StatusCode: 429, Error: s("rate_limit_rpm: requests per minute limit reached")}, "rate_limit_rpm"},
		{store.RequestLog{StatusCode: 429, Error: s("budget_exceeded: key daily token budget exhausted")}, "budget_exceeded"},
		{store.RequestLog{StatusCode: 400, Error: s("content_blocked: request contains blocked words: x")}, "content_blocked"},
		{store.RequestLog{StatusCode: 400, Upstream: "h:1", Error: s(`{"error":"bad ` + promptText + `"}`)}, "upstream_http_4xx"},
		{store.RequestLog{StatusCode: 200, Upstream: "h:1", Error: s("stream interrupted: EOF")}, "stream_interrupted"},
		{store.RequestLog{StatusCode: 200, Upstream: "h:1", Error: s("client disconnected")}, "client_disconnected"},
		{store.RequestLog{StatusCode: 500, Error: s("Weird Text: x")}, "other"},
	}
	for _, c := range cases {
		if got := errorCode(&c.l); got != c.want {
			t.Errorf("%+v -> %q, want %q", c.l, got, c.want)
		}
	}
	if endpointLabel(endpoints[0]) != "chat" || endpointLabel(endpoints[1]) != "completions" || endpointLabel(endpoints[5]) != "messages" {
		t.Fatal("endpoint labels")
	}
}

func TestNodeMetrics(t *testing.T) {
	g := &Gateway{Nodes: func(context.Context) ([]*store.Node, error) {
		return []*store.Node{
			{Name: "gpu-01", Online: true, Info: store.NodeInfo{Load1: 2.5, MemTotalMiB: 1024, MemAvailMiB: 512,
				GPUs: []store.GPU{{Index: 1, Name: "L40S", Utilization: 75, MemoryUsed: 2048, MemoryTotal: 46068, Temperature: 61, PowerDraw: 210}}}},
			{Name: "gpu-02", Info: store.NodeInfo{GPUs: []store.GPU{{Index: 0, Utilization: 99}}}}, // offline: last report not exported
			{Name: "k8s", Online: true, Info: store.NodeInfo{Cluster: &store.ClusterInfo{}}},
		}, nil
	}}
	var pw promtext.Writer
	g.writeNodeMetrics(&pw)
	fams, err := promtext.Parse(pw.String())
	if err != nil {
		t.Fatalf("%v\n%s", err, pw.String())
	}
	gpu := map[string]string{"node": "gpu-01", "gpu": "1", "name": "L40S"}
	for _, c := range []struct {
		fam    string
		labels map[string]string
		want   float64
	}{
		{"fabric_node_up", map[string]string{"node": "gpu-01"}, 1},
		{"fabric_node_up", map[string]string{"node": "gpu-02"}, 0},
		{"fabric_node_load1", map[string]string{"node": "gpu-01"}, 2.5},
		{"fabric_node_memory_available_bytes", map[string]string{"node": "gpu-01"}, 512 << 20},
		{"fabric_gpu_utilization_ratio", gpu, 0.75},
		{"fabric_gpu_memory_used_bytes", gpu, 2048 << 20},
		{"fabric_gpu_temperature_celsius", gpu, 61},
		{"fabric_gpu_power_watts", gpu, 210},
	} {
		if v := value(t, fams, c.fam, c.fam, c.labels); v != c.want {
			t.Errorf("%s%v = %v, want %v", c.fam, c.labels, v, c.want)
		}
	}
	if n := len(fams["fabric_gpu_utilization_ratio"].Samples); n != 1 {
		t.Errorf("%d GPU samples, want 1 (offline node skipped)", n)
	}
	if n := len(fams["fabric_node_up"].Samples); n != 2 {
		t.Errorf("%d node samples, want 2 (cluster skipped)", n)
	}
}
