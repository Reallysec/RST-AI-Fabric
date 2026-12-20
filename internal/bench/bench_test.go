// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// engine is a fake server whose first token gets slower once more than
// capacity requests run.
type engine struct {
	capacity  int
	rejectEOS bool
	status    atomic.Int32
	running   atomic.Int32
	peak      atomic.Int32
}

func (e *engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	if e.rejectEOS && in["ignore_eos"] != nil {
		http.Error(w, "unknown field ignore_eos", http.StatusBadRequest)
		return
	}
	if s := e.status.Load(); s != 0 {
		http.Error(w, "broken", int(s))
		return
	}
	n := e.running.Add(1)
	defer e.running.Add(-1)
	for p := e.peak.Load(); n > p && !e.peak.CompareAndSwap(p, n); p = e.peak.Load() {
	}
	wait := 5 * time.Millisecond
	if int(n) > e.capacity {
		wait = 150 * time.Millisecond
	}
	time.Sleep(wait)
	words := len(strings.Fields(in["messages"].([]any)[0].(map[string]any)["content"].(string)))
	out := int(in["max_tokens"].(float64))
	for range out {
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"x"}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(time.Millisecond)
	}
	fmt.Fprintf(w, `data: {"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`+"\n\ndata: [DONE]\n\n", words*2, out)
}

func (e *engine) sender(t *testing.T) Sender {
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	return func(ctx context.Context, body map[string]any) (*http.Response, func(), error) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader(string(b)))
		resp, err := srv.Client().Do(req)
		return resp, func() {}, err
	}
}

var cfg = Config{InputTokens: 100, OutputTokens: 10, MaxConcurrency: 32, Seconds: 1, MaxTTFTMS: 100, MinSpeed: 1}

func TestRunFindsCapacity(t *testing.T) {
	e := &engine{capacity: 6, rejectEOS: true}
	reports := 0
	levels, best, err := Run(context.Background(), e.sender(t), cfg, func(l []Level) { reports++ })
	if err != nil {
		t.Fatal(err)
	}
	// 1 2 4 8(slow) then between 4 and 8.
	if best < 5 || best > 6 || reports != len(levels) || len(levels) > 6 {
		t.Fatalf("best %d of %+v", best, levels)
	}
	for i, l := range levels {
		if i > 0 && l.Concurrency <= levels[i-1].Concurrency {
			t.Fatalf("not sorted: %+v", levels)
		}
		if l.Passed != (l.Concurrency <= best) || l.OutputTokens != 10 || l.OutputTPS <= 0 || l.Errors != 0 {
			t.Errorf("level %+v", l)
		}
		if l.InputTokens < 90 || l.InputTokens > 110 { // the fake counts two tokens per word
			t.Errorf("input tokens %d, want about 100", l.InputTokens)
		}
	}
}

func TestRunStopsAtMaximum(t *testing.T) {
	e := &engine{capacity: 100}
	c := cfg
	c.MaxConcurrency = 3
	levels, best, err := Run(context.Background(), e.sender(t), c, func([]Level) {})
	if err != nil || best != 3 || len(levels) != 3 || e.peak.Load() != 3 {
		t.Fatalf("best %d, peak %d, %+v, %v", best, e.peak.Load(), levels, err)
	}
}

func TestRunErrors(t *testing.T) {
	e := &engine{capacity: 100}
	e.status.Store(503)
	if _, _, err := Run(context.Background(), e.sender(t), cfg, func([]Level) {}); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("err = %v", err)
	}
	// The server breaks after the first step.
	e.status.Store(0)
	levels, best, err := Run(context.Background(), e.sender(t), cfg, func([]Level) { e.status.Store(500) })
	if err != nil || best != 1 || len(levels) != 2 || levels[1].Passed || levels[1].Error == "" {
		t.Fatalf("best %d, %+v, %v", best, levels, err)
	}
}

func TestRunStops(t *testing.T) {
	e := &engine{capacity: 100}
	stop := errors.New("stopped")
	ctx, cancel := context.WithCancelCause(context.Background())
	levels, _, err := Run(ctx, e.sender(t), cfg, func([]Level) { time.AfterFunc(100*time.Millisecond, func() { cancel(stop) }) })
	if !errors.Is(err, stop) || len(levels) != 1 {
		t.Fatalf("%+v, %v", levels, err)
	}
	if n := e.running.Load(); n > 2 {
		t.Fatalf("%d requests still running", n)
	}
}

func TestRead(t *testing.T) {
	for name, c := range map[string]struct {
		in  string
		out int
		ok  bool
	}{
		"no usage":   {"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"a\"}}]}\n\ndata: [DONE]\n", 1, true},
		"broken off": {"data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n", 1, false},
		"empty":      {"data: [DONE]\n", 0, false},
		"error":      {"data: {\"error\":{\"message\":\"x\"}}\n\n", 0, false},
	} {
		var s sample
		s.read(strings.NewReader(c.in))
		if (s.err == nil) != c.ok || s.out != c.out {
			t.Errorf("%s: out %d, err %v", name, s.out, s.err)
		}
	}
}

func TestOverlap(t *testing.T) {
	at := func(s float64) time.Time { return time.Unix(0, int64(s*1e9)) }
	for _, c := range []struct{ a, b, want float64 }{{0, 10, 1}, {-5, 5, 0.5}, {5, 25, 0.25}, {11, 12, 0}, {3, 3, 1}} {
		if got := overlap(at(c.a), at(c.b), at(0), at(10)); got != c.want {
			t.Errorf("[%v, %v] = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
