// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package bench measures how much load a model serves while it still meets a
// latency target. In concurrency mode it raises the number of concurrent
// streaming chat completions step by step; in rate mode it sends requests at
// given rates (Poisson arrivals). It reports throughput, time to first token
// and output speed for each step.
package bench

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
)

// Load modes.
const (
	ModeConcurrency = "concurrency" // n requests at once, n doubling (the default)
	ModeRate        = "rate"        // requests arrive at the rates in Config.Rates
)

// Config is one benchmark's load and target.
type Config struct {
	Mode         string `json:"mode,omitempty"` // ModeConcurrency if empty
	InputTokens  int    `json:"input_tokens"`   // synthetic prompts only
	OutputTokens int    `json:"output_tokens"`
	// Concurrency mode: the highest step. Rate mode: the most requests in
	// flight; an arrival beyond it is skipped, which protects the gateway.
	MaxConcurrency int       `json:"max_concurrency"`
	Rates          []float64 `json:"rates,omitempty"` // rate mode: requests per second of each step, ascending
	Seconds        int       `json:"seconds"`         // per step
	// Target: 95% of the requests get the first token within MaxTTFTMS and
	// then at least MinSpeed output tokens per second.
	MaxTTFTMS int     `json:"max_ttft_ms"`
	MinSpeed  float64 `json:"min_speed"`
	// An uploaded ShareGPT dataset as the prompts; synthetic prompts if empty.
	// The name and size are filled in when the benchmark starts.
	DatasetID      string   `json:"dataset_id,omitempty"`
	DatasetName    string   `json:"dataset_name,omitempty"`
	DatasetPrompts int      `json:"dataset_prompts,omitempty"`
	Prompts        []string `json:"-"` // the dataset's prompts, used in turn
}

// Level is the result of one step.
type Level struct {
	// Concurrency mode: requests at once. Rate mode: the most requests that
	// were in flight at the same time.
	Concurrency  int     `json:"concurrency"`
	Rate         float64 `json:"rate,omitempty"`    // rate mode: requests per second sent
	Skipped      int     `json:"skipped,omitempty"` // rate mode: arrivals not sent, too many in flight
	Requests     int     `json:"requests"`
	Errors       int     `json:"errors"`
	InputTokens  int     `json:"input_tokens"`  // average per request
	OutputTokens int     `json:"output_tokens"` // average per request
	OutputTPS    float64 `json:"output_tps"`    // all requests together
	RPS          float64 `json:"rps"`
	TTFT50       int     `json:"ttft_p50_ms"`
	TTFT95       int     `json:"ttft_p95_ms"`
	Speed50      float64 `json:"speed_p50"` // output tokens per second of one request
	Speed5       float64 `json:"speed_p5"`  // 95% of the requests are at least this fast
	Passed       bool    `json:"passed"`
	Error        string  `json:"error,omitempty"` // one of the errors
}

// Sender sends a streaming chat completion to the model. done is called when
// the response has been read.
type Sender func(ctx context.Context, body map[string]any) (resp *http.Response, done func(), err error)

const (
	requestTimeout = 5 * time.Minute
	maxErrorRate   = 0.05
	refineSteps    = 2 // extra steps between the last good and the first bad one
)

type sample struct {
	start, first, end time.Time
	in, out           int
	err               error
}

// Run measures until a step misses the target, MaxConcurrency is reached or
// ctx ends. report gets the steps so far after each one, sorted. best is the
// highest concurrency that met the target, 0 if none did.
func Run(ctx context.Context, send Sender, cfg Config, report func([]Level)) (levels []Level, best int, err error) {
	r := newRunner(send, cfg)
	ramp, err := r.warmUp(ctx)
	if err != nil {
		return nil, 0, err
	}
	step := func(n int) (Level, error) {
		l, latency := r.level(ctx, n, ramp)
		if ctx.Err() != nil {
			return l, context.Cause(ctx) // an interrupted step says nothing
		}
		if l.Requests > l.Errors {
			ramp = latency
		}
		levels = append(levels, l)
		slices.SortFunc(levels, func(a, b Level) int { return a.Concurrency - b.Concurrency })
		if l.Passed {
			best = max(best, n)
		}
		report(slices.Clone(levels))
		return l, nil
	}
	failed := 0
	for n := 1; failed == 0; n = min(n*2, cfg.MaxConcurrency) {
		l, err := step(n)
		if err != nil {
			return levels, best, err
		}
		if !l.Passed {
			failed = n
		} else if n == cfg.MaxConcurrency {
			return levels, best, nil
		}
	}
	for range refineSteps {
		if best == 0 || failed-best <= max(1, best/8) {
			break
		}
		n := (best + failed) / 2
		l, err := step(n)
		if err != nil {
			return levels, best, err
		}
		if !l.Passed {
			failed = n
		}
	}
	return levels, best, nil
}

