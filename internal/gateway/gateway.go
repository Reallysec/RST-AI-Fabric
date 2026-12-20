// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package gateway is the OpenAI/Anthropic-compatible data plane in front of vLLM.
package gateway

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"github.com/reallysec/rst-ai-fabric/internal/telemetry"
)

const (
	maxRequestBody  = 32 << 20
	maxResponseBody = 64 << 20
	maxAttempts     = 3
)

type Gateway struct {
	Catalog      *Catalog
	Limiter      *Limiter
	Budgets      *Budgets
	Scheduler    *Scheduler
	Balancer     *Balancer
	Recorder     *Recorder
	Metrics      *Metrics
	HTTP         *http.Client
	QueueTimeout time.Duration
	Cache        *ResponseCache    // answers of models with caching on (respcache.go)
	Trusted      []*net.IPNet      // reverse proxies allowed to set X-Forwarded-For
	Tracer       *telemetry.Tracer // nil = tracing off (see observe.go)
	Nodes        NodeLister        // GPU nodes for /metrics (node and GPU gauges); nil = none
	MCP          *MCP              // nil = no MCP gateway (see mcp.go)
	Signals      Signals           // recent waits per model, for autoscaling (signals.go)
	// Wallet limits prepaid projects (nil = no limit). Set it before serving.
	Wallet Wallet
	// LicenseLapsed feeds fabric_license_valid; nil = never (calls do not depend on a license).
	LicenseLapsed func() bool

	safety atomic.Pointer[compiledSafety]
	batch  batchState // Files and Batch API (batches.go)
}

func New(c *Catalog, rec *Recorder, s *store.Store, queueTimeout time.Duration, trusted []*net.IPNet) *Gateway {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns = 1000
	tr.MaxIdleConnsPerHost = 500
	tr.ResponseHeaderTimeout = 10 * time.Minute // long prefill on big prompts
	tr.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return &Gateway{
		Catalog: c, Limiter: NewLimiter(), Budgets: NewBudgets(s), Scheduler: NewScheduler(), Balancer: NewBalancer(),
		Recorder: rec, Metrics: NewMetrics(), HTTP: adapter.NewClient(instrumentTransport(tr)),
		QueueTimeout: queueTimeout, Trusted: trusted, Cache: NewResponseCache(),
		batch: batchState{http: newBatchClient(tr)},
	}
}

type endpoint struct {
	path      string
	chat      bool // supports max_tokens and stream usage injection
	anthropic bool
	// responses: OpenAI Responses API, served as a chat completion (responses.go)
	responses bool
	media     string // "image" | "audio" | "video": priced per image, call or video (media.go)
	upload    bool   // takes files as multipart/form-data (media_form.go)
}

var endpoints = []endpoint{
	{path: "/v1/chat/completions", chat: true},
	{path: "/v1/completions", chat: true},
	{path: "/v1/embeddings"},
	{path: "/v1/rerank"},
	{path: "/v1/score"},
	{path: "/v1/messages", chat: true, anthropic: true},
	{path: "/v1/responses", chat: true, responses: true},
	{path: "/v1/images/generations", media: mediaImage},
	{path: "/v1/images/edits", media: mediaImage, upload: true},
	{path: "/v1/audio/transcriptions", media: mediaAudio, upload: true},
	{path: "/v1/audio/translations", media: mediaAudio, upload: true},
	{path: "/v1/audio/speech", media: mediaAudio},
	{path: "/v1/videos", media: mediaVideo, upload: true}, // video.go
}

// Register mounts the client-facing routes on mux.
func (g *Gateway) Register(mux *http.ServeMux) {
	for _, ep := range endpoints {
		ep := ep
		mux.HandleFunc("POST "+ep.path, func(w http.ResponseWriter, r *http.Request) { g.proxy(w, r, ep) })
	}
	mux.HandleFunc("POST /v1/messages/count_tokens", g.countTokens)
	mux.HandleFunc("GET /v1/models", g.listModels)
	g.registerBatches(mux) // batches.go
	g.registerVideos(mux)  // video.go
	mux.HandleFunc("/v1/", noRoute)
	g.registerMCP(mux) // mcp.go
}

