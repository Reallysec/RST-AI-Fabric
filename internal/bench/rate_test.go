// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package bench

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestArrivals(t *testing.T) {
	for _, rate := range []float64{0.2, 1, 4, 50} {
		window := 20 * time.Second
		a := arrivals(rate, window)
		if a[0] != 0 || !slices.IsSorted(a) || a[len(a)-1] >= window {
			t.Fatalf("rate %v: %v", rate, a)
		}
		if !slices.Equal(a, arrivals(rate, window)) {
			t.Fatalf("rate %v: not repeatable", rate)
		}
		// Poisson: the count is near rate × window (within a few standard deviations).
		want := rate * window.Seconds()
		if got := float64(len(a)); got < want-4*math.Sqrt(want)-1 || got > want+4*math.Sqrt(want)+1 {
			t.Errorf("rate %v: %d arrivals, want about %v", rate, len(a), want)
		}
	}
	// Below one request per second a short step still sends one.
	if a := arrivals(0.1, 5*time.Second); len(a) < 1 || a[0] != 0 {
		t.Fatalf("%v", a)
	}
}

func TestBestRate(t *testing.T) {
	l := func(rate float64, ok bool) Level { return Level{Rate: rate, Passed: ok} }
	for _, c := range []struct {
		levels []Level
		want   float64
	}{
		{nil, 0},
		{[]Level{l(0.5, false)}, 0},
		{[]Level{l(0.5, true), l(1, true), l(2, false)}, 1},
		{[]Level{l(0.5, true), l(1, false), l(2, true)}, 0.5}, // a later pass after a miss is noise
		{[]Level{l(0.5, true), l(1, true)}, 1},
	} {
		if got := bestRate(c.levels); got != c.want {
			t.Errorf("%+v: %v, want %v", c.levels, got, c.want)
		}
	}
}

func TestRunRate(t *testing.T) {
	e := &engine{capacity: 3}
	c := cfg
	c.Mode, c.Rates, c.Seconds, c.MaxConcurrency = ModeRate, []float64{2, 10, 400, 800, 1600}, 1, 8
	reports := 0
	levels, best, err := RunRate(context.Background(), e.sender(t), c, func([]Level) { reports++ })
	if err != nil {
		t.Fatal(err)
	}
	// 2 and 10 req/s stay within capacity; at 400 the cap of 8 in flight is hit,
	// requests slow down and arrivals are skipped; two misses end the run.
	if best != 10 || len(levels) != 4 || reports != 4 {
		t.Fatalf("best %v, %+v", best, levels)
	}
	if !levels[0].Passed || levels[0].Rate != 2 || levels[0].Requests < 1 || levels[0].Errors != 0 {
		t.Errorf("first step %+v", levels[0])
	}
	if l := levels[2]; l.Passed || l.Skipped == 0 || l.Concurrency > 8 {
		t.Errorf("overloaded step %+v", l)
	}
	if p := e.peak.Load(); p > 8 {
		t.Errorf("%d requests in flight, cap 8", p)
	}
}

func TestRunRateStops(t *testing.T) {
	e := &engine{capacity: 100}
	c := cfg
	c.Mode, c.Rates, c.Seconds = ModeRate, []float64{20, 40}, 30
	stop := errors.New("stopped")
	ctx, cancel := context.WithCancelCause(context.Background())
	time.AfterFunc(300*time.Millisecond, func() { cancel(stop) })
	begin := time.Now()
	levels, _, err := RunRate(ctx, e.sender(t), c, func([]Level) {})
	if !errors.Is(err, stop) || len(levels) != 0 || time.Since(begin) > 5*time.Second {
		t.Fatalf("%+v, %v after %v", levels, err, time.Since(begin))
	}
}

func TestDatasetPrompts(t *testing.T) {
	seen := map[string]int{}
	send := func(ctx context.Context, body map[string]any) (*http.Response, func(), error) {
		seen[body["messages"].([]any)[0].(map[string]any)["content"].(string)]++
		return nil, nil, errors.New("no server")
	}
	r := newRunner(send, Config{Prompts: []string{"a", "b"}, InputTokens: 100})
	for range 4 {
		r.request(context.Background())
	}
	if seen["a"] != 2 || seen["b"] != 2 {
		t.Fatalf("%v", seen)
	}
}

func TestParseShareGPT(t *testing.T) {
	good := `[{"id":"1","conversations":[{"from":"system","value":"be nice"},{"from":"human","value":"  hi  "},{"from":"gpt","value":"hello"}]},
		{"conversations":[{"from":"gpt","value":"no question"}]},
		{"conversations":[{"from":"user","value":"second"}]},
		{"conversations":[]}]`
	p, err := ParseShareGPT(strings.NewReader(good))
	if err != nil || !slices.Equal(p, []string{"hi", "second"}) {
		t.Fatalf("%q, %v", p, err)
	}
	for name, in := range map[string]string{
		"object":      `{"conversations":[]}`,
		"not json":    `hello`,
		"empty":       ``,
		"no field":    `[{"messages":[{"role":"user","content":"x"}]}]`,
		"wrong type":  `[{"conversations":"x"}]`,
		"truncated":   `[{"conversations":[{"from":"human","value":"x"}]}`,
		"array of no": `[1, 2]`,
	} {
		if _, err := ParseShareGPT(strings.NewReader(in)); !errors.Is(err, ErrNotShareGPT) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, in := range map[string]string{
		"empty array": `[]`,
		"no human":    `[{"conversations":[{"from":"gpt","value":"x"}]}]`,
		"too long":    `[{"conversations":[{"from":"human","value":"` + strings.Repeat("x", maxPromptBytes+1) + `"}]}]`,
	} {
		if _, err := ParseShareGPT(strings.NewReader(in)); !errors.Is(err, ErrNoPrompts) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Only the first prompts are kept, and the rest of the file is not read.
	var b strings.Builder
	b.WriteString("[")
	for i := range MaxDatasetPrompts + 5 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"conversations":[{"from":"human","value":"q"}]}`)
	}
	b.WriteString(", garbage")
	if p, err := ParseShareGPT(strings.NewReader(b.String())); err != nil || len(p) != MaxDatasetPrompts {
		t.Fatalf("%d, %v", len(p), err)
	}
	// A read error, such as the size limit, is kept.
	limit := errors.New("too large")
	if _, err := ParseShareGPT(&failingReader{`[{"conversations":[`, limit}); !errors.Is(err, limit) {
		t.Fatalf("%v", err)
	}
}

type failingReader struct {
	data string
	err  error
}

func (f *failingReader) Read(p []byte) (int, error) {
	if f.data == "" {
		return 0, f.err
	}
	n := copy(p, f.data)
	f.data = f.data[n:]
	return n, nil
}
