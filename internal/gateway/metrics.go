// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"net/http"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/promtext"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Histogram buckets (seconds). LLM requests range from tens of milliseconds
// (embeddings, cached prefixes) to minutes (long generations).
var (
	durationBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30, 60, 120, 300}
	ttftBuckets     = []float64{0.025, 0.05, 0.1, 0.25, 0.5, 1, 2, 4, 8, 15, 30, 60}
	queueBuckets    = []float64{0.005, 0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}
)

// unknownModel labels requests whose model never resolved to a configured
// one, so arbitrary client-supplied names cannot create new series.
const unknownModel = "unknown"

// Metrics is a small Prometheus registry (no client library needed). Labels
// are bounded: models, endpoints, projects and upstreams come from the
// catalog; error codes are the gateway's own.
type Metrics struct {
	// Version is reported by fabric_build_info; set once at startup.
	Version string

	mu       sync.Mutex
	requests map[[4]string]float64 // model, endpoint, project, status class
	tokens   map[[2]string]float64 // model, type
	cost     map[string]float64    // model
	errors   map[[3]string]float64 // model, endpoint, code
	duration map[[3]string]*promtext.Histogram
	ttft     map[[2]string]*promtext.Histogram
	queue    map[[2]string]*promtext.Histogram

	upAttempts map[string]float64    // upstream host
	upFailures map[[2]string]float64 // upstream host, reason
	upDuration map[[2]string]*promtext.Histogram
}

func NewMetrics() *Metrics {
	return &Metrics{
		requests: map[[4]string]float64{}, tokens: map[[2]string]float64{}, cost: map[string]float64{},
		errors: map[[3]string]float64{}, duration: map[[3]string]*promtext.Histogram{},
		ttft: map[[2]string]*promtext.Histogram{}, queue: map[[2]string]*promtext.Histogram{},
		upAttempts: map[string]float64{}, upFailures: map[[2]string]float64{}, upDuration: map[[2]string]*promtext.Histogram{},
	}
}

func statusClass(code int) string {
	switch {
	case code == 429:
		return "429"
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	}
	return "2xx"
}

func observe[K comparable](m map[K]*promtext.Histogram, k K, bounds []float64, v float64) {
	h := m[k]
	if h == nil {
		h = promtext.NewHistogram(bounds)
		m[k] = h
	}
	h.Observe(v)
}

// observeRequest records a finished gateway request. model must already be
// a bounded label (see Gateway.metricModel); code is "" on success.
func (m *Metrics) observeRequest(l *store.RequestLog, model, endpoint, code string, dur time.Duration) {
	status := statusClass(l.StatusCode)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[[4]string{model, endpoint, l.ProjectID, status}]++
	if l.PromptTokens > 0 || l.CompletionTokens > 0 || l.Cost > 0 { // no empty series for rejected requests
		m.tokens[[2]string{model, "prompt"}] += float64(l.PromptTokens)
		m.tokens[[2]string{model, "completion"}] += float64(l.CompletionTokens)
		m.cost[model] += l.Cost
	}
	observe(m.duration, [3]string{model, endpoint, status}, durationBuckets, dur.Seconds())
	if l.TTFTMS != nil {
		observe(m.ttft, [2]string{model, endpoint}, ttftBuckets, float64(*l.TTFTMS)/1000)
	}
	if code != "" {
		m.errors[[3]string{model, endpoint, code}]++
	}
}

func (m *Metrics) observeQueue(model, endpoint string, d time.Duration) {
	m.mu.Lock()
	observe(m.queue, [2]string{model, endpoint}, queueBuckets, d.Seconds())
	m.mu.Unlock()
}

// observeUpstream records one upstream HTTP attempt. status is the status
// class or "error" for transport failures; reason is "" unless it failed.
func (m *Metrics) observeUpstream(host, status, reason string, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.upAttempts[host]++
	if reason != "" {
		m.upFailures[[2]string{host, reason}]++
	}
	observe(m.upDuration, [2]string{host, status}, durationBuckets, d.Seconds())
}

// MetricsHandler serves /metrics. Gauges for upstream health, in-flight and
// queue depth are read live from the gateway.
func (g *Gateway) MetricsHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var pw promtext.Writer
		g.writeMetrics(&pw)
		promtext.WriteGoRuntime(&pw)
		promtext.WriteProcess(&pw)
		w.Header().Set("Content-Type", promtext.ContentType)
		_, _ = w.Write([]byte(pw.String()))
	})
}

// NodeLister lists the GPU nodes (store.Store.ListNodes).
type NodeLister func(context.Context) ([]*store.Node, error)