// RunRate sends requests at each rate in cfg.Rates (ascending) for
// cfg.Seconds, with at most cfg.MaxConcurrency in flight. It stops after two
// steps in a row miss the target or when ctx ends. report gets the steps so
// far after each one. best is the highest rate that met the target with every
// lower rate also meeting it, 0 if the first did not.
func RunRate(ctx context.Context, send Sender, cfg Config, report func([]Level)) (levels []Level, best float64, err error) {
	r := newRunner(send, cfg)
	if _, err := r.warmUp(ctx); err != nil {
		return nil, 0, err
	}
	missed := 0
	for _, rate := range cfg.Rates {
		l := r.rateLevel(ctx, rate)
		if ctx.Err() != nil {
			return levels, best, context.Cause(ctx)
		}
		levels = append(levels, l)
		best = bestRate(levels)
		report(slices.Clone(levels))
		if l.Passed {
			missed = 0
		} else if missed++; missed == 2 {
			break // past saturation; more load only adds errors
		}
	}
	return levels, best, nil
}

// bestRate is the rate of the last step that met the target before the first
// one that missed it. Steps are in ascending order of rate.
func bestRate(levels []Level) float64 {
	best := 0.0
	for _, l := range levels {
		if !l.Passed {
			break
		}
		best = l.Rate
	}
	return best
}

// arrivals is when requests start within window at rate per second: a Poisson
// process (exponential gaps), which is how independent users arrive. The
// first request starts at once so that every step has one even at a low rate.
// The same rate always gives the same times, so runs can be compared.
func arrivals(rate float64, window time.Duration) []time.Duration {
	rng := rand.New(rand.NewPCG(math.Float64bits(rate), 0x5eed))
	out := []time.Duration{0}
	at := 0.0
	for {
		at += rng.ExpFloat64() / rate
		d := time.Duration(at * float64(time.Second))
		if d >= window {
			return out
		}
		out = append(out, d)
	}
}

// rateLevel sends requests at rate for cfg.Seconds and waits for the answers.
func (r *runner) rateLevel(ctx context.Context, rate float64) Level {
	window := time.Duration(r.cfg.Seconds) * time.Second
	begin := time.Now()
	var mu sync.Mutex
	var all []sample
	var wg sync.WaitGroup
	slots := make(chan struct{}, max(1, r.cfg.MaxConcurrency))
	peak, skipped := 0, 0
plan:
	for _, at := range arrivals(rate, window) {
		if wait := time.Until(begin.Add(at)); wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				break plan
			case <-t.C:
			}
		}
		select {
		case slots <- struct{}{}:
		default:
			skipped++
			continue
		}
		peak = max(peak, len(slots))
		wg.Go(func() {
			defer func() { <-slots }()
			s := r.request(ctx)
			mu.Lock()
			all = append(all, s)
			mu.Unlock()
		})
	}
	wg.Wait()
	l, _ := summarize(all, peak, begin, begin.Add(window), r.cfg)
	l.Rate, l.Skipped = rate, skipped
	l.Passed = l.Passed && float64(skipped) <= maxErrorRate*float64(l.Requests+skipped)
	return l
}

type runner struct {
	send       Sender
	cfg        Config
	words      float64 // words that make InputTokens tokens
	noIgnoreEO bool    // the engine rejects ignore_eos
	next       atomic.Uint64
}

func newRunner(send Sender, cfg Config) *runner {
	return &runner{send: send, cfg: cfg, words: float64(cfg.InputTokens)}
}

