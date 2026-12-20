// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package telemetry

import (
	"context"
	"sync"
	"time"
)

// SpanKind follows the OTLP enum.
type SpanKind int

const (
	KindInternal SpanKind = 1
	KindServer   SpanKind = 2
	KindClient   SpanKind = 3
)

// StatusCode follows the OTLP enum.
type StatusCode int

const (
	StatusUnset StatusCode = 0
	StatusOK    StatusCode = 1
	StatusError StatusCode = 2
)

// Attr is a span attribute. Values are string, bool, int64 or float64.
type Attr struct {
	Key   string
	Value any
}

func String(k, v string) Attr        { return Attr{k, v} }
func Int(k string, v int) Attr       { return Attr{k, int64(v)} }
func Int64(k string, v int64) Attr   { return Attr{k, v} }
func Float(k string, v float64) Attr { return Attr{k, v} }
func Bool(k string, v bool) Attr     { return Attr{k, v} }

// SpanData is a finished span handed to the exporter.
type SpanData struct {
	Context       SpanContext
	Parent        SpanID
	Name          string
	Kind          SpanKind
	Start, End    time.Time
	Attrs         []Attr
	Status        StatusCode
	StatusMessage string
}

// Span is an in-progress span. A nil *Span is valid and does nothing, which
// is what callers get when tracing is disabled. A non-recording span (not
// sampled) only carries its context for propagation.
type Span struct {
	t         *Tracer
	recording bool

	mu    sync.Mutex
	data  SpanData
	ended bool
}

// Context returns the span's propagation context.
func (s *Span) Context() SpanContext {
	if s == nil {
		return SpanContext{}
	}
	return s.data.Context
}

// IsRecording reports whether attributes set on s will be exported.
func (s *Span) IsRecording() bool { return s != nil && s.recording }

// SetAttributes adds (or replaces) attributes.
func (s *Span) SetAttributes(attrs ...Attr) {
	if !s.IsRecording() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
next:
	for _, a := range attrs {
		for i := range s.data.Attrs {
			if s.data.Attrs[i].Key == a.Key {
				s.data.Attrs[i] = a
				continue next
			}
		}
		s.data.Attrs = append(s.data.Attrs, a)
	}
}

// SetStatus sets the span status. msg is only kept for StatusError.
func (s *Span) SetStatus(code StatusCode, msg string) {
	if !s.IsRecording() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || s.data.Status == StatusOK {
		return // OK is final per the spec
	}
	s.data.Status = code
	if code == StatusError {
		s.data.StatusMessage = msg
	} else {
		s.data.StatusMessage = ""
	}
}

// End finishes the span now. Calling End twice is harmless.
func (s *Span) End() { s.EndAt(time.Now()) }

// EndAt finishes the span at t.
func (s *Span) EndAt(t time.Time) {
	if !s.IsRecording() {
		return
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended = true
	s.data.End = t
	d := s.data
	s.mu.Unlock()
	s.t.enqueue(&d)
}

type spanKey struct{}

// ContextWithSpan returns ctx carrying s as the current span.
func ContextWithSpan(ctx context.Context, s *Span) context.Context {
	if s == nil {
		return ctx
	}
	return context.WithValue(ctx, spanKey{}, s)
}

// SpanFromContext returns the current span, or nil.
func SpanFromContext(ctx context.Context) *Span {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(spanKey{}).(*Span)
	return s
}

// StartOption customises Start.
type StartOption func(*startConfig)

type startConfig struct {
	start  time.Time
	attrs  []Attr
	remote *SpanContext
}

// WithStartTime backdates a span (e.g. a queue wait measured afterwards).
func WithStartTime(t time.Time) StartOption { return func(c *startConfig) { c.start = t } }

// WithAttributes sets initial attributes.
func WithAttributes(a ...Attr) StartOption {
	return func(c *startConfig) { c.attrs = append(c.attrs, a...) }
}

// WithRemoteParent makes an extracted remote context the parent instead of
// the span in ctx.
func WithRemoteParent(sc SpanContext) StartOption {
	return func(c *startConfig) { c.remote = &sc }
}

// Start begins a span as a child of the span in ctx (or of a remote parent).
// On a nil Tracer it returns ctx and a nil span.
func (t *Tracer) Start(ctx context.Context, name string, kind SpanKind, opts ...StartOption) (context.Context, *Span) {
	if t == nil {
		return ctx, nil
	}
	var cfg startConfig
	for _, o := range opts {
		o(&cfg)
	}
	var parent SpanContext
	if cfg.remote != nil {
		parent = *cfg.remote
	} else if p := SpanFromContext(ctx); p != nil {
		parent = p.Context()
	}
	sc := SpanContext{SpanID: newSpanID()}
	if parent.IsValid() {
		sc.TraceID, sc.TraceState = parent.TraceID, parent.TraceState
	} else {
		sc.TraceID = newTraceID()
	}
	recording := t.sampler.ShouldSample(parent, sc.TraceID)
	if recording {
		sc.Flags = FlagSampled
	}
	if cfg.start.IsZero() {
		cfg.start = time.Now()
	}
	s := &Span{t: t, recording: recording, data: SpanData{
		Context: sc, Parent: parent.SpanID, Name: name, Kind: kind, Start: cfg.start,
	}}
	if recording {
		s.data.Attrs = cfg.attrs
	}
	return ContextWithSpan(ctx, s), s
}
