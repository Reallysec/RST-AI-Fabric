// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/promtext"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Response cache, off unless an admin turns it on for a model.
//
// handle() calls useCache right before route(): key checks, limits, budgets
// and input screening have already run, on a hit as on any request. A miss
// puts a recorder between the pipeline and the client, so what is stored is
// what the client got, after output screening. For /v1/responses that is the
// chat completion before responsesWriter converts it, and a hit is converted
// again the same way.
//
// Entries are separated by everything that can change the answer (requestKey):
// project, endpoint, streaming or not, the model's whole configuration, and
// the request body as it goes to the model, i.e. after masking and after the
// key's output cap. A streamed answer never serves a non-streaming request or
// the other way round.
//
// Not cached, because a repeated answer would be wrong or unwanted
// (cacheable): requests with tools or a live search, several completions per
// request, a temperature above 1, playground traffic. Only complete answers
// are stored (storeReply): the model ended by itself, no error, no tool call,
// not from a fallback model.
//
// The cache lives in memory, so a restart empties it.

const (
	cacheMaxBytes   = 256 << 20
	cacheMaxEntries = 20000
	cacheMaxReply   = 2 << 20 // larger answers are not stored
	// cacheEntryOverhead is the bookkeeping counted for each entry.
	cacheEntryOverhead = 512

	cacheHeader      = "X-Fabric-Cache"
	cacheHit         = "hit"
	cacheRewordedHit = "reworded-hit"
	cacheMiss        = "miss"
)

// Model cache modes ("" = off).
const (
	CacheExact    = "exact"
	CacheReworded = "reworded" // see respcache_reworded.go
)

// How long a model's answers are served, in seconds.
const (
	DefaultCacheTTL = 3600
	MinCacheTTL     = 60
	MaxCacheTTL     = 7 * 24 * 3600
)

type cacheKey [sha256.Size]byte

// cacheEntry is one stored answer; immutable once stored.
type cacheEntry struct {
	key     cacheKey
	modelID string
	expires time.Time

	header http.Header // Content-Type, Cache-Control
	body   []byte
	tokens int // what the answer cost when it was generated

	// question is the last user message as it was sent, when key holds only
	// what questionCore left of it; "" otherwise.
	question string
}

func (e *cacheEntry) size() int { return len(e.body) + len(e.question) + cacheEntryOverhead }

// ResponseCache is an LRU of answers bounded by bytes and entries.
type ResponseCache struct {
	maxBytes, maxEntries int

	mu      sync.Mutex
	bytes   int
	lru     *list.List // of *cacheEntry, most recently used first
	entries map[cacheKey]*list.Element
	// gen changes with every purge. An answer is stored only if no purge
	// happened since its request arrived, so a request screened under the old
	// content-safety settings cannot refill the cache after they change.
	gen uint64

	lookups map[[2]string]float64 // model, result
}

func NewResponseCache() *ResponseCache {
	return &ResponseCache{maxBytes: cacheMaxBytes, maxEntries: cacheMaxEntries, lru: list.New(),
		entries: map[cacheKey]*list.Element{}, lookups: map[[2]string]float64{}}
}

func (c *ResponseCache) generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

func (c *ResponseCache) get(k cacheKey, now time.Time) *cacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	el := c.entries[k]
	if el == nil {
		return nil
	}
	e := el.Value.(*cacheEntry)
	if !now.Before(e.expires) {
		c.remove(el)
		return nil
	}
	c.lru.MoveToFront(el)
	return e
}

// put stores e unless the cache was purged since gen was read.
func (c *ResponseCache) put(e *cacheEntry, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen || e.size() > c.maxBytes {
		return
	}
	if old := c.entries[e.key]; old != nil {
		c.remove(old)
	}
	c.entries[e.key] = c.lru.PushFront(e)
	c.bytes += e.size()
	for c.bytes > c.maxBytes || len(c.entries) > c.maxEntries {
		c.remove(c.lru.Back())
	}
}