// writeNodeMetrics writes what the agents last reported about their nodes and
// GPUs. GPU values are only written for online nodes: an offline node's last
// report would look like a GPU frozen at that load.
func (g *Gateway) writeNodeMetrics(pw *promtext.Writer) {
	if g.Nodes == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	nodes, err := g.Nodes(ctx)
	if err != nil {
		return
	}
	L := promtext.L
	type S = promtext.Sample
	const mib = 1 << 20
	var up, load, memTotal, memAvail, util, used, total, temp, power []S
	for _, n := range nodes {
		if n.Info.Cluster != nil {
			continue // a Kubernetes cluster, not a host
		}
		v := 0.0
		if n.Online {
			v = 1
		}
		nl := L("node", n.Name)
		up = append(up, S{Labels: nl, Value: v})
		if !n.Online {
			continue
		}
		load = append(load, S{Labels: nl, Value: n.Info.Load1})
		if n.Info.MemTotalMiB > 0 {
			memTotal = append(memTotal, S{Labels: nl, Value: n.Info.MemTotalMiB * mib})
			memAvail = append(memAvail, S{Labels: nl, Value: n.Info.MemAvailMiB * mib})
		}
		for _, gpu := range n.Info.GPUs {
			gl := L("node", n.Name, "gpu", strconv.Itoa(gpu.Index), "name", gpu.Name)
			util = append(util, S{Labels: gl, Value: gpu.Utilization / 100})
			used = append(used, S{Labels: gl, Value: gpu.MemoryUsed * mib})
			total = append(total, S{Labels: gl, Value: gpu.MemoryTotal * mib})
			temp = append(temp, S{Labels: gl, Value: gpu.Temperature})
			power = append(power, S{Labels: gl, Value: gpu.PowerDraw})
		}
	}
	pw.Gauge("fabric_node_up", "1 if the node's agent reported within the last 60 s.", up)
	pw.Gauge("fabric_node_load1", "Load average over 1 minute, as last reported by the agent.", load)
	pw.Gauge("fabric_node_memory_total_bytes", "Host memory.", memTotal)
	pw.Gauge("fabric_node_memory_available_bytes", "Available host memory.", memAvail)
	pw.Gauge("fabric_gpu_utilization_ratio", "GPU utilization (0-1), as last reported by the agent.", util)
	pw.Gauge("fabric_gpu_memory_used_bytes", "GPU memory in use.", used)
	pw.Gauge("fabric_gpu_memory_total_bytes", "GPU memory.", total)
	pw.Gauge("fabric_gpu_temperature_celsius", "GPU temperature.", temp)
	pw.Gauge("fabric_gpu_power_watts", "GPU power draw.", power)
}

