// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

// Observability hooks (Prometheus metrics and OpenTelemetry spans). The
// request pipeline in gateway.go calls only these:
//
//	handle(): r, finish := g.observeRequest(r, req); defer finish()
//	serve():  g.observeQueue(r.Context(), req, m, queued, err)
//	New():    the upstream HTTP transport is wrapped by instrumentTransport,
//	          which records every upstream attempt (CLIENT span, traceparent
//	          injection, attempt/failure/duration metrics) without code in serve().
//
// Spans never carry API keys, prompts, responses or upstream error bodies.

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
	"github.com/reallysec/rst-ai-fabric/internal/telemetry"
)

type obsKey struct{}

// reqObs is the per-request observability state carried in the context.
type reqObs struct {
	metrics   *Metrics
	tracer    *telemetry.Tracer
	req       *request
	attempts  atomic.Int32
	requested atomic.Pointer[string] // model name as requested, before fallback rewrites the log
}

func obsFrom(ctx context.Context) *reqObs {
	st, _ := ctx.Value(obsKey{}).(*reqObs)
	return st
}

// endpointLabel is the bounded endpoint label: chat, completions, embeddings,
// responses, rerank, score, messages, images/... or audio/...
func endpointLabel(ep endpoint) string {
	if ep.path == "/v1/chat/completions" {
		return "chat"
	}
	return strings.TrimPrefix(ep.path, "/v1/")
}

// operationName maps an endpoint to gen_ai.operation.name.
func operationName(ep endpoint) string {
	switch ep.path {
	case "/v1/chat/completions", "/v1/messages", "/v1/responses":
		return "chat"
	case "/v1/completions":
		return "text_completion"
	case "/v1/embeddings":
		return "embeddings"
	}
	return strings.TrimPrefix(ep.path, "/v1/") // rerank, score
}

func routeOf(r *http.Request) string {
	if p := r.Pattern; p != "" {
		if _, path, ok := strings.Cut(p, " "); ok {
			return path
		}
		return p
	}
	return r.URL.Path
}

// observeRequest starts request observation: it returns r with a context
// carrying the SERVER span (child of an incoming traceparent) and finish,
// which records metrics and ends the span from the final request log.
func (g *Gateway) observeRequest(r *http.Request, req *request) (*http.Request, func()) {
	start := time.Now()
	st := &reqObs{metrics: g.Metrics, tracer: g.Tracer, req: req}
	ctx := context.WithValue(r.Context(), obsKey{}, st)
	var span *telemetry.Span
	if g.Tracer != nil {
		route := routeOf(r)
		opts := []telemetry.StartOption{telemetry.WithStartTime(start), telemetry.WithAttributes(
			telemetry.String("http.request.method", r.Method),
			telemetry.String("http.route", route),
			telemetry.String("url.path", r.URL.Path),
			telemetry.String("gen_ai.operation.name", operationName(req.ep)),
			telemetry.String("fabric.request_id", req.log.RequestID),
			telemetry.String("fabric.project_id", req.log.ProjectID),
		)}
		if sc, ok := telemetry.Extract(r.Header); ok {
			opts = append(opts, telemetry.WithRemoteParent(sc))
		}
		ctx, span = g.Tracer.Start(ctx, r.Method+" "+route, telemetry.KindServer, opts...)
	}
	return r.WithContext(ctx), func() { g.finishRequest(st, span, start) }
}

// cachedModel resolves a name or alias from the catalog cache without
// touching the database.
func (c *Catalog) cachedModel(name string) *store.Model {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.models[name]
}

// metricModel is the bounded model label for a request.
func (g *Gateway) metricModel(req *request) string {
	if req.served != nil {
		return req.served.Name
	}
	if req.log.Model != "" {
		if m := g.Catalog.cachedModel(req.log.Model); m != nil {
			return m.Name
		}
	}
	return unknownModel
}

var errorCodeRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// errorCode classifies a finished request into a bounded error code, or ""
// on success. Gateway rejections log "<code>: <message>"; failures after an
// upstream answered are classified without looking at the upstream body.
func errorCode(l *store.RequestLog) string {
	if l.StatusCode > 0 && l.StatusCode < 400 && l.Error == nil {
		return ""
	}
	if l.Upstream != "" {
		if l.Error != nil {
			switch {
			case strings.HasPrefix(*l.Error, codeOutputBlocked+": "):
				return codeOutputBlocked
			case strings.HasPrefix(*l.Error, codeModerationUnavailable+": "):
				return codeModerationUnavailable
			case strings.HasPrefix(*l.Error, "client_closed: "): // while its reply was being moderated
				return "client_closed"
			case strings.HasPrefix(*l.Error, "client disconnected"):
				return "client_disconnected"
			case strings.HasPrefix(*l.Error, "stream interrupted"):
				return "stream_interrupted"
			case strings.HasPrefix(*l.Error, "upstream read failed"):
				return "upstream_read_failed"
			}
		}
		if l.StatusCode >= 400 {
			return "upstream_http_" + statusClass(l.StatusCode)
		}
		return "upstream_error"
	}
	if l.Error != nil {
		if code, _, ok := strings.Cut(*l.Error, ": "); ok && errorCodeRe.MatchString(code) {
			return code
		}
	}
	return "other"
}