// noRoute answers /v1 paths the gateway does not serve with a JSON error in the
// client's format, instead of letting them fall through to the console's HTML:
// SDKs need a clean 404 to fall back.
func noRoute(w http.ResponseWriter, r *http.Request) {
	anthropic := strings.HasPrefix(r.URL.Path, "/v1/messages")
	known := r.URL.Path == "/v1/models" || r.URL.Path == "/v1/messages/count_tokens" || batchPathRE.MatchString(r.URL.Path) || videoPathRE.MatchString(r.URL.Path)
	for _, ep := range endpoints {
		known = known || r.URL.Path == ep.path
	}
	if known {
		writeError(w, anthropic, http.StatusMethodNotAllowed, "invalid_request_error", "method_not_allowed",
			fmt.Sprintf("%s is not supported on %s", r.Method, r.URL.Path))
		return
	}
	writeError(w, anthropic, http.StatusNotFound, "invalid_request_error", "endpoint_not_found",
		fmt.Sprintf("%s %s is not served by this gateway", r.Method, truncate(r.URL.Path, 100)))
}

// Run starts background maintenance (limiter/budget sweeps, upstream probing).
func (g *Gateway) Run(ctx context.Context) {
	go g.Balancer.Probe(ctx, g.Catalog, adapter.NewClient(g.HTTP.Transport))
	go g.Balancer.Scrape(ctx, g.Catalog, adapter.NewClient(g.HTTP.Transport))
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			g.Limiter.Sweep(now)
			g.Budgets.Sweep(now)
			g.Cache.Sweep(now)
			g.Catalog.sweep(now)
		}
	}
}

// HashKey is how API key secrets are stored and looked up.
func HashKey(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func writeError(w http.ResponseWriter, anthropic bool, status int, typ, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if anthropic {
		atype := map[int]string{401: "authentication_error", 403: "permission_error", 404: "not_found_error",
			413: "request_too_large", 429: "rate_limit_error", 502: "api_error", 503: "overloaded_error"}[status]
		if atype == "" {
			atype = "invalid_request_error"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]any{"type": atype, "message": code + ": " + msg}})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": msg, "type": typ, "code": code}})
}

func apiKeyFrom(r *http.Request) string {
	if s, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(r.Header.Get("x-api-key"))
}

// lookupKey resolves the caller's key; invalid keys are answered here and not logged.
func (g *Gateway) lookupKey(w http.ResponseWriter, r *http.Request, anthropic bool) *store.APIKey {
	secret := apiKeyFrom(r)
	if secret == "" {
		writeError(w, anthropic, http.StatusUnauthorized, "invalid_request_error", "invalid_api_key", "missing API key")
		return nil
	}
	k, err := g.Catalog.KeyByHash(r.Context(), HashKey(secret))
	if err != nil {
		slog.Error("key lookup", "err", err)
		writeError(w, anthropic, http.StatusInternalServerError, "server_error", "internal", "internal error")
		return nil
	}
	if k == nil {
		writeError(w, anthropic, http.StatusUnauthorized, "invalid_request_error", "invalid_api_key", "invalid API key")
	}
	return k
}

// keyDenial checks key state that doesn't depend on the request body.
func (g *Gateway) keyDenial(k *store.APIKey, ip string, now time.Time) (int, string, string, string) {
	switch {
	case k.Status != "active":
		return 401, "invalid_request_error", "key_disabled", "API key is disabled"
	case k.ExpiresAt != nil && now.After(*k.ExpiresAt):
		return 401, "invalid_request_error", "key_expired", "API key has expired"
	case len(k.IPAllowlist) > 0 && !ipAllowed(ip, k.IPAllowlist):
		return 403, "permission_error", "ip_not_allowed", "client IP " + ip + " is not allowed for this API key"
	case k.TokenQuota > 0 && k.TokensUsed >= k.TokenQuota:
		return 429, "insufficient_quota", "insufficient_quota", "token quota exhausted"
	}
	return 0, "", "", ""
}

func modelAllowed(k *store.APIKey, requested string, m *store.Model) bool {
	return len(k.Models) == 0 || slices.Contains(k.Models, requested) || slices.Contains(k.Models, m.Name)
}

func (g *Gateway) listModels(w http.ResponseWriter, r *http.Request) {
	k := g.lookupKey(w, r, false)
	if k == nil {
		return
	}
	if status, typ, code, msg := g.keyDenial(k, g.clientIP(r), time.Now()); status != 0 {
		writeError(w, false, status, typ, code, msg)
		return
	}
	models, err := g.Catalog.Models(r.Context())
	if err != nil {
		writeError(w, false, http.StatusInternalServerError, "server_error", "internal", "internal error")
		return
	}
	data := []map[string]any{}
	for _, m := range models {
		for _, name := range append([]string{m.Name}, m.Aliases...) {
			if modelAllowed(k, name, m) {
				data = append(data, map[string]any{"id": name, "object": "model", "created": m.CreatedAt.Unix(), "owned_by": "rst-ai-fabric"})
			}
		}
	}
	slices.SortFunc(data, func(a, b map[string]any) int { return strings.Compare(a["id"].(string), b["id"].(string)) })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
}

