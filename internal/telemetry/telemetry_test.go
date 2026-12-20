// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTraceparentParse(t *testing.T) {
	const good = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	sc, ok := ParseTraceparent(good)
	if !ok || sc.TraceID.String() != "4bf92f3577b34da6a3ce929d0e0e4736" || sc.SpanID.String() != "00f067aa0ba902b7" || !sc.IsSampled() || !sc.Remote {
		t.Fatalf("parse good: %+v %v", sc, ok)
	}
	if sc.Traceparent() != good {
		t.Fatalf("format = %s", sc.Traceparent())
	}
	if sc, ok := ParseTraceparent("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00"); !ok || sc.IsSampled() {
		t.Fatal("unsampled flag")
	}
	// Future versions may append fields.
	if _, ok := ParseTraceparent("01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-extra"); !ok {
		t.Fatal("future version rejected")
	}
	bad := []string{
		"",
		"00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01",   // uppercase
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01",   // zero trace id
		"00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01",   // zero span id
		"ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",   // invalid version
		"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-x", // v00 with extra
		"00-4bf92f3577b34da6a3ce929d0e0e473-600f067aa0ba902b7-01",
		"00_4bf92f3577b34da6a3ce929d0e0e4736_00f067aa0ba902b7_01",
		"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-zz",
	}
	for _, b := range bad {
		if _, ok := ParseTraceparent(b); ok {
			t.Errorf("accepted %q", b)
		}
	}
}

func TestExtractInject(t *testing.T) {
	h := http.Header{}
	h.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	h.Add("tracestate", "vendor=a")
	h.Add("tracestate", "other=b")
	sc, ok := Extract(h)
	if !ok || sc.TraceState != "vendor=a,other=b" {
		t.Fatalf("extract %+v %v", sc, ok)
	}
	h.Add("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b8-01")
	if _, ok := Extract(h); ok {
		t.Fatal("two traceparent headers must be ignored")
	}
	out := http.Header{}
	Inject(out, sc)
	if out.Get("traceparent") != sc.Traceparent() || out.Get("tracestate") != "vendor=a,other=b" {
		t.Fatalf("inject %v", out)
	}
	Inject(out, SpanContext{}) // invalid: untouched
	if out.Get("traceparent") == "" {
		t.Fatal("invalid context cleared header")
	}
}

func TestSamplers(t *testing.T) {
	sampled := SpanContext{TraceID: newTraceID(), SpanID: newSpanID(), Flags: FlagSampled, Remote: true}
	unsampled := sampled
	unsampled.Flags = 0
	tid := newTraceID()
	if !AlwaysOn().ShouldSample(SpanContext{}, tid) || AlwaysOff().ShouldSample(sampled, tid) {
		t.Fatal("always_*")
	}
	pb := ParentBased(AlwaysOff())
	if !pb.ShouldSample(sampled, tid) || pb.ShouldSample(unsampled, tid) || pb.ShouldSample(SpanContext{}, tid) {
		t.Fatal("parentbased_always_off")
	}
	pbOn := ParentBased(AlwaysOn())
	if pbOn.ShouldSample(unsampled, tid) || !pbOn.ShouldSample(SpanContext{}, tid) {
		t.Fatal("parentbased_always_on must respect an unsampled parent")
	}
	r := TraceIDRatio(0.25)
	n := 0
	for i := 0; i < 20000; i++ {
		id := newTraceID()
		got := r.ShouldSample(SpanContext{}, id)
		if got != r.ShouldSample(SpanContext{}, id) {
			t.Fatal("ratio sampler not deterministic")
		}
		if got {
			n++
		}
	}
	if n < 4500 || n > 5500 {
		t.Fatalf("ratio 0.25 sampled %d/20000", n)
	}
	cases := map[[2]string]string{
		{"", ""}:                            "ParentBased{root:AlwaysOnSampler}",
		{"always_off", ""}:                  "AlwaysOffSampler",
		{"traceidratio", "0.5"}:             "TraceIdRatioBased{0.5}",
		{"parentbased_traceidratio", "0.1"}: "ParentBased{root:TraceIdRatioBased{0.1}}",
		{"parentbased_always_off", ""}:      "ParentBased{root:AlwaysOffSampler}",
		{"traceidratio", "1"}:               "AlwaysOnSampler",
		{"traceidratio", "abc"}:             "AlwaysOnSampler",
		{"jaeger_remote", ""}:               "ParentBased{root:AlwaysOnSampler}",
	}
	for in, want := range cases {
		s, _ := SamplerFromEnv(in[0], in[1])
		if s.Description() != want {
			t.Errorf("%v -> %s, want %s", in, s.Description(), want)
		}
	}
	if _, w := SamplerFromEnv("traceidratio", "2"); w == "" {
		t.Error("bad ratio should warn")
	}
}