// remove drops one entry; c.mu is held.
func (c *ResponseCache) remove(el *list.Element) {
	e := c.lru.Remove(el).(*cacheEntry)
	delete(c.entries, e.key)
	c.bytes -= e.size()
}

// removeIf drops the matching entries; a purge also starts a new generation.
func (c *ResponseCache) removeIf(purge bool, drop func(*cacheEntry) bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if purge {
		c.gen++
	}
	n := 0
	for el := c.lru.Front(); el != nil; {
		next := el.Next()
		if drop(el.Value.(*cacheEntry)) {
			c.remove(el)
			n++
		}
		el = next
	}
	return n
}

// Purge empties the cache and returns how many answers it held. Answers being
// generated right now are not stored either. A gateway built without a cache
// (tests) has nothing to clear.
func (c *ResponseCache) Purge() int {
	if c == nil {
		return 0
	}
	return c.removeIf(true, func(*cacheEntry) bool { return true })
}

// PurgeModel is Purge for the answers of one model.
func (c *ResponseCache) PurgeModel(modelID string) int {
	return c.removeIf(true, func(e *cacheEntry) bool { return e.modelID == modelID })
}

// Sweep drops expired answers, so conversations do not stay in memory longer
// than the model's TTL; call periodically.
func (c *ResponseCache) Sweep(now time.Time) {
	c.removeIf(false, func(e *cacheEntry) bool { return !now.Before(e.expires) })
}

func (c *ResponseCache) count(model, result string) {
	c.mu.Lock()
	c.lookups[[2]string{model, result}]++
	c.mu.Unlock()
}

func (c *ResponseCache) writeMetrics(pw *promtext.Writer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var lookups []promtext.Sample
	for k, v := range c.lookups {
		lookups = append(lookups, promtext.Sample{Labels: promtext.L("model", k[0], "result", k[1]), Value: v})
	}
	pw.Counter("fabric_cache_requests_total", "Requests looked up in the response cache by model and result (hit, reworded-hit, miss).", lookups)
	pw.Gauge("fabric_cache_entries", "Answers in the response cache.", []promtext.Sample{{Value: float64(len(c.entries))}})
	pw.Gauge("fabric_cache_bytes", "Memory used by the response cache.", []promtext.Sample{{Value: float64(c.bytes)}})
}

// ---------- request pipeline ----------

// cacheState is the cache's bookkeeping on one request.
type cacheState struct {
	gen    uint64        // cache generation when the request arrived
	record bool          // the answer is being recorded
	finish *finishReader // watches the upstream's own finish reason
	// unscreened: the moderation service was unavailable and the answer let
	// through without it, so it must not be repeated (guard_output.go).
	unscreened bool
}

// useCache answers req from the cache (hit = true, nothing left to do), or
// returns the writer route() must use and the function that stores what was
// written; call it after route(). When the cache does not apply, that is w
// itself and a no-op.
func (g *Gateway) useCache(w http.ResponseWriter, r *http.Request, req *request, m *store.Model) (out http.ResponseWriter, save func(), hit bool) {
	noStore, noCache := cacheControl(r)
	if m.CacheMode == "" || noStore || !cacheable(req) {
		return w, func() {}, false
	}
	e := &cacheEntry{modelID: m.ID}
	if body, question, core, ok := rewordable(req, m); ok {
		e.key, e.question = requestKey(req, m, r.Header, body, "reworded", core), question
	} else {
		e.key = requestKey(req, m, r.Header, req.body)
	}
	result := cacheMiss
	var found *cacheEntry
	if !noCache {
		if found = g.Cache.get(e.key, time.Now()); found != nil {
			result = cacheHit
			if found.question != e.question {
				result = cacheRewordedHit
			}
		}
	}
	g.Cache.count(m.Name, result)
	w.Header().Set(cacheHeader, result)
	if found != nil {
		replay(w, req, m, found, result)
		return w, func() {}, true
	}
	if isBatch(req.key) { // a large file would push out the entries of interactive traffic
		return w, func() {}, false
	}
	req.cache.record = true
	rec := &cacheRecorder{ResponseWriter: w}
	return rec, func() { g.storeReply(req, m, rec, e) }, false
}