// usage normalises OpenAI, Anthropic and rerank usage objects.
type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	// Anthropic prompt caching: billed input outside input_tokens.
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

func (u usage) prompt() int {
	switch {
	case u.PromptTokens > 0:
		return u.PromptTokens
	case u.InputTokens+u.CacheCreationInputTokens+u.CacheReadInputTokens > 0:
		return u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
	case u.TotalTokens > 0:
		return max(0, u.TotalTokens-u.completion())
	}
	return 0
}

func (u usage) completion() int {
	if u.CompletionTokens > 0 {
		return u.CompletionTokens
	}
	return u.OutputTokens
}

type tokens struct{ prompt, completion int }

// merge keeps the largest values seen (streams report cumulative usage).
func (t *tokens) merge(u *usage) bool {
	if u == nil {
		return false
	}
	t.prompt = max(t.prompt, u.prompt())
	t.completion = max(t.completion, u.completion())
	return true
}

// request carries per-request state through the proxy pipeline.
type request struct {
	modelStart time.Time // when the serving model got the request, after any other model was tried

	ep       endpoint
	key      *store.APIKey
	body     map[string]any
	stream   bool
	log      store.RequestLog
	tok      tokens
	gotUsage bool
	served   *store.Model
	capture  *capture
	// promptBytes is the request size, used to estimate prompt tokens when an
	// interrupted stream never delivered usage.
	promptBytes int
	// release frees the prepaid reservation once the actual cost is charged.
	release func()
	// freeSlot gives back the model slot and the upstream's in-flight count as
	// soon as the model's work is done (screenReply); calling it again is harmless.
	freeSlot func()
	// reached: an upstream was connected to. While none can be, a failure says
	// nothing about the request (batchRecorder.state).
	reached bool
	// upID, upModel and upProvider describe the upstream currently being tried.
	upID, upModel, upProvider string
	held                      *heldResponse // upstream error kept back for routing (routing.go)

	form  *mediaForm // multipart upload, nil for JSON requests (media_form.go)
	units int        // images or audio calls charged at RequestPrice (media.go)
	abort bool       // cut the connection: the response is incomplete (media_relay.go)
	cache cacheState // response cache bookkeeping (respcache.go)
}

func (g *Gateway) proxy(w http.ResponseWriter, r *http.Request, ep endpoint) {
	k := g.lookupKey(w, r, ep.anthropic)
	if k == nil {
		return
	}
	g.handle(w, r, ep, k)
}

// PlaygroundKeyID identifies console playground traffic in logs and usage.
const PlaygroundKeyID = "playground"

// ServePlayground runs a chat completion for an authenticated console admin
// through the normal pipeline, under an unlimited synthetic key.
func (g *Gateway) ServePlayground(w http.ResponseWriter, r *http.Request) {
	g.ServePlaygroundEndpoint(w, r, "/v1/chat/completions")
}

// playgroundPaths are the endpoints the console playground may call.
var playgroundPaths = []string{"/v1/chat/completions", "/v1/embeddings", "/v1/rerank",
	"/v1/images/generations", "/v1/audio/speech", "/v1/audio/transcriptions"}

// ServePlaygroundEndpoint is ServePlayground for another endpoint of the
// playground (path is its /v1 path), under the same synthetic key.
func (g *Gateway) ServePlaygroundEndpoint(w http.ResponseWriter, r *http.Request, path string) {
	i := slices.IndexFunc(endpoints, func(ep endpoint) bool { return ep.path == path })
	if i < 0 || !slices.Contains(playgroundPaths, path) {
		writeError(w, false, http.StatusNotFound, "invalid_request_error", "endpoint_not_found", path+" is not available in the playground")
		return
	}
	k := &store.APIKey{ID: PlaygroundKeyID, Name: "控制台体验", ProjectID: store.DefaultProjectID, Status: "active", Priority: "normal"}
	g.handle(w, r, endpoints[i], k)
}

