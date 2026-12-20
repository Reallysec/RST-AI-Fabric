// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestParseEngineMetrics(t *testing.T) {
	want := EngineStats{Running: 3, Waiting: 2, KVCache: 0.5}
	for name, body := range map[string]string{
		"sglang": `sglang:num_running_reqs{engine_type="unified",model_name="m"} 3.0
sglang:num_queue_reqs{engine_type="unified",model_name="m"} 2.0
sglang:token_usage{engine_type="unified",model_name="m"} 0.5
sglang:num_running_reqs{engine_type="unified",model_name="other"} 9.0`,
		// labelled with the model path, not the served name
		"trtllm": `trtllm_num_requests_running{engine_type="pytorch",model_name="/models/m"} 3.0
trtllm_num_requests_waiting{engine_type="pytorch",model_name="/models/m"} 2.0
trtllm_kv_cache_utilization{engine_type="pytorch",model_name="/models/m"} 0.5`,
	} {
		if st, ok := parseEngineMetrics(body, "m"); !ok || st != want {
			t.Errorf("%s: %+v %v", name, st, ok)
		}
	}
}

func TestAdapterUsesBaseModelMetrics(t *testing.T) {
	body := "vllm:num_requests_running{engine=\"0\",model_name=\"base\"} 3.0\nvllm:num_requests_waiting{engine=\"0\",model_name=\"base\"} 1.0"
	if st, ok := parseEngineMetrics(body, "adapter"); !ok || st.Running != 3 || st.Waiting != 1 {
		t.Fatalf("%+v %v", st, ok)
	}
}

// TensorRT-LLM answers /metrics with JSON and serves Prometheus elsewhere.
func TestScrapeFallsBackToPrometheusPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/metrics":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]"))
		case "/prometheus/metrics":
			_, _ = w.Write([]byte("trtllm_num_requests_running 4\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b := NewBalancer()
	b.scrapeOne(context.Background(), srv.Client(), store.Upstream{ID: "u", URL: srv.URL + "/v1"})
	if st, ok := b.Stats("u", time.Now()); !ok || st.Running != 4 {
		t.Fatalf("stats = %+v %v", st, ok)
	}
}