func envMap(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigFromEnv(t *testing.T) {
	cfg, _, err := ConfigFromEnv(envMap(nil), "1.0")
	if err != nil || cfg.Enabled {
		t.Fatal("no endpoint must disable tracing")
	}
	cfg, warns, err := ConfigFromEnv(envMap(map[string]string{
		"OTEL_EXPORTER_OTLP_ENDPOINT":       "http://collector:4318/",
		"OTEL_EXPORTER_OTLP_HEADERS":        "Authorization=Bearer%20abc,x-tenant = t1 ,broken",
		"OTEL_EXPORTER_OTLP_TRACES_HEADERS": "x-tenant=t2",
		"OTEL_RESOURCE_ATTRIBUTES":          "deployment.environment=prod,service.name=ignored,team=a%2Cb",
		"OTEL_SERVICE_NAME":                 "fabric-gw",
		"OTEL_EXPORTER_OTLP_PROTOCOL":       "grpc",
		"OTEL_TRACES_SAMPLER":               "parentbased_traceidratio",
		"OTEL_TRACES_SAMPLER_ARG":           "0.2",
		"OTEL_EXPORTER_OTLP_TIMEOUT":        "2500",
	}), "1.0")
	if err != nil || !cfg.Enabled {
		t.Fatal(err)
	}
	if cfg.Endpoint != "http://collector:4318/v1/traces" {
		t.Fatalf("endpoint %s", cfg.Endpoint)
	}
	if cfg.Headers["Authorization"] != "Bearer abc" || cfg.Headers["X-Tenant"] != "t2" || len(cfg.Headers) != 2 {
		t.Fatalf("headers %v", cfg.Headers)
	}
	if cfg.Timeout != 2500*time.Millisecond || cfg.Sampler.Description() != "ParentBased{root:TraceIdRatioBased{0.2}}" {
		t.Fatalf("timeout %v sampler %s", cfg.Timeout, cfg.Sampler.Description())
	}
	res := map[string]any{}
	for _, a := range cfg.Resource {
		res[a.Key] = a.Value
	}
	if res["service.name"] != "fabric-gw" || res["deployment.environment"] != "prod" || res["team"] != "a,b" || res["service.version"] != "1.0" {
		t.Fatalf("resource %v", res)
	}
	joined := strings.Join(warns, "\n")
	if !strings.Contains(joined, "grpc") || !strings.Contains(joined, "malformed") {
		t.Fatalf("warnings %q", joined)
	}
	if strings.Contains(joined, "abc") {
		t.Fatal("warnings must not echo header values")
	}

	cfg, _, _ = ConfigFromEnv(envMap(map[string]string{
		"OTEL_EXPORTER_OTLP_ENDPOINT":        "http://ignored:4318",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "https://tempo.example/otlp/v1/traces",
	}), "")
	if cfg.Endpoint != "https://tempo.example/otlp/v1/traces" {
		t.Fatalf("signal endpoint %s", cfg.Endpoint)
	}
	for _, env := range []map[string]string{
		{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://c:4318", "OTEL_SDK_DISABLED": "TRUE"},
		{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://c:4318", "OTEL_TRACES_EXPORTER": "none"},
	} {
		if cfg, _, _ := ConfigFromEnv(envMap(env), ""); cfg.Enabled {
			t.Fatalf("%v should disable", env)
		}
	}
	if _, _, err := ConfigFromEnv(envMap(map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "collector:4317"}), ""); err == nil {
		t.Fatal("non-URL endpoint accepted")
	}
	if tr, _, err := NewFromEnv(envMap(nil), ""); tr != nil || err != nil {
		t.Fatal("disabled NewFromEnv must return nil tracer")
	}
}

// collector is a fake OTLP/HTTP receiver.
type collector struct {
	mu       sync.Mutex
	bodies   []map[string]any
	headers  []http.Header
	statuses []int // responses to return in order, then 200
	calls    atomic.Int32
}

func (c *collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := int(c.calls.Add(1)) - 1
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	c.mu.Lock()
	c.bodies = append(c.bodies, m)
	c.headers = append(c.headers, r.Header.Clone())
	status := 200
	if n < len(c.statuses) {
		status = c.statuses[n]
	}
	c.mu.Unlock()
	if status == 429 {
		w.Header().Set("Retry-After", "0")
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte("{}"))
}

func (c *collector) spans() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []map[string]any
	for _, b := range c.bodies {
		for _, rs := range b["resourceSpans"].([]any) {
			for _, ss := range rs.(map[string]any)["scopeSpans"].([]any) {
				for _, s := range ss.(map[string]any)["spans"].([]any) {
					out = append(out, s.(map[string]any))
				}
			}
		}
	}
	return out
}

func newTestExporter(url string) *OTLPExporter {
	return &OTLPExporter{URL: url, Headers: map[string]string{"Authorization": "Bearer tok"}, Version: "test",
		Resource: []Attr{String("service.name", "svc")}, Client: &http.Client{},
		BaseBackoff: time.Millisecond, MaxBackoff: 5 * time.Millisecond}
}

func TestOTLPJSONShape(t *testing.T) {
	col := &collector{}
	srv := httptest.NewServer(col)
	defer srv.Close()
	tr := NewTracer(AlwaysOn(), newTestExporter(srv.URL+"/v1/traces"), BatchOptions{Interval: time.Hour})
	parent, _ := ParseTraceparent("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	ctx, root := tr.Start(context.Background(), "POST /v1/chat/completions", KindServer,
		WithRemoteParent(parent), WithAttributes(String("gen_ai.operation.name", "chat")))
	root.SetAttributes(Int("gen_ai.usage.input_tokens", 12), Float("ratio", 0.5), Bool("fabric.stream", true))
	_, child := tr.Start(ctx, "POST", KindClient)
	child.SetStatus(StatusError, "upstream_unavailable")
	child.End()
	root.End()
	if err := tr.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if col.calls.Load() != 1 {
		t.Fatalf("calls = %d", col.calls.Load())
	}
	h := col.headers[0]
	if h.Get("Content-Type") != "application/json" || h.Get("Authorization") != "Bearer tok" {
		t.Fatalf("headers %v", h)
	}
	body := col.bodies[0]
	rs := body["resourceSpans"].([]any)[0].(map[string]any)
	attr := rs["resource"].(map[string]any)["attributes"].([]any)[0].(map[string]any)
	if attr["key"] != "service.name" || attr["value"].(map[string]any)["stringValue"] != "svc" {
		t.Fatalf("resource %v", rs["resource"])
	}
	scope := rs["scopeSpans"].([]any)[0].(map[string]any)["scope"].(map[string]any)
	if scope["name"] != scopeName {
		t.Fatalf("scope %v", scope)
	}
	spans := col.spans()
	if len(spans) != 2 {
		t.Fatalf("spans %d", len(spans))
	}
	byName := map[string]map[string]any{}
	for _, s := range spans {
		byName[s["name"].(string)] = s
	}
	srvSpan, cli := byName["POST /v1/chat/completions"], byName["POST"]
	if srvSpan["traceId"] != "4bf92f3577b34da6a3ce929d0e0e4736" || srvSpan["parentSpanId"] != "00f067aa0ba902b7" || srvSpan["kind"] != float64(2) {
		t.Fatalf("server span %v", srvSpan)
	}
	if len(srvSpan["spanId"].(string)) != 16 || cli["parentSpanId"] != srvSpan["spanId"] || cli["traceId"] != srvSpan["traceId"] || cli["kind"] != float64(3) {
		t.Fatalf("client span %v", cli)
	}
	st, ok1 := srvSpan["startTimeUnixNano"].(string)
	en, ok2 := srvSpan["endTimeUnixNano"].(string)
	if !ok1 || !ok2 || len(st) < 18 || en < st {
		t.Fatalf("times %v %v", srvSpan["startTimeUnixNano"], srvSpan["endTimeUnixNano"])
	}
	if cli["status"].(map[string]any)["code"] != float64(2) || cli["status"].(map[string]any)["message"] != "upstream_unavailable" {
		t.Fatalf("status %v", cli["status"])
	}
	vals := map[string]map[string]any{}
	for _, a := range srvSpan["attributes"].([]any) {
		a := a.(map[string]any)
		vals[a["key"].(string)] = a["value"].(map[string]any)
	}
	if vals["gen_ai.usage.input_tokens"]["intValue"] != "12" || vals["ratio"]["doubleValue"] != 0.5 ||
		vals["fabric.stream"]["boolValue"] != true || vals["gen_ai.operation.name"]["stringValue"] != "chat" {
		t.Fatalf("attributes %v", vals)
	}
}

func TestBatchSizeAndInterval(t *testing.T) {
	col := &collector{}
	srv := httptest.NewServer(col)
	defer srv.Close()
	tr := NewTracer(AlwaysOn(), newTestExporter(srv.URL), BatchOptions{BatchSize: 3, Interval: time.Hour})
	for i := 0; i < 3; i++ {
		_, s := tr.Start(context.Background(), "s", KindInternal)
		s.End()
	}
	waitFor(t, func() bool { return col.calls.Load() == 1 }) // full batch exports without waiting
	if n := len(col.spans()); n != 3 {
		t.Fatalf("batch spans %d", n)
	}
	_ = tr.Shutdown(context.Background())

	col2 := &collector{}
	srv2 := httptest.NewServer(col2)
	defer srv2.Close()
	tr2 := NewTracer(AlwaysOn(), newTestExporter(srv2.URL), BatchOptions{Interval: 20 * time.Millisecond})
	_, s := tr2.Start(context.Background(), "s", KindInternal)
	s.End()
	waitFor(t, func() bool { return col2.calls.Load() == 1 }) // periodic flush
	_ = tr2.Shutdown(context.Background())
	if st := tr2.Stats(); st.Exported != 1 || st.Dropped != 0 {
		t.Fatalf("stats %+v", st)
	}
}

// blockingExporter holds the worker inside Export until released.
type blockingExporter struct {
	entered chan struct{}
	release chan struct{}
	got     atomic.Int32
}

func (b *blockingExporter) Export(_ context.Context, s []*SpanData) error {
	select {
	case b.entered <- struct{}{}:
	default:
	}
	<-b.release
	b.got.Add(int32(len(s)))
	return nil
}

func TestDropOnOverflowAndShutdownFlush(t *testing.T) {
	be := &blockingExporter{entered: make(chan struct{}, 1), release: make(chan struct{})}
	tr := NewTracer(AlwaysOn(), be, BatchOptions{QueueSize: 2, BatchSize: 1, Interval: time.Hour})
	end := func() { _, s := tr.Start(context.Background(), "s", KindInternal); s.End() }
	end() // taken by the worker, which then blocks in Export
	<-be.entered
	end()
	end() // queue (2) full
	end()
	end()
	if st := tr.Stats(); st.Dropped != 2 || st.Queued != 2 {
		t.Fatalf("stats %+v", st)
	}
	close(be.release)
	if err := tr.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if be.got.Load() != 3 {
		t.Fatalf("exported %d, want 3 (1 in flight + 2 queued flushed on shutdown)", be.got.Load())
	}
	end() // after shutdown: dropped, no panic
	if tr.Stats().Dropped != 3 {
		t.Fatalf("post-shutdown drop not counted: %+v", tr.Stats())
	}
}

func TestRetryPolicy(t *testing.T) {
	col := &collector{statuses: []int{503, 429, 502}}
	srv := httptest.NewServer(col)
	defer srv.Close()
	exp := newTestExporter(srv.URL)
	if err := exp.Export(context.Background(), []*SpanData{{Name: "x"}}); err != nil {
		t.Fatalf("should succeed after retries: %v", err)
	}
	if col.calls.Load() != 4 {
		t.Fatalf("calls = %d, want 4", col.calls.Load())
	}

	bad := &collector{statuses: []int{400, 400}}
	srv2 := httptest.NewServer(bad)
	defer srv2.Close()
	if err := newTestExporter(srv2.URL).Export(context.Background(), []*SpanData{{Name: "x"}}); err == nil || bad.calls.Load() != 1 {
		t.Fatalf("400 must not be retried: err=%v calls=%d", err, bad.calls.Load())
	}

	down := &collector{statuses: []int{500, 500, 500, 500, 500, 500}}
	srv3 := httptest.NewServer(down)
	defer srv3.Close()
	e3 := newTestExporter(srv3.URL)
	e3.MaxAttempts = 3
	if err := e3.Export(context.Background(), []*SpanData{{Name: "x"}}); err == nil || down.calls.Load() != 3 {
		t.Fatalf("gives up after MaxAttempts: err=%v calls=%d", err, down.calls.Load())
	}

	// A failed export is counted, not retried forever by the tracer.
	tr := NewTracer(AlwaysOn(), e3, BatchOptions{Interval: time.Hour})
	_, s := tr.Start(context.Background(), "s", KindInternal)
	s.End()
	_ = tr.Shutdown(context.Background())
	if tr.Stats().Failed != 1 {
		t.Fatalf("failed = %+v", tr.Stats())
	}

	// Timeout per attempt.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(200 * time.Millisecond) }))
	defer slow.Close()
	e4 := newTestExporter(slow.URL)
	e4.Timeout, e4.MaxAttempts = 20*time.Millisecond, 2
	start := time.Now()
	if err := e4.Export(context.Background(), []*SpanData{{Name: "x"}}); err == nil || time.Since(start) > 150*time.Millisecond {
		t.Fatalf("timeout not applied: %v after %v", err, time.Since(start))
	}
}

func TestSamplingAndNilTracer(t *testing.T) {
	var nilT *Tracer
	ctx, s := nilT.Start(context.Background(), "x", KindServer)
	s.SetAttributes(String("a", "b"))
	s.SetStatus(StatusError, "x")
	s.End()
	if s != nil || SpanFromContext(ctx) != nil || nilT.Stats() != (Stats{}) || nilT.Shutdown(ctx) != nil {
		t.Fatal("nil tracer must be inert")
	}

	be := &blockingExporter{entered: make(chan struct{}, 1), release: make(chan struct{})}
	close(be.release)
	tr := NewTracer(ParentBased(AlwaysOn()), be, BatchOptions{Interval: time.Hour})
	unsampled, _ := ParseTraceparent("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00")
	ctx, root := tr.Start(context.Background(), "root", KindServer, WithRemoteParent(unsampled))
	if root.IsRecording() || root.Context().TraceID != unsampled.TraceID || root.Context().IsSampled() {
		t.Fatal("unsampled parent must yield a non-recording span in the same trace")
	}
	_, child := tr.Start(ctx, "child", KindClient)
	if child.IsRecording() || child.Context().TraceID != unsampled.TraceID {
		t.Fatal("child of unsampled span")
	}
	child.End()
	root.End()
	_ = tr.Shutdown(context.Background())
	if be.got.Load() != 0 {
		t.Fatal("unsampled spans exported")
	}
}

func TestLogHandlerAddsTraceID(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(LogHandler(slog.NewJSONHandler(&buf, nil)))
	tr := NewTracer(AlwaysOn(), &blockingExporter{entered: make(chan struct{}, 1), release: make(chan struct{})}, BatchOptions{})
	ctx, s := tr.Start(context.Background(), "x", KindServer)
	log.WarnContext(ctx, "upstream failed")
	log.Warn("no context")
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if !strings.Contains(lines[0], `"trace_id":"`+s.Context().TraceID.String()+`"`) || strings.Contains(lines[1], "trace_id") {
		t.Fatalf("log lines %q", lines)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