// providerOf is a best-effort gen_ai.system for an upstream host.
// systemOf prefers the configured provider and falls back to the host name.
func systemOf(provider, host string, anthropic bool) string {
	switch provider {
	case "anthropic":
		return "anthropic"
	case "gemini":
		return "gcp.gemini"
	case "bedrock":
		return "aws.bedrock"
	case "azure":
		return "az.ai.openai"
	}
	return providerOf(host, anthropic)
}

func providerOf(host string, anthropic bool) string {
	h := strings.ToLower(host)
	switch {
	case strings.Contains(h, "openai.azure.com"):
		return "az.ai.openai"
	case strings.Contains(h, "openai.com"):
		return "openai"
	case strings.Contains(h, "anthropic.com"):
		return "anthropic"
	case strings.Contains(h, "deepseek.com"):
		return "deepseek"
	case strings.Contains(h, "googleapis.com"):
		return "gcp.gemini"
	case strings.Contains(h, "mistral.ai"):
		return "mistral_ai"
	case strings.Contains(h, "groq.com"):
		return "groq"
	case strings.Contains(h, "x.ai"):
		return "xai"
	case anthropic:
		return "anthropic"
	}
	return ""
}

func (g *Gateway) finishRequest(st *reqObs, span *telemetry.Span, start time.Time) {
	req := st.req
	l := &req.log
	model, ep, code := g.metricModel(req), endpointLabel(req.ep), errorCode(l)
	g.Metrics.observeRequest(l, model, ep, code, time.Since(start))
	if !span.IsRecording() {
		return
	}
	requested := l.Model
	if p := st.requested.Load(); p != nil {
		requested = *p
	}
	attrs := []telemetry.Attr{
		telemetry.Bool("fabric.stream", req.stream),
		telemetry.Int("fabric.queue_ms", l.QueueMS),
	}
	if l.StatusCode > 0 {
		attrs = append(attrs, telemetry.Int("http.response.status_code", l.StatusCode))
	}
	if requested != "" {
		attrs = append(attrs, telemetry.String("gen_ai.request.model", truncate(requested, 256)))
	}
	if n := outputLimit(req.body); n > 0 {
		attrs = append(attrs, telemetry.Int("gen_ai.request.max_tokens", n))
	}
	if req.served != nil {
		attrs = append(attrs,
			telemetry.String("gen_ai.response.model", req.served.Name),
			telemetry.Int("gen_ai.usage.input_tokens", req.tok.prompt),
			telemetry.Int("gen_ai.usage.output_tokens", req.tok.completion),
			telemetry.String("fabric.upstream", l.Upstream))
		if sys := g.systemOf(req); sys != "" {
			attrs = append(attrs, telemetry.String("gen_ai.system", sys), telemetry.String("gen_ai.provider.name", sys))
		}
	}
	if l.TTFTMS != nil {
		attrs = append(attrs, telemetry.Int("fabric.ttft_ms", *l.TTFTMS))
	}
	if code != "" {
		attrs = append(attrs, telemetry.String("error.type", code))
		// HTTP server convention: 4xx is the client's fault, not a span error;
		// a 2xx whose stream broke is.
		if l.StatusCode >= 500 || l.StatusCode < 400 {
			span.SetStatus(telemetry.StatusError, code)
		}
	}
	span.SetAttributes(attrs...)
	span.End()
}

// systemOf picks gen_ai.system for the served upstream: a known provider
// host, else "vllm" when the upstream exposes vLLM metrics.
func (g *Gateway) systemOf(req *request) string {
	if p := providerOf(req.log.Upstream, req.ep.anthropic); p != "" {
		return p
	}
	now := time.Now()
	for _, u := range req.served.Upstreams {
		if UpstreamHost(u.URL) == req.log.Upstream {
			if _, ok := g.Balancer.Stats(u.ID, now); ok {
				return "vllm"
			}
		}
	}
	return ""
}

