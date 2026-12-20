// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// What the console shows about a running batch beyond its counts: why it
// waits, or else how long it will still take. Kept in memory by the worker,
// so it starts over after a restart.

// Why a batch is waiting.
const (
	WaitDisabled   = "disabled"
	WaitWindow     = "window"
	WaitModelBusy  = "model_busy"
	WaitKeyLimit   = "key_limit"
	WaitModelDown  = "model_down"
	WaitModelError = "model_error"
	WaitModeration = "moderation"
	WaitRetry      = "retry"
)

const (
	// liveSamples is how many finished lines the throughput is taken from,
	// and liveMinSamples how many it takes to say anything.
	liveSamples    = 200
	liveMinSamples = 5
	// liveQuiet is how long no line may have finished before a batch counts
	// as waiting: a busy model often lets some lines through.
	liveQuiet = 10 * time.Second
)

// batchLives holds the state of the batches that are being run.
type batchLives struct {
	mu sync.Mutex
	m  map[string]*batchLive
}

type batchLive struct {
	mu       sync.Mutex
	finished []time.Time // the last liveSamples lines since the batch last stood still
	lastDone time.Time
	reason   string
}

func (l *batchLives) start(id string) *batchLive {
	b := &batchLive{}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]*batchLive{}
	}
	l.m[id] = b
	return b
}

func (l *batchLives) end(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, id)
}

func (b *batchLive) done(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.finished) >= liveSamples {
		b.finished = append(b.finished[:0], b.finished[1:]...)
	}
	b.finished = append(b.finished, now)
	b.lastDone, b.reason = now, ""
}

func (b *batchLive) waiting(reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reason = reason
}

// paused forgets the throughput: the time that now passes would count as slow.
func (b *batchLive) paused() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.finished, b.reason = nil, ""
}

func (b *batchLive) state(now time.Time, remaining int) (reason string, run time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reason != "" && now.Sub(b.lastDone) > liveQuiet {
		return b.reason, 0
	}
	if n := len(b.finished); n >= liveMinSamples && remaining > 0 {
		perLine := float64(now.Sub(b.finished[0])) / float64(n-1)
		// Bounded, as a batch ends after batchWindow anyway.
		return "", time.Duration(min(perLine*float64(remaining), float64(10*batchWindow)))
	}
	return "", 0
}

// BatchProgress is either why a batch waits, or how long it will still take
// (0 = not known).
type BatchProgress struct {
	Waiting string
	Left    time.Duration
}

// BatchProgress reports on a batch; it is zero unless b is in progress.
func (g *Gateway) BatchProgress(ctx context.Context, b *store.Batch, now time.Time) (BatchProgress, error) {
	if b.Status != "in_progress" {
		return BatchProgress{}, nil
	}
	cfg, err := g.BatchConfig(ctx)
	switch {
	case err != nil:
		return BatchProgress{}, err
	case !cfg.Enabled:
		return BatchProgress{Waiting: WaitDisabled}, nil
	case !cfg.open(now):
		return BatchProgress{Waiting: WaitWindow}, nil
	}
	g.batch.live.mu.Lock()
	live := g.batch.live.m[b.ID]
	g.batch.live.mu.Unlock()
	if live == nil {
		return BatchProgress{}, nil
	}
	reason, run := live.state(now, b.Total-b.Completed-b.Failed)
	if reason != "" || run == 0 {
		return BatchProgress{Waiting: reason}, nil
	}
	return BatchProgress{Left: cfg.elapsed(now, run)}, nil
}

// elapsed is how long work that takes run lasts from now on, with the hours
// outside the daily window. now is inside it.
func (c BatchConfig) elapsed(now time.Time, run time.Duration) time.Duration {
	if c.WindowStart == "" {
		return run
	}
	const day = 24 * time.Hour
	until := func(clock string, from time.Duration) time.Duration {
		at, _ := time.Parse("15:04", clock)
		d := time.Duration(at.Hour())*time.Hour + time.Duration(at.Minute())*time.Minute - from
		return (d + day) % day
	}
	local := now.In(time.Local)
	left := until(c.WindowEnd, time.Duration(local.Hour())*time.Hour+time.Duration(local.Minute())*time.Minute+time.Duration(local.Second())*time.Second)
	if run <= left {
		return run
	}
	closed := until(c.WindowStart, 0) - until(c.WindowEnd, 0)
	closed = (closed + day) % day
	nights := (run - left + day - closed - 1) / (day - closed) // rounded up
	return run + nights*closed
}

// waitReason says why a line in this state has to run again.
func (r *batchRecorder) waitReason(state lineState) string {
	code := r.errorCode()
	switch {
	case state == lineFailed:
		return WaitModelError
	case state != lineWait:
		return ""
	case code == codeModerationUnavailable:
		return WaitModeration
	case r.status == http.StatusBadGateway:
		return WaitModelDown
	case code == "rate_limit_"+string(DenyRPM) || code == "rate_limit_"+string(DenyTPM) || code == "rate_limit_"+string(DenyConcurrency):
		return WaitKeyLimit
	case r.status == http.StatusTooManyRequests || strings.HasPrefix(code, "rate_limit"):
		return WaitModelBusy
	}
	return WaitRetry // the gateway's database, or a balance held by requests in flight
}
