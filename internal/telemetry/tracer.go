// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package telemetry

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Exporter sends a batch of finished spans.
type Exporter interface {
	Export(ctx context.Context, spans []*SpanData) error
}

// BatchOptions bound the span queue and export cadence (OTEL_BSP_*).
type BatchOptions struct {
	QueueSize int           // spans buffered before new ones are dropped
	BatchSize int           // export as soon as this many are pending
	Interval  time.Duration // export pending spans at least this often
}

func (o BatchOptions) withDefaults() BatchOptions {
	if o.QueueSize <= 0 {
		o.QueueSize = 2048
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 512
	}
	if o.BatchSize > o.QueueSize {
		o.BatchSize = o.QueueSize
	}
	if o.Interval <= 0 {
		o.Interval = 5 * time.Second
	}
	return o
}

// Stats are exposed as fabric_trace_* metrics.
type Stats struct {
	Exported uint64 // spans accepted by the collector
	Dropped  uint64 // spans discarded because the queue was full or the tracer shut down
	Failed   uint64 // spans lost to export errors after retries
	Queued   int    // spans waiting in the queue
}

// Tracer creates spans and exports sampled ones in the background. A nil
// *Tracer is a valid, disabled tracer: Start returns nil spans and every
// method is a no-op.
type Tracer struct {
	sampler Sampler
	exp     Exporter
	opts    BatchOptions

	queue    chan *SpanData
	flushReq chan flushReq
	stop     chan context.Context
	done     chan struct{}
	stopOnce sync.Once
	closed   atomic.Bool
	bg       context.Context // background exports; cancelled when Shutdown gives up
	cancel   context.CancelFunc

	exported, dropped, failed atomic.Uint64
}

type flushReq struct {
	ctx  context.Context
	done chan struct{}
}

// NewTracer starts a tracer that exports through exp.
func NewTracer(s Sampler, exp Exporter, o BatchOptions) *Tracer {
	o = o.withDefaults()
	if s == nil {
		s = ParentBased(AlwaysOn())
	}
	t := &Tracer{sampler: s, exp: exp, opts: o,
		queue: make(chan *SpanData, o.QueueSize), flushReq: make(chan flushReq),
		stop: make(chan context.Context), done: make(chan struct{})}
	t.bg, t.cancel = context.WithCancel(context.Background())
	go t.run()
	return t
}

func (t *Tracer) enqueue(d *SpanData) {
	if t.closed.Load() {
		t.dropped.Add(1)
		return
	}
	select {
	case t.queue <- d:
	default:
		t.dropped.Add(1)
	}
}

// Stats reports export counters (zero for a nil tracer).
func (t *Tracer) Stats() Stats {
	if t == nil {
		return Stats{}
	}
	return Stats{Exported: t.exported.Load(), Dropped: t.dropped.Load(), Failed: t.failed.Load(), Queued: len(t.queue)}
}

func (t *Tracer) run() {
	defer close(t.done)
	tick := time.NewTicker(t.opts.Interval)
	defer tick.Stop()
	batch := make([]*SpanData, 0, t.opts.BatchSize)
	export := func(ctx context.Context) {
		if len(batch) == 0 {
			return
		}
		if err := t.exp.Export(ctx, batch); err != nil {
			t.failed.Add(uint64(len(batch)))
			slog.Warn("otlp trace export failed", "spans", len(batch), "err", err)
		} else {
			t.exported.Add(uint64(len(batch)))
		}
		batch = make([]*SpanData, 0, t.opts.BatchSize)
	}
	drain := func(ctx context.Context) {
		for {
			select {
			case d := <-t.queue:
				batch = append(batch, d)
				if len(batch) >= t.opts.BatchSize {
					export(ctx)
				}
			default:
				export(ctx)
				return
			}
		}
	}
	for {
		select {
		case d := <-t.queue:
			batch = append(batch, d)
			if len(batch) >= t.opts.BatchSize {
				export(t.bg)
			}
		case <-tick.C:
			export(t.bg)
		case r := <-t.flushReq:
			drain(r.ctx)
			close(r.done)
		case ctx := <-t.stop:
			drain(ctx)
			return
		}
	}
}

// ForceFlush exports everything queued so far.
func (t *Tracer) ForceFlush(ctx context.Context) error {
	if t == nil || t.closed.Load() {
		return nil
	}
	r := flushReq{ctx: ctx, done: make(chan struct{})}
	select {
	case t.flushReq <- r:
	case <-t.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Shutdown stops accepting spans and exports what is queued, giving up when
// ctx ends (exports in progress are bounded by ctx too).
func (t *Tracer) Shutdown(ctx context.Context) error {
	if t == nil {
		return nil
	}
	t.stopOnce.Do(func() {
		t.closed.Store(true)
		select {
		case t.stop <- ctx:
		case <-ctx.Done():
		}
	})
	select {
	case <-t.done:
		return nil
	case <-ctx.Done():
		t.cancel() // abort a retrying export rather than outlive the deadline
		return ctx.Err()
	}
}