// observeQueue records the wait for a model slot (metric and, when tracing,
// a backdated INTERNAL span).
func (g *Gateway) observeQueue(ctx context.Context, req *request, m *store.Model, queued time.Duration, err error) {
	g.Metrics.observeQueue(m.Name, endpointLabel(req.ep), queued)
	if m.MaxConcurrency > 0 && !isBatch(req.key) { // batch lines are meant to wait
		g.Signals.ObserveQueue(m.ID, queued, time.Now())
	}
	st := obsFrom(ctx)
	if st == nil {
		return
	}
	if st.requested.Load() == nil {
		name := req.log.Model
		st.requested.Store(&name)
	}
	if g.Tracer == nil || m.MaxConcurrency <= 0 {
		return
	}
	now := time.Now()
	_, span := g.Tracer.Start(ctx, "gateway.queue_wait", telemetry.KindInternal, telemetry.WithStartTime(now.Add(-queued)),
		telemetry.WithAttributes(
			telemetry.String("fabric.model", m.Name),
			telemetry.String("fabric.priority", req.key.Priority),
			telemetry.Int("fabric.model.max_concurrency", m.MaxConcurrency),
		))
	switch {
	case errors.Is(err, ErrQueueTimeout):
		span.SetStatus(telemetry.StatusError, "model_busy")
	case err != nil:
		span.SetAttributes(telemetry.String("error.type", "client_closed"))
	}
	span.EndAt(now)
}

// instrumentedTransport observes upstream calls made on behalf of a gateway
// request (identified by the request's context); other traffic such as health
// probes passes straight through.
type instrumentedTransport struct{ base http.RoundTripper }

func instrumentTransport(base http.RoundTripper) http.RoundTripper {
	return &instrumentedTransport{base: base}
}

func (t *instrumentedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	st := obsFrom(r.Context())
	if st == nil {
		return t.base.RoundTrip(r)
	}
	attempt := int(st.attempts.Add(1))
	host := r.URL.Host
	start := time.Now()

	var span *telemetry.Span
	if st.tracer != nil {
		op := operationName(st.req.ep)
		upModel := st.req.upModel // set by serve() before each attempt
		name := op
		if upModel != "" {
			name += " " + upModel
		}
		attrs := []telemetry.Attr{
			telemetry.String("http.request.method", r.Method),
			telemetry.String("server.address", r.URL.Hostname()),
			telemetry.String("url.path", r.URL.Path),
			telemetry.String("gen_ai.operation.name", op),
			telemetry.Int("fabric.attempt", attempt),
		}
		if p, err := strconv.Atoi(r.URL.Port()); err == nil {
			attrs = append(attrs, telemetry.Int("server.port", p))
		} else if r.URL.Scheme == "https" {
			attrs = append(attrs, telemetry.Int("server.port", 443))
		} else {
			attrs = append(attrs, telemetry.Int("server.port", 80))
		}
		if attempt > 1 {
			attrs = append(attrs, telemetry.Int("http.request.resend_count", attempt-1))
		}
		if upModel != "" {
			attrs = append(attrs, telemetry.String("gen_ai.request.model", upModel))
		}
		if sys := systemOf(st.req.upProvider, host, st.req.ep.anthropic); sys != "" {
			attrs = append(attrs, telemetry.String("gen_ai.system", sys))
		}
		var ctx context.Context
		ctx, span = st.tracer.Start(r.Context(), name, telemetry.KindClient, telemetry.WithAttributes(attrs...))
		if sc := span.Context(); sc.IsValid() {
			r = r.Clone(ctx) // RoundTrippers must not modify the caller's request
			telemetry.Inject(r.Header, sc)
		}
	}

	resp, err := t.base.RoundTrip(r)
	if err != nil {
		reason := "transport"
		if r.Context().Err() != nil {
			reason = "" // the client went away; not the upstream's fault
		}
		st.metrics.observeUpstream(host, "error", reason, time.Since(start))
		span.SetAttributes(telemetry.String("error.type", transportErrorType(err)))
		span.SetStatus(telemetry.StatusError, transportErrorType(err))
		span.End()
		return nil, err
	}
	status := resp.StatusCode
	span.SetAttributes(telemetry.Int("http.response.status_code", status))
	reason := ""
	switch {
	case status == http.StatusTooManyRequests:
		reason = "http_429"
	case status >= 500:
		reason = "http_5xx"
	}
	if status >= 400 {
		span.SetAttributes(telemetry.String("error.type", strconv.Itoa(status)))
		span.SetStatus(telemetry.StatusError, strconv.Itoa(status))
	}
	resp.Body = &observedBody{ReadCloser: resp.Body, end: func(readErr error) {
		st.metrics.observeUpstream(host, statusClass(status), reason, time.Since(start))
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			span.SetAttributes(telemetry.String("error.type", "body_read"))
			span.SetStatus(telemetry.StatusError, "body_read")
		}
		span.End()
	}}
	return resp, nil
}

// transportErrorType is a bounded description of a transport error (the
// error text can contain URLs with credentials in the query).
func transportErrorType(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	}
	var oe *net.OpError
	if errors.As(err, &oe) {
		return "connection_error"
	}
	return "transport_error"
}

// observedBody ends the upstream observation when the body is fully read or
// closed, so streamed responses are timed to their last byte.
type observedBody struct {
	io.ReadCloser
	once sync.Once
	end  func(error)
}

func (b *observedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.once.Do(func() { b.end(err) })
	}
	return n, err
}

func (b *observedBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(func() { b.end(nil) })
	return err
}
