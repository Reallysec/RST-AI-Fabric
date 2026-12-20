// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestBenchmarkDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	s.Catalog = gateway.NewCatalog(st)
	s.Gateway = gateway.New(s.Catalog, gateway.NewRecorder(st), st, time.Second, nil)
	clean := func() { _, _ = st.DB.Exec(ctx, `DELETE FROM models WHERE id LIKE 'mdl_bench%'`) }
	clean()
	t.Cleanup(clean)
	var auth, model, prompt string
	var mu sync.Mutex
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		auth = r.Header.Get("Authorization")
		if strings.Contains(string(b), `"model":"served"`) {
			model = "served"
		}
		prompt = string(b)
		mu.Unlock()
		for range 5 {
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(5 * time.Millisecond)
		}
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5}}\n\ndata: [DONE]\n\n")
	}))
	defer engine.Close()
	if err := st.CreateModel(ctx, &store.Model{ID: "mdl_bench", Name: "bench", Enabled: true, Aliases: []string{}, MaxConcurrency: 1, Upstreams: []store.Upstream{
		{ID: "ups_bench", URL: engine.URL + "/v1", UpstreamModel: "served", APIKey: "sk-up", Weight: 1, Enabled: true},
		{ID: "ups_bench_cloud", URL: engine.URL, UpstreamModel: "claude", Provider: "anthropic", Weight: 1, Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	call := func(h http.HandlerFunc, want int, id, body string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	last := func(status string) *store.Benchmark {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); { // a run takes 10 seconds
			l, err := st.ListBenchmarks(ctx, "mdl_bench")
			if err != nil {
				t.Fatal(err)
			}
			if len(l) > 0 && l[0].Status == status {
				return l[0]
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("no benchmark became %s", status)
		return nil
	}
	call(s.startBenchmark, 404, "mdl_bench_none", `{}`)
	call(s.startBenchmark, 400, "mdl_bench", `{"max_concurrency":1000}`)

	call(s.startBenchmark, 201, "mdl_bench", `{"input_tokens":10,"output_tokens":5,"max_concurrency":2,"seconds":5,"min_speed":1}`)
	call(s.startBenchmark, 409, "mdl_bench", `{}`)
	b := last("done")
	// The model's own limit of 1 does not apply, and the cloud upstream is left out.
	if b.Best != 2 || len(b.Levels) != 2 || b.Upstreams != 1 || b.FinishedAt == nil || b.Error != "" {
		t.Fatalf("result %+v", b)
	}
	if auth != "Bearer sk-up" || model != "served" {
		t.Fatalf("upstream got auth %q, model %q", auth, model)
	}
	var logs int
	if err := st.DB.QueryRow(ctx, `SELECT count(*) FROM request_logs WHERE model = 'bench'`).Scan(&logs); err != nil || logs != 0 {
		t.Fatalf("%d calls logged, %v", logs, err)
	}

	// Rate mode with an uploaded ShareGPT dataset.
	call(s.uploadBenchmarkDataset, 400, "", `{"conversations":[]}`)
	call(s.uploadBenchmarkDataset, 400, "", `[{"conversations":[{"from":"gpt","value":"x"}]}]`)
	body := call(s.uploadBenchmarkDataset, 201, "", `[{"conversations":[{"from":"human","value":"hello dataset"},{"from":"gpt","value":"hi"}]}]`)
	var up struct{ Dataset store.BenchmarkDataset }
	if err := json.Unmarshal([]byte(body), &up); err != nil || up.Dataset.Prompts != 1 || up.Dataset.Name != "ShareGPT" {
		t.Fatalf("upload: %s, %v", body, err)
	}
	call(s.startBenchmark, 400, "mdl_bench", `{"mode":"rate","rates":[0.01]}`)
	call(s.startBenchmark, 400, "mdl_bench", `{"mode":"rate","rates":[]}`)
	call(s.startBenchmark, 400, "mdl_bench", `{"mode":"burst"}`)
	call(s.startBenchmark, 400, "mdl_bench", `{"dataset_id":"bds_none"}`)
	call(s.startBenchmark, 201, "mdl_bench", `{"mode":"rate","rates":[2,1,2],"output_tokens":5,"seconds":5,"min_speed":1,"dataset_id":"`+up.Dataset.ID+`","dataset_name":"forged"}`)
	b = last("done")
	c := b.Config
	if c.Mode != "rate" || len(c.Rates) != 2 || c.DatasetName != "ShareGPT" || c.DatasetPrompts != 1 || b.BestRate != 2 || b.Best != 0 ||
		len(b.Levels) != 2 || b.Levels[0].Rate != 1 || b.Levels[0].Requests < 1 || !strings.Contains(prompt, "hello dataset") {
		t.Fatalf("rate result %+v, prompt %q", b, prompt)
	}

	call(s.startBenchmark, 201, "mdl_bench", `{"input_tokens":10,"output_tokens":5,"seconds":60}`)
	id := last("running").ID
	call(s.stopBenchmark, 204, id, "")
	last("stopped")
	for range 100 { // the slot is freed just after the result is saved
		s.bench.mu.Lock()
		free := s.bench.current == nil
		s.bench.mu.Unlock()
		if free {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	call(s.stopBenchmark, 409, id, "")

	engine.Close()
	call(s.startBenchmark, 201, "mdl_bench", `{}`)
	if b := last("failed"); b.Error == "" {
		t.Fatal("no error recorded")
	}
	if _, err := st.DB.Exec(ctx, `UPDATE benchmarks SET status='running' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if err := st.InterruptBenchmarks(ctx); err != nil {
		t.Fatal(err)
	}
	if body := call(s.listBenchmarks, 200, "mdl_bench", ""); !strings.Contains(body, `"interrupted"`) || strings.Contains(body, `"running"`) {
		t.Fatalf("list: %s", body)
	}
}