// cacheControl reads the client's Cache-Control: no-store keeps the request
// away from the cache altogether, no-cache asks for a fresh answer, which then
// replaces the stored one.
func cacheControl(r *http.Request) (noStore, noCache bool) {
	for _, v := range r.Header.Values("Cache-Control") {
		for _, d := range strings.Split(strings.ToLower(v), ",") {
			switch strings.TrimSpace(d) {
			case "no-store":
				noStore = true
			case "no-cache":
				noCache = true
			}
		}
	}
	return noStore, noCache
}

// cacheable reports whether repeating an earlier answer to req can be right.
func cacheable(req *request) bool {
	if req.key.ID == PlaygroundKeyID { // admins try a model there: always ask it
		return false
	}
	switch req.ep.path {
	case "/v1/embeddings":
		return true
	case "/v1/chat/completions", "/v1/messages", "/v1/responses":
	default:
		return false
	}
	// Tool calls act on the outside world and searches return live data.
	for _, k := range []string{"tools", "functions", "mcp_servers", "web_search_options", "enable_search"} {
		switch v := req.body[k].(type) {
		case nil:
		case bool:
			if v {
				return false
			}
		case []any:
			if len(v) > 0 {
				return false
			}
		default:
			return false
		}
	}
	if completions(req.body, req.ep.path) > 1 { // the client wants different answers
		return false
	}
	if v := req.body["temperature"]; v != nil {
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		if t, err := n.Float64(); err != nil || t > 1 {
			return false
		}
	}
	return true
}

// requestKey hashes everything that separates one answer from another. body is
// req.body, or in reworded mode the variation of it that similar questions
// share; extra tells those apart.
func requestKey(req *request, m *store.Model, client http.Header, body map[string]any, extra ...any) cacheKey {
	body = maps.Clone(body)
	delete(body, "model")    // an alias is the same model, which is in the key itself
	delete(body, "stream")   // req.stream, normalised
	delete(body, "priority") // scheduling hint, replaced in serve
	// The model as configured: changing anything (upstreams, thinking mode,
	// caps, cache settings) starts over with an empty cache for it. Numbers in
	// the body are json.Number, so they keep the client's exact notation, and
	// maps are marshalled with sorted keys. Autoscaling state is not
	// configuration: starting or stopping a replica keeps the cache.
	mc := *m
	mc.Upstreams = slices.Clone(m.Upstreams)
	for i := range mc.Upstreams {
		mc.Upstreams[i].AutoState = ""
	}
	b, _ := json.Marshal([]any{req.log.ProjectID, req.ep.path, req.stream, &mc,
		// Forwarded to Anthropic upstreams (adapter.Prepare).
		client.Get("anthropic-version"), client.Get("anthropic-beta"), body, extra})
	return sha256.Sum256(b)
}

// replay writes a stored answer. Nothing is charged: req.tok stays empty and
// req.served stays nil, so the request costs no tokens and no money.
func replay(w http.ResponseWriter, req *request, m *store.Model, e *cacheEntry, result string) {
	l := &req.log
	l.Model, l.StatusCode, l.Cache, l.CacheTokens = m.Name, http.StatusOK, result, e.tokens
	if req.stream {
		for line := range bytes.Lines(e.body) {
			if data, ok := sseData(line); ok {
				req.capture.addChunk(data)
			}
		}
		ttft := int(time.Since(l.CreatedAt).Milliseconds())
		l.TTFTMS = &ttft
	} else {
		req.capture.add(string(e.body))
	}
	maps.Copy(w.Header(), e.header)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(e.body); err != nil {
		msg := "client disconnected"
		l.Error = &msg
		return
	}
	if f, ok := w.(http.Flusher); ok && req.stream {
		f.Flush()
	}
}

