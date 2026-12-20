// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bufio"
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	scrapeEvery = 3 * time.Second
	statsTTL    = 10 * time.Second
)

// EngineStats is the live scheduler state of one upstream's engine.
type EngineStats struct {
	Running int       `json:"running"`
	Waiting int       `json:"waiting"`
	KVCache float64   `json:"kv_cache_usage"` // 0..1
	At      time.Time `json:"-"`
}

// metricsURL turns "http://h:8000/v1" into "http://h:8000/metrics".
func metricsURL(u string) string {
	u = strings.TrimRight(u, "/")
	return strings.TrimSuffix(u, "/v1") + "/metrics"
}

// prometheusURL is where TensorRT-LLM serves Prometheus metrics; its /metrics
// answers with JSON.
func prometheusURL(u string) string {
	return strings.TrimSuffix(metricsURL(u), "/metrics") + "/prometheus/metrics"
}

// parseEngineMetrics sums the scheduler gauges of vLLM, SGLang or
// TensorRT-LLM for servedModel (or all models when the series carry no
// model_name label). vLLM labels the requests of LoRA adapters with the base
// model, so when no series has servedModel's name, all of them count.
func parseEngineMetrics(body string, servedModel string) (EngineStats, bool) {
	if st, ok := sumEngineMetrics(body, servedModel); ok || servedModel == "" {
		return st, ok
	}
	return sumEngineMetrics(body, "")
}

func sumEngineMetrics(body string, servedModel string) (EngineStats, bool) {
	var st EngineStats
	found := false
	kvN := 0
	sc := bufio.NewScanner(strings.NewReader(body))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		trt := strings.HasPrefix(line, "trtllm_")
		if !trt && !strings.HasPrefix(line, "vllm:") && !strings.HasPrefix(line, "sglang:") {
			continue
		}
		name, labels, value, ok := splitSample(line)
		if !ok {
			continue
		}
		// TensorRT-LLM serves one model and labels it by path, not by served name.
		if m := labelValue(labels, "model_name"); !trt && m != "" && servedModel != "" && m != servedModel {
			continue
		}
		switch name {
		case "vllm:num_requests_running", "sglang:num_running_reqs", "trtllm_num_requests_running":
			st.Running += int(value)
			found = true
		case "vllm:num_requests_waiting", "sglang:num_queue_reqs", "trtllm_num_requests_waiting":
			st.Waiting += int(value)
			found = true
		case "vllm:kv_cache_usage_perc", "vllm:gpu_cache_usage_perc", "sglang:token_usage", "trtllm_kv_cache_utilization":
			st.KVCache += value
			kvN++
			found = true
		}
	}
	if kvN > 1 {
		st.KVCache /= float64(kvN)
	}
	return st, found
}

func splitSample(line string) (name, labels string, value float64, ok bool) {
	sp := strings.LastIndexByte(line, ' ')
	if sp < 0 {
		return
	}
	v, err := strconv.ParseFloat(line[sp+1:], 64)
	if err != nil {
		return
	}
	head := line[:sp]
	if i := strings.IndexByte(head, '{'); i >= 0 {
		return head[:i], head[i:], v, true
	}
	return head, "", v, true
}

func labelValue(labels, key string) string {
	i := strings.Index(labels, key+`="`)
	if i < 0 {
		return ""
	}
	rest := labels[i+len(key)+2:]
	if j := strings.IndexByte(rest, '"'); j >= 0 {
		return rest[:j]
	}
	return ""
}

// Scrape polls every enabled upstream's /metrics and feeds the balancer.
func (b *Balancer) Scrape(ctx context.Context, c *Catalog, hc *http.Client) {
	t := time.NewTicker(scrapeEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		models, err := c.Models(ctx)
		if err != nil {
			continue
		}
		for _, m := range models {
			for _, u := range m.Upstreams {
				if u.Live() && !adapter.IsCloud(u.Provider) { // /metrics only exists on self-hosted engines
					go b.scrapeOne(ctx, hc, u)
				}
			}
		}
	}
}

func (b *Balancer) scrapeOne(ctx context.Context, hc *http.Client, u store.Upstream) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	body, isJSON := fetchMetrics(ctx, hc, u, metricsURL(u.URL))
	if isJSON {
		body, _ = fetchMetrics(ctx, hc, u, prometheusURL(u.URL))
	}
	if st, ok := parseEngineMetrics(body, u.UpstreamModel); ok {
		st.At = time.Now()
		b.SetStats(u.ID, st)
	}
}

// fetchMetrics returns the body of a 200 answer, "" otherwise.
func fetchMetrics(ctx context.Context, hc *http.Client, u store.Upstream, url string) (body string, isJSON bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return
	}
	if u.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+u.APIKey)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	var sb strings.Builder
	buf := make([]byte, 32<<10)
	for sb.Len() < 4<<20 {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return sb.String(), strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json")
}

func (b *Balancer) SetStats(id string, st EngineStats) {
	b.mu.Lock()
	b.st(id).stats = st
	b.mu.Unlock()
}

// Stats returns fresh engine stats for an upstream, if any.
func (b *Balancer) Stats(id string, now time.Time) (EngineStats, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.st(id).stats
	return st, !st.At.IsZero() && now.Sub(st.At) < statsTTL
}

// load scores an upstream: lower is better. Without fresh engine stats it is
// the gateway's own in-flight count; with them it also accounts for traffic
// from other clients, queued requests and KV-cache pressure.
func (s *upstreamState) load(now time.Time) float64 {
	l := float64(s.inflight)
	if st := s.stats; !st.At.IsZero() && now.Sub(st.At) < statsTTL {
		l = max(l, float64(st.Running)) + 2*float64(st.Waiting)
		if st.KVCache > 0.8 {
			l += (st.KVCache - 0.8) * 20 // up to +4 when the cache is full
		}
	}
	return l
}