func (g *Gateway) writeMetrics(pw *promtext.Writer) {
	L := promtext.L
	type S = promtext.Sample
	type H = promtext.HistogramSample
	m := g.Metrics
	version := m.Version
	if version == "" {
		version = "dev"
	}
	pw.Gauge("fabric_build_info", "Build information; the value is always 1.",
		[]S{{Labels: L("version", version, "goversion", runtime.Version()), Value: 1}})

	m.mu.Lock()
	var s []S
	for k, v := range m.requests {
		s = append(s, S{Labels: L("model", k[0], "endpoint", k[1], "project", k[2], "status", k[3]), Value: v})
	}
	pw.Counter("fabric_requests_total", "Gateway requests by model, endpoint, project and status class (2xx, 4xx, 429, 5xx).", s)
	s = nil
	for k, v := range m.tokens {
		s = append(s, S{Labels: L("model", k[0], "type", k[1]), Value: v})
	}
	pw.Counter("fabric_tokens_total", "Tokens by model and type (prompt, completion).", s)
	s = nil
	for k, v := range m.cost {
		s = append(s, S{Labels: L("model", k), Value: v})
	}
	pw.Counter("fabric_cost_total", "Billed cost (CNY) by model.", s)
	s = nil
	for k, v := range m.errors {
		s = append(s, S{Labels: L("model", k[0], "endpoint", k[1], "code", k[2]), Value: v})
	}
	pw.Counter("fabric_errors_total", "Failed requests by model, endpoint and error code (e.g. rate_limit_rpm, budget_exceeded, model_busy, upstream_unavailable, content_blocked).", s)

	pii := PIICounters()
	s = nil
	for _, dir := range []struct {
		name string
		by   map[string]int64
	}{{"input", pii.Input}, {"output", pii.Output}} {
		for kind, n := range dir.by {
			s = append(s, S{Labels: L("direction", dir.name, "kind", kind), Value: float64(n)})
		}
	}
	pw.Counter("fabric_pii_masked_total", "Personal data values masked, by direction (input, output) and kind (phone, id_card, bank_card, email).", s)
	pw.Counter("fabric_pii_blocked_total", "Requests rejected because they contained personal data (pii_blocked).", []S{{Value: float64(pii.Blocked)}})
	var hs []H
	for k, h := range m.duration {
		hs = append(hs, H{Labels: L("model", k[0], "endpoint", k[1], "status", k[2]), H: h})
	}
	pw.Histogram("fabric_request_duration_seconds", "End-to-end gateway request duration (streams: until the last chunk).", hs)
	hs = nil
	for k, h := range m.ttft {
		hs = append(hs, H{Labels: L("model", k[0], "endpoint", k[1]), H: h})
	}
	pw.Histogram("fabric_ttft_seconds", "Time to first streamed token, from request arrival.", hs)
	hs = nil
	for k, h := range m.queue {
		hs = append(hs, H{Labels: L("model", k[0], "endpoint", k[1]), H: h})
	}
	pw.Histogram("fabric_queue_seconds", "Time spent waiting for a model concurrency slot.", hs)
	hs = nil
	for k, h := range m.upDuration {
		hs = append(hs, H{Labels: L("upstream", k[0], "status", k[1]), H: h})
	}
	pw.Histogram("fabric_upstream_request_duration_seconds", "Duration of each upstream HTTP attempt until its body is consumed; status is the class or \"error\" for transport failures.", hs)
	s = nil
	for k, v := range m.upAttempts {
		s = append(s, S{Labels: L("upstream", k), Value: v})
	}
	pw.Counter("fabric_upstream_attempts_total", "Upstream HTTP attempts (including retries) by upstream host.", s)
	s = nil
	for k, v := range m.upFailures {
		s = append(s, S{Labels: L("upstream", k[0], "reason", k[1]), Value: v})
	}
	pw.Counter("fabric_upstream_failures_total", "Failed upstream attempts by upstream host and reason (transport, http_429, http_5xx).", s)
	m.mu.Unlock()

	models, _ := g.Catalog.Models(context.Background())
	now := time.Now()
	var up, inflight, running, waiting, kv []S
	var modelInflight, queued []S
	for _, md := range models {
		total := 0
		for _, u := range md.Upstreams {
			if !u.Live() {
				continue
			}
			lb := L("model", md.Name, "upstream", UpstreamHost(u.URL))
			h, n := g.Balancer.Status(u.ID, now)
			total += n
			v := 0.0
			if h {
				v = 1
			}
			up = append(up, S{Labels: lb, Value: v})
			inflight = append(inflight, S{Labels: lb, Value: float64(n)})
			if st, ok := g.Balancer.Stats(u.ID, now); ok {
				running = append(running, S{Labels: lb, Value: float64(st.Running)})
				waiting = append(waiting, S{Labels: lb, Value: float64(st.Waiting)})
				kv = append(kv, S{Labels: lb, Value: st.KVCache})
			}
		}
		modelInflight = append(modelInflight, S{Labels: L("model", md.Name), Value: float64(total)})
		queued = append(queued, S{Labels: L("model", md.Name), Value: float64(g.Scheduler.Queued(md.ID))})
	}
	pw.Gauge("fabric_upstream_up", "1 if the upstream is healthy (not ejected).", up)
	pw.Gauge("fabric_upstream_inflight", "In-flight gateway requests per upstream.", inflight)
	pw.Gauge("fabric_inflight_requests", "In-flight gateway requests per model (sum over its upstreams).", modelInflight)
	pw.Gauge("fabric_model_queue_depth", "Requests waiting for a model slot.", queued)
	pw.Gauge("fabric_engine_running", "vLLM running requests per upstream.", running)
	pw.Gauge("fabric_engine_waiting", "vLLM waiting requests per upstream.", waiting)
	pw.Gauge("fabric_engine_kv_cache_usage_ratio", "vLLM KV cache usage (0-1) per upstream.", kv)
	pw.Gauge("fabric_engine_kv_cache_usage", "Deprecated: use fabric_engine_kv_cache_usage_ratio (removed in the next release).", kv)
	g.Cache.writeMetrics(pw)
	g.writeNodeMetrics(pw)
	lic := 1.0
	if g.LicenseLapsed != nil && g.LicenseLapsed() {
		lic = 0
	}
	pw.Gauge("fabric_license_valid", "0 if the installed enterprise license expired or is no longer valid (calls are still served).", []S{{Value: lic}})

	if g.Tracer != nil {
		st := g.Tracer.Stats()
		pw.Counter("fabric_trace_spans_exported_total", "Spans accepted by the OTLP collector.", []S{{Value: float64(st.Exported)}})
		pw.Counter("fabric_trace_spans_dropped_total", "Spans dropped because the export queue was full or tracing was shutting down.", []S{{Value: float64(st.Dropped)}})
		pw.Counter("fabric_trace_spans_failed_total", "Spans lost because export to the collector failed after retries.", []S{{Value: float64(st.Failed)}})
		pw.Gauge("fabric_trace_queue_spans", "Spans waiting in the export queue.", []S{{Value: float64(st.Queued)}})
	}
}