// storeReply stores the recorded answer if it is one worth repeating.
func (g *Gateway) storeReply(req *request, m *store.Model, rec *cacheRecorder, e *cacheEntry) {
	if rec.status != http.StatusOK || rec.failed || req.log.Error != nil || req.cache.unscreened ||
		req.served == nil || req.served.ID != m.ID { // an answer from a fallback or long-context model
		return
	}
	if req.ep.chat && (req.cache.finish == nil || !req.cache.finish.complete()) {
		return
	}
	if !completeReply(req.ep, req.stream, rec.Header().Get("Content-Type"), rec.buf) {
		return
	}
	e.header = http.Header{}
	for _, h := range []string{"Content-Type", "Cache-Control"} {
		if v := rec.Header().Get(h); v != "" {
			e.header.Set(h, v)
		}
	}
	e.body = bytes.Clone(rec.buf) // without the spare capacity
	e.tokens = req.tok.prompt + req.tok.completion
	e.expires = time.Now().Add(time.Duration(m.CacheTTL) * time.Second)
	g.Cache.put(e, req.cache.gen)
}

// cacheRecorder passes a response on to the client and keeps a copy.
type cacheRecorder struct {
	http.ResponseWriter
	status int
	buf    []byte
	failed bool // no usable copy: too large, or the client went away
}

func (c *cacheRecorder) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *cacheRecorder) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	n, err := c.ResponseWriter.Write(p)
	if err != nil || len(c.buf)+len(p) > cacheMaxReply {
		c.failed, c.buf = true, nil
	}
	if !c.failed {
		c.buf = append(c.buf, p...)
	}
	return n, err
}

func (c *cacheRecorder) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *cacheRecorder) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// ---------- completeness ----------

// finishReader watches an upstream body for its finish reason. The answer the
// client gets is not enough to tell: when formats are converted, reasons the
// other format lacks (vLLM's "abort", for one) turn into a normal end.
type finishReader struct {
	io.ReadCloser
	re        *regexp.Regexp
	tail      []byte
	good, bad bool
}

// The finish reason field by upstream format. Quotes inside a JSON string are
// escaped, so generated text cannot match.
var (
	openAIFinishRe    = regexp.MustCompile(`"finish_reason"\s*:\s*"([^"]*)"`)
	anthropicFinishRe = regexp.MustCompile(`"stop_reason"\s*:\s*"([^"]*)"`)
	bedrockFinishRe   = regexp.MustCompile(`"(?:stop_reason|stopReason)"\s*:\s*"([^"]*)"`)
	geminiFinishRe    = regexp.MustCompile(`"finishReason"\s*:\s*"([^"]*)"`)
)

// watchFinish starts watching resp when its answer may be cached. Call it
// before the body is converted.
func (s *cacheState) watchFinish(resp *http.Response, provider string) {
	if !s.record {
		return
	}
	re := openAIFinishRe
	switch provider {
	case adapter.Anthropic:
		re = anthropicFinishRe
	case adapter.Gemini:
		re = geminiFinishRe
	case adapter.Bedrock:
		re = bedrockFinishRe
	}
	s.finish = &finishReader{ReadCloser: resp.Body, re: re}
	resp.Body = s.finish
}

func (f *finishReader) Read(p []byte) (int, error) {
	n, err := f.ReadCloser.Read(p)
	if n > 0 {
		f.tail = append(f.tail, p[:n]...)
		for _, m := range f.re.FindAllSubmatch(f.tail, -1) {
			switch string(m[1]) {
			case "stop", "end_turn", "stop_sequence", "STOP":
				f.good = true
			case "": // not finished yet
			default: // length, content_filter, tool_calls, abort, ...
				f.bad = true
			}
		}
		if over := len(f.tail) - 256; over > 0 { // a match may continue in the next read
			f.tail = append(f.tail[:0], f.tail[over:]...)
		}
	}
	return n, err
}

