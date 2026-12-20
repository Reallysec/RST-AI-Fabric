// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"
)

const scopeName = "github.com/reallysec/rst-ai-fabric/internal/telemetry"

// OTLPExporter posts ExportTraceServiceRequest messages in the OTLP/HTTP JSON
// encoding to a collector, retrying 429 and 5xx responses with backoff.
type OTLPExporter struct {
	URL      string            // full traces URL, e.g. http://collector:4318/v1/traces
	Headers  map[string]string // extra request headers (auth)
	Timeout  time.Duration     // per attempt
	Resource []Attr
	Version  string // instrumentation scope version
	Client   *http.Client

	// Retry policy; zero values use the defaults (5 attempts, 1s doubling
	// backoff capped at 30s, 60s total).
	MaxAttempts int
	BaseBackoff time.Duration
	MaxBackoff  time.Duration
	MaxElapsed  time.Duration
}

// Export implements Exporter.
func (e *OTLPExporter) Export(ctx context.Context, spans []*SpanData) error {
	body, err := json.Marshal(e.encode(spans))
	if err != nil {
		return err
	}
	attempts, base, maxB, maxE := e.MaxAttempts, e.BaseBackoff, e.MaxBackoff, e.MaxElapsed
	if attempts <= 0 {
		attempts = 5
	}
	if base <= 0 {
		base = time.Second
	}
	if maxB <= 0 {
		maxB = 30 * time.Second
	}
	if maxE <= 0 {
		maxE = time.Minute
	}
	start := time.Now()
	var last error
	for i := 0; i < attempts; i++ {
		retry, after, err := e.send(ctx, body)
		if err == nil {
			return nil
		}
		last = err
		if !retry || i == attempts-1 {
			break
		}
		wait := base << i
		if wait > maxB || wait <= 0 {
			wait = maxB
		}
		wait = time.Duration(float64(wait) * (0.8 + 0.4*rand.Float64())) // jitter
		if after > 0 {
			wait = min(after, maxB)
		}
		if time.Since(start)+wait > maxE {
			break
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return errors.Join(last, ctx.Err())
		case <-t.C:
		}
	}
	return last
}

// send makes one attempt; retry reports whether the failure is transient,
// after is the server's Retry-After hint.
func (e *OTLPExporter) send(ctx context.Context, body []byte) (retry bool, after time.Duration, err error) {
	timeout := e.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.URL, bytes.NewReader(body))
	if err != nil {
		return false, 0, err
	}
	for k, v := range e.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "rst-ai-fabric-otlp/"+e.Version)
	}
	c := e.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		// Transport errors are retried unless the caller gave up.
		return ctx.Err() == nil || errors.Is(ctx.Err(), context.DeadlineExceeded), 0, fmt.Errorf("otlp: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 == 2 {
		return false, 0, nil
	}
	err = fmt.Errorf("otlp: collector returned %s", resp.Status)
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		if s, perr := strconv.Atoi(resp.Header.Get("Retry-After")); perr == nil && s > 0 {
			after = time.Duration(s) * time.Second
		}
		return true, after, err
	}
	return false, 0, err
}

// OTLP JSON (proto3 JSON mapping): ids are hex, int64 and fixed64 are strings,
// enums are numbers.
type (
	otlpRequest struct {
		ResourceSpans []otlpResourceSpans `json:"resourceSpans"`
	}
	otlpResourceSpans struct {
		Resource   otlpResource     `json:"resource"`
		ScopeSpans []otlpScopeSpans `json:"scopeSpans"`
	}
	otlpResource struct {
		Attributes []otlpKV `json:"attributes"`
	}
	otlpScopeSpans struct {
		Scope otlpScope  `json:"scope"`
		Spans []otlpSpan `json:"spans"`
	}
	otlpScope struct {
		Name    string `json:"name"`
		Version string `json:"version,omitempty"`
	}
	otlpSpan struct {
		TraceID           string     `json:"traceId"`
		SpanID            string     `json:"spanId"`
		TraceState        string     `json:"traceState,omitempty"`
		ParentSpanID      string     `json:"parentSpanId,omitempty"`
		Flags             uint32     `json:"flags,omitempty"`
		Name              string     `json:"name"`
		Kind              int        `json:"kind"`
		StartTimeUnixNano string     `json:"startTimeUnixNano"`
		EndTimeUnixNano   string     `json:"endTimeUnixNano"`
		Attributes        []otlpKV   `json:"attributes,omitempty"`
		Status            otlpStatus `json:"status"`
	}
	otlpStatus struct {
		Code    int    `json:"code,omitempty"`
		Message string `json:"message,omitempty"`
	}
	otlpKV struct {
		Key   string    `json:"key"`
		Value otlpValue `json:"value"`
	}
	otlpValue struct {
		StringValue *string `json:"stringValue,omitempty"`
		BoolValue   *bool   `json:"boolValue,omitempty"`
		IntValue    *string `json:"intValue,omitempty"`
		DoubleValue any     `json:"doubleValue,omitempty"`
	}
)

func encodeAttrs(attrs []Attr) []otlpKV {
	out := make([]otlpKV, 0, len(attrs))
	for _, a := range attrs {
		var v otlpValue
		switch x := a.Value.(type) {
		case string:
			v.StringValue = &x
		case bool:
			v.BoolValue = &x
		case int64:
			s := strconv.FormatInt(x, 10)
			v.IntValue = &s
		case int:
			s := strconv.Itoa(x)
			v.IntValue = &s
		case float64:
			switch {
			case math.IsNaN(x):
				v.DoubleValue = "NaN"
			case math.IsInf(x, 1):
				v.DoubleValue = "Infinity"
			case math.IsInf(x, -1):
				v.DoubleValue = "-Infinity"
			default:
				v.DoubleValue = x
			}
		default:
			s := fmt.Sprint(x)
			v.StringValue = &s
		}
		out = append(out, otlpKV{Key: a.Key, Value: v})
	}
	return out
}

func unixNano(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }

func (e *OTLPExporter) encode(spans []*SpanData) otlpRequest {
	out := make([]otlpSpan, 0, len(spans))
	for _, s := range spans {
		os := otlpSpan{
			TraceID: s.Context.TraceID.String(), SpanID: s.Context.SpanID.String(), TraceState: s.Context.TraceState,
			Flags: uint32(s.Context.Flags), Name: s.Name, Kind: int(s.Kind),
			StartTimeUnixNano: unixNano(s.Start), EndTimeUnixNano: unixNano(s.End),
			Attributes: encodeAttrs(s.Attrs), Status: otlpStatus{Code: int(s.Status), Message: s.StatusMessage},
		}
		if s.Parent.IsValid() {
			os.ParentSpanID = s.Parent.String()
		}
		out = append(out, os)
	}
	return otlpRequest{ResourceSpans: []otlpResourceSpans{{
		Resource:   otlpResource{Attributes: encodeAttrs(e.Resource)},
		ScopeSpans: []otlpScopeSpans{{Scope: otlpScope{Name: scopeName, Version: e.Version}, Spans: out}},
	}}}
}
