// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package telemetry is a small OpenTelemetry-compatible tracer: W3C Trace
// Context propagation, OTel samplers, and a batching OTLP/HTTP JSON exporter,
// configured with the standard OTEL_* environment variables. It has no
// dependencies beyond the standard library.
package telemetry

import (
	"encoding/hex"
	"math/rand/v2"
	"net/http"
	"strings"
)

// TraceID is a 16-byte W3C trace id.
type TraceID [16]byte

// SpanID is an 8-byte W3C span (parent) id.
type SpanID [8]byte

func (t TraceID) IsValid() bool  { return t != TraceID{} }
func (s SpanID) IsValid() bool   { return s != SpanID{} }
func (t TraceID) String() string { return hex.EncodeToString(t[:]) }
func (s SpanID) String() string  { return hex.EncodeToString(s[:]) }

func newTraceID() TraceID {
	var t TraceID
	for !t.IsValid() {
		a, b := rand.Uint64(), rand.Uint64()
		for i := 0; i < 8; i++ {
			t[i] = byte(a >> (56 - 8*i))
			t[8+i] = byte(b >> (56 - 8*i))
		}
	}
	return t
}

func newSpanID() SpanID {
	var s SpanID
	for !s.IsValid() {
		a := rand.Uint64()
		for i := 0; i < 8; i++ {
			s[i] = byte(a >> (56 - 8*i))
		}
	}
	return s
}

// FlagSampled is the sampled bit of trace-flags.
const FlagSampled byte = 0x01

// SpanContext is the propagated part of a span.
type SpanContext struct {
	TraceID    TraceID
	SpanID     SpanID
	Flags      byte
	TraceState string
	Remote     bool // extracted from an incoming request
}

func (sc SpanContext) IsValid() bool   { return sc.TraceID.IsValid() && sc.SpanID.IsValid() }
func (sc SpanContext) IsSampled() bool { return sc.Flags&FlagSampled != 0 }

// Traceparent formats sc as a version-00 traceparent header value.
func (sc SpanContext) Traceparent() string {
	return "00-" + sc.TraceID.String() + "-" + sc.SpanID.String() + "-" + hex.EncodeToString([]byte{sc.Flags})
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ParseTraceparent parses a W3C traceparent value. Unknown future versions
// are accepted when the first four fields are well formed, as the spec asks.
func ParseTraceparent(v string) (SpanContext, bool) {
	var sc SpanContext
	v = strings.TrimSpace(v)
	if len(v) < 55 {
		return sc, false
	}
	ver := v[0:2]
	if !isLowerHex(ver) || ver == "ff" || v[2] != '-' || v[35] != '-' || v[52] != '-' {
		return sc, false
	}
	if ver == "00" && len(v) != 55 {
		return sc, false
	}
	if len(v) > 55 && v[55] != '-' {
		return sc, false
	}
	tid, sid, fl := v[3:35], v[36:52], v[53:55]
	if !isLowerHex(tid) || !isLowerHex(sid) || !isLowerHex(fl) {
		return sc, false
	}
	if _, err := hex.Decode(sc.TraceID[:], []byte(tid)); err != nil {
		return sc, false
	}
	if _, err := hex.Decode(sc.SpanID[:], []byte(sid)); err != nil {
		return sc, false
	}
	var f [1]byte
	if _, err := hex.Decode(f[:], []byte(fl)); err != nil {
		return sc, false
	}
	sc.Flags = f[0] & FlagSampled // other bits are not defined for version 00
	if !sc.IsValid() {
		return SpanContext{}, false
	}
	sc.Remote = true
	return sc, true
}

// Extract reads traceparent/tracestate from incoming headers.
func Extract(h http.Header) (SpanContext, bool) {
	vals := h.Values("traceparent")
	if len(vals) != 1 { // missing or ambiguous
		return SpanContext{}, false
	}
	sc, ok := ParseTraceparent(vals[0])
	if !ok {
		return SpanContext{}, false
	}
	if ts := strings.Join(h.Values("tracestate"), ","); len(ts) <= 512 {
		sc.TraceState = ts
	}
	return sc, true
}

// Inject writes sc into outgoing headers (no-op for an invalid context).
func Inject(h http.Header, sc SpanContext) {
	if !sc.IsValid() {
		return
	}
	h.Set("traceparent", sc.Traceparent())
	if sc.TraceState != "" {
		h.Set("tracestate", sc.TraceState)
	} else {
		h.Del("tracestate")
	}
}