func (f *finishReader) complete() bool { return f.good && !f.bad }

// completeReply reports whether body is a whole, successful answer in the
// endpoint's format (chat format for /v1/responses), with some text and no
// tool call.
func completeReply(ep endpoint, stream bool, contentType string, body []byte) bool {
	if strings.HasPrefix(contentType, "text/event-stream") != stream {
		return false
	}
	switch {
	case ep.path == "/v1/embeddings":
		var v struct {
			Data  []json.RawMessage `json:"data"`
			Error json.RawMessage   `json:"error"`
		}
		return json.Unmarshal(body, &v) == nil && len(v.Data) > 0 && isNull(v.Error)
	case ep.anthropic && stream:
		return completeAnthropicStream(body)
	case ep.anthropic:
		var v struct {
			Type       string `json:"type"`
			StopReason string `json:"stop_reason"`
			Content    []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(body, &v) != nil || v.Type != "message" || !anthropicEnd(v.StopReason) {
			return false
		}
		text := false
		for _, c := range v.Content {
			if !textBlock(c.Type) {
				return false
			}
			text = text || c.Text != ""
		}
		return text
	case stream:
		return completeChatStream(body)
	}
	var v struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			FinishReason string      `json:"finish_reason"`
			Message      chatMessage `json:"message"`
		} `json:"choices"`
	}
	return json.Unmarshal(body, &v) == nil && isNull(v.Error) && len(v.Choices) == 1 &&
		v.Choices[0].FinishReason == "stop" && v.Choices[0].Message.Content != "" && !v.Choices[0].Message.calls()
}

// chatMessage is the part of a chat message or stream delta that matters here.
type chatMessage struct {
	Content      string            `json:"content"`
	ToolCalls    []json.RawMessage `json:"tool_calls"`
	FunctionCall json.RawMessage   `json:"function_call"`
}

func (m chatMessage) calls() bool { return len(m.ToolCalls) > 0 || !isNull(m.FunctionCall) }

func isNull(v json.RawMessage) bool { return len(v) == 0 || string(v) == "null" }

func anthropicEnd(reason string) bool { return reason == "end_turn" || reason == "stop_sequence" }

func textBlock(typ string) bool {
	return typ == "text" || typ == "thinking" || typ == "redacted_thinking"
}

func completeChatStream(body []byte) bool {
	text, finish, done := false, "", false
	for line := range bytes.Lines(body) {
		data, ok := sseData(line)
		if !ok {
			continue
		}
		if data = bytes.TrimSpace(data); string(data) == "[DONE]" {
			done = true
			continue
		}
		var v struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				Index        int         `json:"index"`
				FinishReason string      `json:"finish_reason"`
				Delta        chatMessage `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal(data, &v) != nil || !isNull(v.Error) {
			return false
		}
		for _, c := range v.Choices {
			if c.Index != 0 || c.Delta.calls() {
				return false
			}
			text = text || c.Delta.Content != ""
			if c.FinishReason != "" {
				finish = c.FinishReason
			}
		}
	}
	return text && done && finish == "stop"
}

func completeAnthropicStream(body []byte) bool {
	text, reason, done := false, "", false
	for line := range bytes.Lines(body) {
		data, ok := sseData(line)
		if !ok {
			continue
		}
		var v struct {
			Type  string `json:"type"`
			Block struct {
				Type string `json:"type"`
			} `json:"content_block"`
			Delta struct {
				Text       string `json:"text"`
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
		}
		if json.Unmarshal(data, &v) != nil {
			return false
		}
		switch v.Type {
		case "error":
			return false
		case "content_block_start":
			if !textBlock(v.Block.Type) {
				return false
			}
		case "content_block_delta":
			text = text || v.Delta.Text != ""
		case "message_delta":
			if v.Delta.StopReason != "" {
				reason = v.Delta.StopReason
			}
		case "message_stop":
			done = true
		}
	}
	return text && done && anthropicEnd(reason)
}