// content is the next prompt: the dataset's in turn, or random words.
func (r *runner) content() string {
	if n := len(r.cfg.Prompts); n > 0 {
		return r.cfg.Prompts[(r.next.Add(1)-1)%uint64(n)]
	}
	return prompt(int(r.words))
}

// warmUp sends one request that is not measured. It finds out how many words
// make InputTokens and whether the engine takes ignore_eos, and returns how
// long the request took.
func (r *runner) warmUp(ctx context.Context) (time.Duration, error) {
	s := r.request(ctx)
	var se *statusError
	if errors.As(s.err, &se) && se.status == http.StatusBadRequest {
		r.noIgnoreEO = true
		s = r.request(ctx)
	}
	if s.err != nil {
		if ctx.Err() != nil {
			return 0, context.Cause(ctx)
		}
		return 0, s.err
	}
	if s.in > 0 {
		r.words *= min(4, max(0.2, float64(r.cfg.InputTokens)/float64(s.in)))
	}
	return s.end.Sub(s.start), nil
}

// level keeps n requests running for cfg.Seconds. The n workers start spread
// over the time one request takes, as real requests do not all arrive at
// once; what happens before all of them run is not measured.
func (r *runner) level(ctx context.Context, n int, spread time.Duration) (Level, time.Duration) {
	window := time.Duration(r.cfg.Seconds) * time.Second
	spread = min(spread, window)
	begin := time.Now()
	from := begin
	if n > 1 {
		from = begin.Add(spread)
	}
	until := from.Add(window)
	var mu sync.Mutex
	var all []sample
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			wait := time.NewTimer(spread * time.Duration(i) / time.Duration(n))
			defer wait.Stop()
			select {
			case <-ctx.Done():
				return
			case <-wait.C:
			}
			for ctx.Err() == nil && time.Now().Before(until) {
				s := r.request(ctx)
				mu.Lock()
				all = append(all, s)
				mu.Unlock()
				if s.err != nil { // do not hammer a failing server
					select {
					case <-ctx.Done():
					case <-time.After(time.Second):
					}
				}
			}
		})
	}
	wg.Wait()
	return summarize(all, n, from, until, r.cfg)
}

// summarize also returns the median time of a request.
func summarize(all []sample, n int, from, until time.Time, cfg Config) (Level, time.Duration) {
	l := Level{Concurrency: n}
	measured := slices.DeleteFunc(slices.Clone(all), func(s sample) bool { return s.start.Before(from) })
	if len(measured) == 0 { // requests longer than the step
		measured = all
	}
	var ttft, speed, latency []float64
	tokens, in, out := 0.0, 0, 0
	for _, s := range measured {
		l.Requests++
		if s.err != nil {
			l.Errors++
			l.Error = s.err.Error()
			continue
		}
		in, out = in+s.in, out+s.out
		ttft = append(ttft, float64(s.first.Sub(s.start).Milliseconds()))
		latency = append(latency, s.end.Sub(s.start).Seconds())
		if d := s.end.Sub(s.first).Seconds(); d > 0 && s.out > 1 {
			speed = append(speed, float64(s.out-1)/d)
		}
	}
	for _, s := range all { // the part of each answer that arrived within the step
		if s.err == nil {
			tokens += float64(s.out) * overlap(s.first, s.end, from, until)
		}
	}
	if ok := l.Requests - l.Errors; ok > 0 {
		l.InputTokens, l.OutputTokens = in/ok, out/ok
		l.OutputTPS = round1(tokens / until.Sub(from).Seconds())
		if out > 0 {
			l.RPS = math.Round(l.OutputTPS/(float64(out)/float64(ok))*100) / 100
		}
		l.TTFT50, l.TTFT95 = int(quantile(ttft, 0.5)), int(quantile(ttft, 0.95))
		l.Speed50, l.Speed5 = round1(quantile(speed, 0.5)), round1(quantile(speed, 0.05))
		l.Passed = float64(l.Errors) <= maxErrorRate*float64(l.Requests) && l.TTFT95 <= cfg.MaxTTFTMS && (len(speed) == 0 || l.Speed5 >= cfg.MinSpeed)
	}
	return l, time.Duration(quantile(latency, 0.5) * float64(time.Second))
}

