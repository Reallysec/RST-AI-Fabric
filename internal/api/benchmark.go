// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/bench"
	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// benchState holds the running benchmark. There is at most one: two would
// distort each other, and the gateway sends all the load itself.
type benchState struct {
	mu      sync.Mutex
	current *store.Benchmark
	cancel  context.CancelCauseFunc
}

var errBenchStopped = errors.New("stopped")

func (s *Server) listBenchmarks(w http.ResponseWriter, r *http.Request) {
	items, err := s.Store.ListBenchmarks(r.Context(), r.PathValue("id"))
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// benchConfigProblem checks c and puts it in order: the default mode, the
// rates ascending without repeats.
func benchConfigProblem(c *bench.Config) string {
	switch c.Mode {
	case "":
		c.Mode = bench.ModeConcurrency
	case bench.ModeConcurrency, bench.ModeRate:
	default:
		return "压测模式只能是 concurrency 或 rate"
	}
	if c.Mode == bench.ModeRate {
		slices.Sort(c.Rates)
		c.Rates = slices.Compact(c.Rates)
		if len(c.Rates) < 1 || len(c.Rates) > 16 {
			return "请求速率需填 1–16 级"
		}
		if c.Rates[0] < 0.1 || c.Rates[len(c.Rates)-1] > 1000 {
			return "每级请求速率需在 0.1–1000 req/s 之间"
		}
	} else {
		c.Rates = nil
	}
	switch {
	case c.InputTokens < 1 || c.InputTokens > 200_000:
		return "输入长度需在 1–200000 Token 之间"
	case c.OutputTokens < 2 || c.OutputTokens > 8192:
		return "输出长度需在 2–8192 Token 之间"
	case c.MaxConcurrency < 1 || c.MaxConcurrency > 512:
		return "最大并发需在 1–512 之间"
	case c.Seconds < 5 || c.Seconds > 300:
		return "每级时长需在 5–300 秒之间"
	case c.MaxTTFTMS < 1 || c.MaxTTFTMS > 600_000 || c.MinSpeed < 0 || c.MinSpeed > 10_000:
		return "延迟目标超出范围"
	}
	return ""
}

func (s *Server) startBenchmark(w http.ResponseWriter, r *http.Request) {
	in := bench.Config{InputTokens: 512, OutputTokens: 256, MaxConcurrency: 64, Seconds: 20, MaxTTFTMS: 2000, MinSpeed: 10}
	if !decode(w, r, &in) {
		return
	}
	if msg := benchConfigProblem(&in); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	m, err := s.Store.GetModel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	ups := gateway.BenchmarkUpstreams(m)
	if len(ups) == 0 {
		writeError(w, http.StatusBadRequest, "no_upstream", "没有可压测的上游：只支持正在提供服务、使用 OpenAI 兼容接口的上游")
		return
	}
	in.DatasetName, in.DatasetPrompts, in.Prompts = "", 0, nil
	if in.DatasetID != "" {
		name, prompts, err := s.Store.BenchmarkDatasetPrompts(r.Context(), in.DatasetID)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "dataset_not_found", "数据集不存在，请重新上传")
			return
		}
		if err != nil {
			internalError(w, err)
			return
		}
		in.DatasetName, in.DatasetPrompts, in.Prompts = name, len(prompts), prompts
	}
	b := &store.Benchmark{ID: newID("bench_"), ModelID: m.ID, Config: in, Upstreams: len(ups), Levels: []bench.Level{}}
	if u := currentUser(r); u != nil {
		b.StartedBy = u.Username
	}

	s.bench.mu.Lock()
	defer s.bench.mu.Unlock()
	if s.bench.current != nil {
		writeError(w, http.StatusConflict, "benchmark_running", "已有压测正在进行，请等它结束或先停止")
		return
	}
	if err := s.Store.CreateBenchmark(r.Context(), b); err != nil {
		internalError(w, err)
		return
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	s.bench.current, s.bench.cancel = b, cancel
	started := *b
	go s.runBenchmark(ctx, b, s.Gateway.BenchmarkSender(ups))
	s.audit(r, "model.benchmark", "model", m.ID, in)
	writeJSON(w, http.StatusCreated, map[string]any{"benchmark": started})
}

func (s *Server) runBenchmark(ctx context.Context, b *store.Benchmark, send bench.Sender) {
	save := func() {
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.Store.SaveBenchmark(sctx, b); err != nil {
			slog.Error("save benchmark", "id", b.ID, "err", err)
		}
	}
	progress := func(l []bench.Level) {
		b.Levels = l
		save()
	}
	var levels []bench.Level
	var err error
	if b.Config.Mode == bench.ModeRate {
		levels, b.BestRate, err = bench.RunRate(ctx, send, b.Config, progress)
	} else {
		levels, b.Best, err = bench.Run(ctx, send, b.Config, progress)
	}
	b.Status = "done"
	if levels != nil {
		b.Levels = levels
	}
	switch {
	case errors.Is(err, errBenchStopped):
		b.Status = "stopped"
	case err != nil:
		b.Status, b.Error = "failed", err.Error()
	}
	save()
	s.bench.mu.Lock()
	s.bench.cancel(nil)
	s.bench.current, s.bench.cancel = nil, nil
	s.bench.mu.Unlock()
}

func (s *Server) stopBenchmark(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.bench.mu.Lock()
	running := s.bench.current != nil && s.bench.current.ID == id
	if running {
		s.bench.cancel(errBenchStopped)
	}
	s.bench.mu.Unlock()
	if !running {
		writeError(w, http.StatusConflict, "not_running", "该压测已经结束")
		return
	}
	s.audit(r, "model.benchmark_stop", "benchmark", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

// maxDatasetBytes limits an uploaded ShareGPT file.
const maxDatasetBytes = 20 << 20

// uploadBenchmarkDataset takes a ShareGPT file as the JSON body (name in the
// query) and keeps its first questions as prompts for benchmarks.
func (s *Server) uploadBenchmarkDataset(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "bad_content_type", "Content-Type 必须为 application/json")
		return
	}
	prompts, err := bench.ParseShareGPT(http.MaxBytesReader(w, r.Body, maxDatasetBytes))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "dataset_too_large", "文件超过 20 MB，请截取一部分再上传")
		return
	case errors.Is(err, bench.ErrNotShareGPT):
		writeError(w, http.StatusBadRequest, "invalid_dataset", "不是 ShareGPT 格式的 JSON：需要一个数组，每项含 conversations 列表（from、value）")
		return
	case errors.Is(err, bench.ErrNoPrompts):
		writeError(w, http.StatusBadRequest, "invalid_dataset", "文件中没有可用的提问：conversations 里需要 from 为 human 或 user 的内容")
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, "bad_request", "读取文件失败")
		return
	}
	if !stillSignedIn(w, r) {
		return
	}
	d := &store.BenchmarkDataset{ID: newID("bds_"), Name: strings.TrimSpace(r.URL.Query().Get("name"))}
	if d.Name == "" {
		d.Name = "ShareGPT"
	}
	by := ""
	if u := currentUser(r); u != nil {
		by = u.Username
	}
	if err := s.Store.CreateBenchmarkDataset(r.Context(), d, prompts, by); err != nil {
		internalError(w, err)
		return
	}
	s.audit(r, "benchmark.dataset_upload", "benchmark_dataset", d.ID, map[string]any{"name": d.Name, "prompts": d.Prompts})
	writeJSON(w, http.StatusCreated, map[string]any{"dataset": d})
}