func (g *Gateway) handle(w http.ResponseWriter, r *http.Request, ep endpoint, k *store.APIKey) {
	start := time.Now()
	ip := g.clientIP(r)
	req := &request{ep: ep, key: k, log: store.RequestLog{CreatedAt: start.UTC(), KeyID: k.ID, ProjectID: k.ProjectID, ClientIP: ip}}
	req.log.RequestID = newRequestID()
	if br, ok := w.(*batchRecorder); ok {
		br.req = req // batch_worker.go
	} else {
		dw := newDeadlineWriter(w)
		defer dw.done()
		w = dw
	}
	req.cache.gen = g.Cache.generation()
	w.Header().Set("X-Request-Id", req.log.RequestID)
	var rw *responsesWriter
	if ep.responses { // the chat completion is turned into a Response on the way out
		rw = &responsesWriter{ResponseWriter: w}
		w = rw
		defer rw.finish()
	}
	r, finishObs := g.observeRequest(r, req) // metrics + tracing (observe.go); runs after the log is final
	defer finishObs()
	defer func() {
		l := &req.log
		l.PromptTokens, l.CompletionTokens = req.tok.prompt, req.tok.completion
		l.LatencyMS = int(time.Since(start).Milliseconds())
		if req.served != nil {
			l.Model = req.served.Name
			l.Cost = req.cost()
		}
		if req.capture != nil {
			l.Content = &store.Content{Request: req.capture.request, Response: g.piiLog(req.capture.response.String()), Truncated: req.capture.truncated}
		}
		g.Recorder.Record(*l)
	}()
	reject := func(status int, typ, code, msg string) {
		req.log.StatusCode = status
		e := code + ": " + msg
		req.log.Error = &e
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "1")
		}
		writeError(w, ep.anthropic, status, typ, code, msg)
	}

	if status, typ, code, msg := g.keyDenial(k, ip, start); status != 0 {
		reject(status, typ, code, msg)
		return
	}

	// Budgets, balance and rate limits are checked before the body is read, so
	// an exhausted or throttled key can't make the gateway buffer large bodies.
	pb, err := g.Catalog.ProjectBudget(r.Context(), k.ProjectID)
	prepaid := pb.Prepaid && g.Prepaid()
	if err == nil {
		var why string
		if why, err = g.Budgets.Exceeded(r.Context(), "key_id", k.ID, k.DailyTokenLimit, k.MonthlyTokenLimit, start); err == nil && why == "" {
			why, err = g.Budgets.Exceeded(r.Context(), "project_id", k.ProjectID, pb.Daily, pb.Monthly, start)
		}
		if why != "" {
			reject(http.StatusTooManyRequests, "insufficient_quota", "budget_exceeded", why)
			return
		}
		if err == nil && prepaid {
			var left float64
			if left, err = g.Wallet.Left(r.Context(), k.ProjectID, start); err == nil && left <= 0 {
				reject(http.StatusPaymentRequired, "insufficient_quota", "insufficient_balance", "prepaid balance exhausted, please recharge")
				return
			}
		}
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "budget check", "err", err)
		reject(http.StatusInternalServerError, "server_error", "internal", "internal error")
		return
	}

	if d := g.Limiter.Acquire(limiterID(k), k.RPMLimit, k.TPMLimit, k.MaxConcurrency, start); d != DenyNone {
		msg := map[Denial]string{DenyRPM: "requests per minute limit reached", DenyTPM: "tokens per minute limit reached", DenyConcurrency: "concurrency limit reached"}[d]
		reject(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_"+string(d), msg)
		return
	}
	defer func() {
		n := req.tok.prompt + req.tok.completion
		now := time.Now()
		g.Limiter.Release(limiterID(k), n, now)
		g.Budgets.Add(k.ID, k.ProjectID, n, now)
		if req.served != nil && g.Wallet != nil {
			g.Wallet.Spend(k.ProjectID, req.cost())
		}
		if req.release != nil { // after Spend, so the cost is never uncounted
			req.release()
		}
	}()

	if ep.upload { // files go to req.form, r.Body becomes the text fields as JSON
		if status, code, msg := g.readForm(w, r, req); status != 0 {
			reject(status, "invalid_request_error", code, msg)
			return
		}
		defer req.form.free()
	}
	raw, err := readBody(w, r)
	if err != nil {
		status, code, msg := bodyError(err)
		reject(status, "invalid_request_error", code, msg)
		return
	}
	free, err := holdJSON(k.ProjectID, raw)
	switch {
	case errors.Is(err, errJSONTooComplex):
		reject(http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large", err.Error())
		return
	case err != nil:
		reject(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_concurrency", err.Error()+", retry later")
		return
	}
	defer free()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep numeric params byte-faithful
	if err := dec.Decode(&req.body); err != nil || req.body == nil {
		reject(http.StatusBadRequest, "invalid_request_error", "invalid_json", "request body must be a JSON object")
		return
	}
	requested, _ := req.body["model"].(string)
	req.log.Model = requested
	// Anything other than an explicit false streams (vLLM coerces "true", 1, ...),
	// so normalise it and make sure usage is reported.
	if v, ok := req.body["stream"]; ok && v != nil && v != false {
		req.stream = true
		req.body["stream"] = true
	}
	req.log.Stream = req.stream
	req.promptBytes = len(raw)
	if rw != nil {
		chat, err := adapter.ResponsesToChat(req.body)
		if err != nil {
			reject(http.StatusBadRequest, "invalid_request_error", "unsupported_parameter", err.Error())
			return
		}
		rw.req, req.body = req.body, chat
	}
	if ep.anthropic {
		delete(req.body, "max_completion_tokens") // not a field of this API: it must not stand in for max_tokens
	} else if req.form == nil && (ep.chat || ep.media == mediaImage) {
		// Some servers read "100" or true as a number too; it must count here as well.
		for _, f := range []string{"n", "best_of"} {
			if v := req.body[f]; v != nil {
				if s, _ := v.(string); reCount.MatchString(s) {
					req.body[f] = json.Number(s)
				} else if _, ok := v.(json.Number); !ok {
					reject(http.StatusBadRequest, "invalid_request_error", "invalid_parameter", f+" must be an integer")
					return
				}
			}
		}
	}

	// Content safety (guard.go), before capture: logs never hold raw PII.
	screened := req.screenedBody() // the request's text (media.go)
	scr := g.ScreenBody(r.Context(), k.ProjectID, requested, screened)
	req.note(scr.Notes...)
	if scr.PIIMasked > 0 {
		w.Header().Set("X-PII-Masked", strconv.Itoa(scr.PIIMasked))
	}
	if scr.Blocked() {
		reject(scr.Status, scr.Type, scr.Code, scr.Reason)
		return
	}
	req.applyScreened(screened)
	if pb.RecordContent {
		req.capture = newCapture(req.recordable()) // after content-safety masking: retain what the model received
	}

	m, err := g.Catalog.Model(r.Context(), requested)
	if err != nil {
		reject(http.StatusInternalServerError, "server_error", "internal", "internal error")
		return
	}
	if m == nil {
		reject(http.StatusNotFound, "invalid_request_error", "model_not_found", fmt.Sprintf("model %q does not exist", truncate(requested, 100)))
		return
	}
	if !modelAllowed(k, requested, m) {
		reject(http.StatusForbidden, "permission_error", "model_not_allowed", fmt.Sprintf("this API key cannot access model %q", requested))
		return
	}

	gen := 1
	if ep.chat && !ep.anthropic { // Anthropic Messages has no n / best_of
		gen = completions(req.body, ep.path)
	}
	if ep.chat && k.MaxTokensCap > 0 && !capMaxTokens(req.body, k.MaxTokensCap, gen) {
		reject(http.StatusBadRequest, "invalid_request_error", "max_tokens_cap_exceeded", fmt.Sprintf(
			"this API key allows at most %d output tokens per request, too few for %d completions (n / best_of / prompts)", k.MaxTokensCap, gen))
		return
	}
	if prepaid {
		units := requestedUnits(ep, req.body)
		estimate := estimateCost(m, req.promptBytes, outputLimit(req.body), max(gen, units)) + float64(units)*m.RequestPrice
		release, ok := g.Wallet.Reserve(k.ProjectID, estimate)
		if !ok {
			reject(http.StatusPaymentRequired, "insufficient_quota", "insufficient_balance", "prepaid balance is held by in-flight requests or exhausted, please recharge")
			return
		}
		req.release = release
	}
	if ep.chat && req.stream && !ep.anthropic {
		so, _ := req.body["stream_options"].(map[string]any)
		if so == nil {
			so = map[string]any{}
		}
		so["include_usage"] = true // needed for metering
		req.body["stream_options"] = so
	}

	// Answer from the response cache, or record the reply for it (respcache.go).
	w, saveReply, hit := g.useCache(w, r, req, m)
	if hit {
		return
	}
	defer saveReply()

	// Serve from the model, or from its long-context / fallback models (routing.go).
	if status, typ, code, msg := g.route(w, r, req, m); status != 0 {
		reject(status, typ, code, msg)
	}
	if req.abort {
		panic(http.ErrAbortHandler) // the deferred metering still runs; the server closes the connection
	}
}

// serve queues for a slot on m and tries its upstreams. A non-zero status
// means nothing was written to the client and the caller may fall back.
func (g *Gateway) serve(w http.ResponseWriter, r *http.Request, req *request, m *store.Model) (int, string, string, string) {
	upstreams := supportedUpstreams(m.Upstreams, req.ep.upstreamPath())
	if len(upstreams) == 0 && len(m.Upstreams) > 0 {
		return http.StatusBadRequest, "invalid_request_error", "unsupported_endpoint", fmt.Sprintf("model %q does not support %s (upstream provider)", m.Name, req.ep.path)
	}
	// Model request options (options.go), checked before taking a queue slot.
	if kind := cmp.Or(deniedInput(m, req.body), deniedUpload(m, req)); kind != "" {
		return http.StatusBadRequest, "invalid_request_error", "unsupported_input", fmt.Sprintf("model %q does not accept %s input", m.Name, kind)
	}
	if req.ep.chat && m.MaxTokensCap > 0 {
		body, gen := maps.Clone(req.body), 1
		if !req.ep.anthropic {
			gen = completions(body, req.ep.path)
		}
		if !capMaxTokens(body, m.MaxTokensCap, gen) {
			return http.StatusBadRequest, "invalid_request_error", "max_tokens_cap_exceeded", fmt.Sprintf(
				"model %q allows at most %d output tokens per request, too few for %d completions (n / best_of / prompts)", m.Name, m.MaxTokensCap, gen)
		}
		orig := req.body // the cap is this model's: a fallback model gets the request as sent
		req.body = body
		defer func() { req.body = orig }()
	}
	req.modelStart = time.Now()
	release, queued, err := g.Scheduler.Acquire(r.Context(), m.ID, m.MaxConcurrency, PriorityValue(req.key.Priority), g.queueTimeout(req.key))
	req.log.QueueMS += int(queued.Milliseconds())
	g.observeQueue(r.Context(), req, m, queued, err) // observe.go
	if err != nil {
		if errors.Is(err, ErrQueueTimeout) {
			return http.StatusTooManyRequests, "rate_limit_error", "model_busy", fmt.Sprintf("model %q is at capacity, retry later", m.Name)
		}
		return 499, "invalid_request_error", "client_closed", "client closed the request"
	}
	defer release()

	if m.PriorityScheduling && req.ep.media == "" {
		req.body["priority"] = map[string]int{"high": -1, "normal": 0, "low": 1, priorityBatch: 2}[req.key.Priority] // vLLM: lower runs first
	} else {
		delete(req.body, "priority") // fcfs vLLM rejects non-zero priority; tenants can't self-escalate
	}

	tried := map[string]bool{}
	var affinity uint64
	if req.ep.chat && len(upstreams) > 1 {
		affinity = prefixKey(req.body)
	}
	var lastErr string
	for attempt := 0; attempt < maxAttempts; attempt++ {
		u, done, ok := g.Balancer.PickAffine(upstreams, tried, time.Now(), affinity)
		if !ok {
			break
		}
		tried[u.ID] = true
		// Provider-specific URL, auth and body (format conversion when the
		// client and upstream speak different APIs): see provider.go.
		req.upID, req.upModel, req.upProvider = u.ID, u.UpstreamModel, u.Provider // read by the upstream span (observe.go)
		call, err := prepareCall(m, u, req, r.Header)
		var up *http.Request
		if err == nil {
			up, err = req.upstreamRequest(r.Context(), call)
		}
		if errors.Is(err, adapter.ErrImageURL) {
			done()
			return http.StatusBadRequest, "invalid_request_error", "image_url_unsupported", err.Error()
		}
		if err != nil {
			done()
			req.reached = true // it would fail the same way on any day
			lastErr = err.Error()
			continue
		}
		up.Header = call.Header
		var sent atomic.Bool // the upstream has the whole request
		up = up.WithContext(httptrace.WithClientTrace(up.Context(), &httptrace.ClientTrace{
			WroteRequest: func(i httptrace.WroteRequestInfo) { sent.Store(i.Err == nil) }}))
		resp, err := g.client(req.key).Do(up)
		req.reached = req.reached || !isDialError(err)
		if err != nil {
			done()
			if r.Context().Err() != nil {
				// Batch lines are cut off by a restart too, and run again after it.
				if sent.Load() && req.ep.media == "" && !isBatch(req.key) {
					// The model may have been reading the prompt: charge it as for a
					// stream that was cut off, or hanging up early would be free.
					req.served, req.log.Upstream = m, UpstreamHost(u.URL)
					req.tok.prompt = req.promptBytes / 3
				}
				return 499, "invalid_request_error", "client_closed", "client closed the request"
			}
			if !isBatch(req.key) || !isHeaderTimeout(err) { // a long batch line says nothing about the upstream
				g.Balancer.MarkFailed(u.ID, time.Now())
			}
			lastErr = err.Error()
			slog.WarnContext(r.Context(), "upstream failed", "model", m.Name, "upstream", UpstreamHost(u.URL), "err", err)
			continue
		}
		if resp.StatusCode/100 == 3 { // to another server, see adapter.NewClient
			resp.Body.Close()
			done()
			lastErr = "upstream redirects to " + UpstreamHost(resp.Header.Get("Location")) + ": enter that address as the upstream if it is right"
			continue
		}
		switch {
		case resp.StatusCode < 500:
			g.Balancer.MarkOK(u.ID)
		case resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504:
			// Unavailable or overloaded: route around it until the probe or a
			// later request finds it answering (ejected upstreams stay the last resort).
			g.Balancer.MarkFailed(u.ID, time.Now())
		}
		// 502-504 are retried on the model's other upstreams (and end as
		// upstream_unavailable). A 500 may be the request's own fault: it is
		// retried only while another upstream is left, otherwise relayed or held
		// for a fallback model as before, and it does not eject the upstream.
		unavailable := resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504
		if (unavailable || resp.StatusCode == 500 && untried(upstreams, tried)) && attempt < maxAttempts-1 {
			resp.Body.Close()
			done()
			lastErr = fmt.Sprintf("upstream returned %d", resp.StatusCode)
			continue
		}
		if code, held := holdRoutable(req, resp, m, u.URL, call.Response); held { // another model may answer instead
			resp.Body.Close()
			done()
			return resp.StatusCode, "server_error", code, "upstream returned an error"
		}
		req.served = m
		req.log.Upstream = UpstreamHost(u.URL)
		call.Unframe(resp)
		req.cache.watchFinish(resp, u.Provider)
		req.freeSlot = func() { done(); release() }
		call.Response(resp) // into the client's format; no-op for passthrough
		g.relay(w, resp, req)
		resp.Body.Close()
		done()
		return 0, "", "", ""
	}
	if lastErr == "" {
		lastErr = "no enabled upstream"
	}
	// Details (addresses, errors) go to the server log, not to the client.
	slog.WarnContext(r.Context(), "all upstreams failed", "model", m.Name, "last_error", lastErr)
	return http.StatusBadGateway, "server_error", "upstream_unavailable", "upstream model server is unavailable"
}

// untried reports whether an enabled upstream has not been tried yet.
func untried(ups []store.Upstream, tried map[string]bool) bool {
	for _, u := range ups {
		if u.Routable() && !tried[u.ID] {
			return true
		}
	}
	return false
}

func (g *Gateway) relay(w http.ResponseWriter, resp *http.Response, req *request) {
	start := req.log.CreatedAt
	req.log.StatusCode = resp.StatusCode
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		msg := truncate(string(b), 500)
		req.log.Error = &msg
		if !isErrorJSON(b) {
			// HTML proxy pages and plain text can carry internal hostnames and
			// mean nothing to an API client: answer with the gateway's own error.
			writeError(w, req.ep.anthropic, resp.StatusCode, "server_error", "upstream_error",
				fmt.Sprintf("upstream returned HTTP %d", resp.StatusCode))
			return
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			// About the gateway's credentials, not the caller's: the details are in the log.
			writeError(w, req.ep.anthropic, resp.StatusCode, "server_error", "upstream_error",
				fmt.Sprintf("the model server refused the gateway's credentials (HTTP %d), contact the administrator", resp.StatusCode))
			return
		}
		// Error JSON (vLLM's context-length errors and the like) is relayed as
		// is: clients act on its message.
		copyHeaders(w, resp)
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(b)
		return
	}
	if req.ep.media == mediaVideo {
		g.relayVideo(w, resp, req)
		return
	}
	if req.ep.media != "" {
		g.relayMedia(w, resp, req)
		return
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		resp.Body = g.screenStream(req, resp.Body)
		g.pipeStream(w, resp, start, req)
		return
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if err != nil {
		msg := "upstream read failed: " + err.Error()
		req.log.Error = &msg
		req.log.StatusCode = http.StatusBadGateway
		// The upstream has already done the prompt work: bill the same prompt
		// estimate an interrupted stream gets, so a cancelled call is not free.
		if req.tok.prompt == 0 {
			req.tok.prompt = req.promptBytes / 3
		}
		writeError(w, req.ep.anthropic, http.StatusBadGateway, "server_error", "upstream_error", "upstream read failed")
		return
	}
	var parsed struct {
		Usage *usage `json:"usage"`
	}
	if json.Unmarshal(b, &parsed) == nil {
		req.gotUsage = req.tok.merge(parsed.Usage)
	}
	b, ok := g.screenReply(w, resp, req, b) // after metering: a blocked reply was still generated
	if !ok {
		return
	}
	req.capture.add(string(b))
	copyHeaders(w, resp)
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(b)
}

// pipeStream relays SSE line by line, recording TTFT and usage chunks
// (OpenAI final usage chunk; Anthropic message_start / message_delta).
func (g *Gateway) pipeStream(w http.ResponseWriter, resp *http.Response, start time.Time, req *request) {
	copyHeaders(w, resp)
	w.Header().Del("Content-Length")
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	rd := bufio.NewReaderSize(resp.Body, 64<<10)
	chunks := 0
	for {
		line, err := adapter.ReadLine(rd)
		if len(line) > 0 {
			if data, ok := sseData(line); ok && !bytes.HasPrefix(data, []byte("[DONE]")) {
				if chunks == 0 {
					ttft := int(time.Since(start).Milliseconds())
					req.log.TTFTMS = &ttft
					g.observeFirstToken(req)
				}
				chunks++
				req.capture.addChunk(data)
				if bytes.Contains(data, []byte(`"usage"`)) {
					var c struct {
						Usage   *usage `json:"usage"`
						Message *struct {
							Usage *usage `json:"usage"`
						} `json:"message"`
					}
					if json.Unmarshal(data, &c) == nil {
						// Only top-level usage is final: OpenAI's usage chunk or
						// Anthropic's message_delta. message_start (message.usage)
						// carries the prompt and a placeholder output count, so a
						// stream cut after it still gets its output estimated.
						if req.tok.merge(c.Usage) {
							req.gotUsage = true
						}
						if c.Message != nil {
							req.tok.merge(c.Message.Usage)
						}
					}
				}
			}
			if _, werr := w.Write(line); werr != nil {
				msg := "client disconnected"
				req.log.Error = &msg
				break
			}
			if line[len(line)-1] == '\n' && flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && req.log.Error == nil {
				msg := "stream interrupted: " + err.Error()
				// The upstream request carries the client's context: a read
				// that failed because the client went away is not an upstream fault.
				if resp.Request != nil && resp.Request.Context().Err() != nil {
					msg = "client disconnected"
				}
				req.log.Error = &msg
			}
			break
		}
	}
	if !req.gotUsage {
		// Interrupted stream: vLLM emits ~one token per chunk, and the prompt is
		// estimated from the request size (~3 bytes per token, conservative for CJK).
		req.tok.completion = max(req.tok.completion, chunks)
	}
	if req.tok.prompt == 0 {
		// No prompt count at all (a translated stream that ended without a
		// usage chunk reports input 0); a count from message_start is kept.
		req.tok.prompt = req.promptBytes / 3
	}
}

// capMaxTokens clamps the request's output token limit, setting it when
// absent. cap bounds the whole request, so each of its completions gets
// cap / completions; false (body untouched) when that is below one token.
func capMaxTokens(body map[string]any, cap, completions int) bool {
	cap /= max(completions, 1)
	if cap < 1 {
		return false
	}
	found := false
	for _, f := range []string{"max_tokens", "max_completion_tokens"} {
		v, ok := body[f]
		if !ok || v == nil {
			continue
		}
		found = true
		if n, ok := v.(json.Number); ok {
			// 0 and negative numbers mean "no limit" to some servers. Only a bare
			// prompt with echo asks for no output.
			echo := f == "max_tokens" && body["echo"] == true && body["prompt"] != nil
			if i, err := n.Int64(); err == nil && i <= int64(cap) && (i > 0 || i == 0 && echo) {
				continue
			}
		}
		body[f] = cap
	}
	if !found {
		body["max_tokens"] = cap
	}
	return true
}

// readBody reads a JSON request body. The client gets as long as for an upload:
// one that stalls must not hold the key's concurrency slot for good.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(uploadTimeout))
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err == nil {
		_ = rc.SetReadDeadline(time.Time{})
	}
	return raw, err
}

// bodyError is the answer to a body readBody could not read.
func bodyError(err error) (status int, code, msg string) {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return http.StatusRequestTimeout, "request_timeout", "the request body was not received in time"
	}
	return http.StatusRequestEntityTooLarge, "body_too_large", "request body too large"
}

// reCount: a count some clients send as a string.
var reCount = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})$`)

func copyHeaders(w http.ResponseWriter, resp *http.Response) {
	for _, h := range []string{"Content-Type", "Cache-Control"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
}

// sseData returns the value of an SSE "data:" line. Per the SSE spec a single
// space after the colon is optional and not part of the value.
func sseData(line []byte) ([]byte, bool) {
	data, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok {
		return nil, false
	}
	return bytes.TrimPrefix(data, []byte(" ")), true
}

// isErrorJSON reports whether an upstream error body is a JSON object with an
// error message (OpenAI/vLLM "error" or "message", FastAPI "detail").
func isErrorJSON(b []byte) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return false
	}
	for _, k := range []string{"error", "message", "detail"} {
		if v, ok := m[k]; ok && string(v) != "null" {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