// overlap is the share of [a, b] that lies within [from, until].
func overlap(a, b, from, until time.Time) float64 {
	if !b.After(a) {
		if a.Before(from) || a.After(until) {
			return 0
		}
		return 1
	}
	lo, hi := a, b
	if lo.Before(from) {
		lo = from
	}
	if hi.After(until) {
		hi = until
	}
	return max(0, hi.Sub(lo).Seconds()/b.Sub(a).Seconds())
}

// quantile is the nearest-rank quantile, 0 for no values.
func quantile(v []float64, q float64) float64 {
	if len(v) == 0 {
		return 0
	}
	slices.Sort(v)
	return v[min(len(v)-1, max(0, int(math.Ceil(q*float64(len(v))))-1))]
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

type statusError struct {
	status int
	msg    string
}

func (e *statusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.status, e.msg) }

func (r *runner) request(ctx context.Context) sample {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	body := map[string]any{
		"messages":       []any{map[string]any{"role": "user", "content": r.content()}},
		"max_tokens":     r.cfg.OutputTokens,
		"temperature":    1,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if !r.noIgnoreEO {
		body["ignore_eos"] = true // vLLM and SGLang: answers of equal length
	}
	s := sample{start: time.Now()}
	resp, done, err := r.send(ctx, body)
	if err != nil {
		s.err = err
		return s
	}
	defer done()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		s.err = &statusError{resp.StatusCode, strings.TrimSpace(string(b))}
		return s
	}
	s.read(resp.Body)
	return s
}

// read consumes the event stream.
func (s *sample) read(body io.Reader) {
	br := bufio.NewReaderSize(body, 64<<10)
	chunks, finished := 0, false
	for {
		line, err := adapter.ReadLine(br)
		if data, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:")); ok {
			data = bytes.TrimSpace(data)
			var c struct {
				Choices []struct {
					Delta struct {
						Content          string `json:"content"`
						ReasoningContent string `json:"reasoning_content"`
						Reasoning        string `json:"reasoning"`
					} `json:"delta"`
					FinishReason *string `json:"finish_reason"`
				} `json:"choices"`
				Usage *struct {
					Prompt     int `json:"prompt_tokens"`
					Completion int `json:"completion_tokens"`
				} `json:"usage"`
				Error json.RawMessage `json:"error"`
			}
			if string(data) == "[DONE]" {
				finished = true
			} else if json.Unmarshal(data, &c) == nil {
				if len(c.Error) > 0 && string(c.Error) != "null" {
					s.err = fmt.Errorf("error in the stream: %.300s", c.Error)
					return
				}
				for _, ch := range c.Choices {
					if ch.Delta.Content+ch.Delta.ReasoningContent+ch.Delta.Reasoning != "" {
						now := time.Now()
						if chunks == 0 {
							s.first = now
						}
						s.end = now
						chunks++
					}
					finished = finished || ch.FinishReason != nil
				}
				if c.Usage != nil {
					s.in, s.out = c.Usage.Prompt, max(s.out, c.Usage.Completion)
				}
			}
		}
		if err != nil {
			if !finished {
				s.err = fmt.Errorf("the answer broke off: %w", err)
			}
			break
		}
	}
	if s.err == nil && chunks == 0 {
		s.err = errors.New("the answer is empty")
	}
	if s.out == 0 { // no usage: most engines send one token per chunk
		s.out = chunks
	}
}

var vocabulary = strings.Fields(`time year people way day man thing woman life child world school state family student group
	country problem hand part place case week company system program question work number night point home water room
	mother area money story fact month lot right study book eye job word business issue side kind head house service
	friend father power hour game line end member law car city name team minute idea body back parent face others level
	office door health person art war history party result change morning reason research girl guy moment air teacher
	force education food river table light paper music road market window summer winter garden animal voice letter`)

// prompt is n random words: every prompt is different from the start, so that
// the engine's prefix cache does not make the result look better.
func prompt(n int) string {
	var b strings.Builder
	for range max(1, n) {
		b.WriteString(vocabulary[rand.IntN(len(vocabulary))])
		b.WriteByte(' ')
	}
	return b.String()
}
