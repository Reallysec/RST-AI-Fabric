// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// cacheRig is a gateway with caching on for model "m" in front of a fake
// upstream that counts calls.
type cacheRig struct {
	g     *Gateway
	m     *store.Model
	calls atomic.Int32
	reply func(w http.ResponseWriter, body string)
}

func newCacheRig(t *testing.T, mode string, reply func(http.ResponseWriter, string)) *cacheRig {
	t.Helper()
	c := &cacheRig{reply: reply}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.calls.Add(1)
		c.reply(w, string(b))
	}))
	t.Cleanup(up.Close)
	c.m = testModel("m", up.URL)
	c.m.Aliases = []string{"alias"}
	c.m.InputPrice, c.m.OutputPrice = 1000, 1000
	c.m.CacheMode, c.m.CacheTTL = mode, 60
	c.g = newRoutingGateway(c.m)
	c.g.Catalog.models["alias"] = c.m
	return c
}

// reconfigure swaps the model for an edited copy, as a catalog reload does.
func (c *cacheRig) reconfigure(edit func(*store.Model)) {
	m := *c.m
	m.Upstreams = slices.Clone(m.Upstreams)
	edit(&m)
	c.m = &m
	c.g.Catalog.models["m"], c.g.Catalog.models["alias"] = &m, &m
}

type askOpt func(*http.Request, *store.APIKey)

func header(k, v string) askOpt {
	return func(r *http.Request, _ *store.APIKey) { r.Header.Set(k, v) }
}

func withKey(f func(*store.APIKey)) askOpt {
	return func(_ *http.Request, k *store.APIKey) { f(k) }
}

func (c *cacheRig) ask(t *testing.T, path, body string, opts ...askOpt) (*httptest.ResponseRecorder, store.RequestLog) {
	t.Helper()
	w := httptest.NewRecorder()
	return w, c.askTo(t, w, path, body, opts...)
}

func (c *cacheRig) askTo(t *testing.T, w http.ResponseWriter, path, body string, opts ...askOpt) store.RequestLog {
	t.Helper()
	i := slices.IndexFunc(endpoints, func(e endpoint) bool { return e.path == path })
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	k := &store.APIKey{ID: "key", ProjectID: "p", Status: "active", Priority: "normal"}
	for _, o := range opts {
		o(r, k)
	}
	c.g.handle(w, r, endpoints[i], k)
	return <-c.g.Recorder.ch
}

// expect asks and checks the cache header and whether the upstream was called.
func (c *cacheRig) expect(t *testing.T, name, want, path, body string, opts ...askOpt) *httptest.ResponseRecorder {
	t.Helper()
	before := c.calls.Load()
	w, l := c.ask(t, path, body, opts...)
	if got := w.Header().Get("X-Fabric-Cache"); got != want {
		t.Errorf("%s: X-Fabric-Cache = %q, want %q", name, got, want)
	}
	hit := want == "hit" || want == "reworded-hit"
	if called := c.calls.Load() != before; called == hit {
		t.Errorf("%s: upstream called = %v", name, called)
	}
	if hit != (l.Cache != "") || hit && l.Cache != want {
		t.Errorf("%s: logged cache = %q", name, l.Cache)
	}
	return w
}

const (
	chatPath  = "/v1/chat/completions"
	helloBody = `{"model":"m","messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}],"temperature":0.1,"seed":12345678901234567890}`
)

func chatSSE(chunks ...string) string {
	return "data: " + strings.Join(append(chunks, "[DONE]"), "\n\ndata: ") + "\n\n"
}

func cacheSSE(body string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
	}
}

func rawJSON(body string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}
}

var goodStream = chatSSE(
	`{"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","content":"he"},"finish_reason":null}]}`,
	`{"id":"c1","choices":[{"index":0,"delta":{"content":"llo"},"finish_reason":"stop"}]}`,
	`{"id":"c1","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":2}}`)

func TestCacheExactHit(t *testing.T) {
	c := newCacheRig(t, CacheExact, jsonReply("hello"))
	c.g.Catalog.budgets["p"] = store.ProjectBudget{RecordContent: true}
	first := c.expect(t, "first", "miss", chatPath, helloBody)
	w, l := c.ask(t, chatPath, helloBody)
	if w.Header().Get("X-Fabric-Cache") != "hit" || w.Body.String() != first.Body.String() || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("hit: %v %s", w.Header(), w.Body)
	}
	if l.StatusCode != 200 || l.Model != "m" || l.Cache != "hit" || l.CacheTokens != 8 || l.Upstream != "" ||
		l.PromptTokens != 0 || l.CompletionTokens != 0 || l.Cost != 0 || l.Error != nil {
		t.Errorf("hit log = %+v", l)
	}
	if l.Content == nil || !strings.Contains(l.Content.Response, "hello") {
		t.Errorf("hit content = %+v", l.Content)
	}
	// Same request written differently, through the alias, from another key of the project.
	c.expect(t, "equivalent", "hit", chatPath,
		`{"seed":12345678901234567890,"temperature":0.1,"stream":false,"priority":5,"model":"alias","messages":[{"content":"s","role":"system"},{"content":"hi","role":"user"}]}`,
		withKey(func(k *store.APIKey) { k.ID = "other" }))
}

// Whatever can change the answer, or whose answer it is, keeps entries apart.
func TestCacheIsolation(t *testing.T) {
	c := newCacheRig(t, CacheExact, jsonReply("hello"))
	c.expect(t, "first", "miss", chatPath, helloBody)
	c.expect(t, "project", "miss", chatPath, helloBody, withKey(func(k *store.APIKey) { k.ProjectID = "q" }))
	c.expect(t, "key output cap", "miss", chatPath, helloBody, withKey(func(k *store.APIKey) { k.MaxTokensCap = 100 }))
	c.expect(t, "other key output cap", "miss", chatPath, helloBody, withKey(func(k *store.APIKey) { k.MaxTokensCap = 50 }))
	c.expect(t, "anthropic-beta", "miss", chatPath, helloBody, header("anthropic-beta", "x"))
	for name, edit := range map[string][2]string{
		"system prompt": {`"content":"s"`, `"content":"t"`},
		"question":      {`"hi"`, `"hi "`},
		"temperature":   {`0.1`, `0.2`},
		"large seed":    {`12345678901234567890`, `12345678901234567891`},
		"new field":     {`"temperature"`, `"top_p":0.5,"temperature"`},
		"unknown field": {`"temperature"`, `"x_vendor":{"a":[1]},"temperature"`},
	} {
		c.expect(t, name, "miss", chatPath, strings.Replace(helloBody, edit[0], edit[1], 1))
	}
	c.expect(t, "unchanged", "hit", chatPath, helloBody)

	for name, edit := range map[string]func(*store.Model){
		"thinking":       func(m *store.Model) { m.Thinking = "off" },
		"output cap":     func(m *store.Model) { m.MaxTokensCap = 64 },
		"upstream model": func(m *store.Model) { m.Upstreams[0].UpstreamModel = "m-v2" },
		"upstream url":   func(m *store.Model) { m.Upstreams[0].URL += "/" },
		"recreated":      func(m *store.Model) { m.ID = "mdl_2" },
	} {
		c.reconfigure(edit)
		c.expect(t, "after changing "+name, "miss", chatPath, helloBody)
	}
}

// Starting or stopping a replica is not a change of the model.
func TestCacheKeptWhenAutoscaling(t *testing.T) {
	c := newCacheRig(t, CacheExact, jsonReply("hello"))
	c.reconfigure(func(m *store.Model) {
		m.Upstreams = append(m.Upstreams, m.Upstreams[0])
		m.Upstreams[1].ID = "replica"
	})
	c.expect(t, "first", "miss", chatPath, helloBody)
	for _, state := range []string{store.ReplicaStarting, store.ReplicaDraining, store.ReplicaStopped} {
		c.reconfigure(func(m *store.Model) { m.Upstreams[1].AutoState = state })
		c.expect(t, state, "hit", chatPath, helloBody)
	}
}

// A hit passes the same gates as any request.
func TestCacheHitStillChecked(t *testing.T) {
	c := newCacheRig(t, CacheExact, jsonReply("hello"))
	limited := withKey(func(k *store.APIKey) { k.RPMLimit = 2 })
	c.expect(t, "first", "miss", chatPath, helloBody, limited)
	c.expect(t, "second", "hit", chatPath, helloBody, limited)
	for name, tc := range map[string]struct {
		opt  askOpt
		code int
	}{
		"rpm":       {limited, 429},
		"disabled":  {withKey(func(k *store.APIKey) { k.Status = "disabled" }), 401},
		"allowlist": {withKey(func(k *store.APIKey) { k.Models = []string{"x"} }), 403},
		"quota":     {withKey(func(k *store.APIKey) { k.TokenQuota, k.TokensUsed = 1, 1 }), 429},
	} {
		if w, l := c.ask(t, chatPath, helloBody, tc.opt); w.Code != tc.code || l.Cache != "" {
			t.Errorf("%s: %d cache %q, want %d", name, w.Code, l.Cache, tc.code)
		}
	}
	// A blocked word stops a question that is in the cache.
	c.g.SetSafety(SafetyConfig{Enabled: true, Action: "block", Words: []string{"hi"}})
	if w, _ := c.ask(t, chatPath, helloBody); w.Code != 400 {
		t.Errorf("blocked word: %d", w.Code)
	}
}

// awsFrame is one event in an AWS event stream.
func awsFrame(event, payload string) []byte {
	var h []byte
	for _, kv := range [][2]string{{":event-type", event}, {":message-type", "event"}} {
		h = append(append(h, byte(len(kv[0]))), kv[0]...)
		h = append(binary.BigEndian.AppendUint16(append(h, 7), uint16(len(kv[1]))), kv[1]...)
	}
	b := binary.BigEndian.AppendUint32(nil, uint32(16+len(h)+len(payload)))
	b = binary.BigEndian.AppendUint32(b, uint32(len(h)))
	b = binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b))
	b = append(append(b, h...), payload...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b))
}

// Replays are valid in the client's format, whatever the upstream speaks, and
// streamed and whole answers do not mix.
func TestCacheReplayFormats(t *testing.T) {
	anthropicStream := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"stop_reason\":null,\"usage\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hello\"}}\n\n" +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	openAI := [2]func(http.ResponseWriter, string){jsonReply("hello"), cacheSSE(goodStream)}
	anthropic := [2]func(http.ResponseWriter, string){
		rawJSON(`{"id":"m1","type":"message","role":"assistant","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`),
		cacheSSE(anthropicStream)}
	gemini := [2]func(http.ResponseWriter, string){
		rawJSON(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":2}}`),
		cacheSSE("data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"hello\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":5,\"candidatesTokenCount\":2}}\n\n")}

	// Bedrock: the upstream model "up" is not a Claude model, so Converse.
	bedrock := [2]func(http.ResponseWriter, string){
		rawJSON(`{"output":{"message":{"role":"assistant","content":[{"text":"hello"}]}},"stopReason":"end_turn","usage":{"inputTokens":5,"outputTokens":2}}`),
		func(w http.ResponseWriter, _ string) {
			w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
			for _, e := range [][2]string{{"messageStart", `{"role":"assistant"}`}, {"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"hello"}}`},
				{"messageStop", `{"stopReason":"end_turn"}`}, {"metadata", `{"usage":{"inputTokens":5,"outputTokens":2}}`}} {
				_, _ = w.Write(awsFrame(e[0], e[1]))
			}
		}}

	chat := `{"model":"m","messages":[{"role":"user","content":"hi"}]`
	for _, tc := range []struct {
		path, provider, body, end string
		replies                   [2]func(http.ResponseWriter, string)
	}{
		{chatPath, "openai", chat, "data: [DONE]\n\n", openAI},
		{chatPath, "anthropic", chat, "data: [DONE]\n\n", anthropic},
		{chatPath, "gemini", chat, "data: [DONE]\n\n", gemini},
		{chatPath, "bedrock", chat, "data: [DONE]\n\n", bedrock},
		{"/v1/messages", "bedrock", chat + `,"max_tokens":9`, `"type":"message_stop"}` + "\n\n", bedrock},
		{"/v1/messages", "openai", chat + `,"max_tokens":9`, `"type":"message_stop"}` + "\n\n", openAI},
		{"/v1/messages", "anthropic", chat + `,"max_tokens":9`, `"type":"message_stop"}` + "\n\n", anthropic},
		{"/v1/messages", "gemini", chat + `,"max_tokens":9`, `"type":"message_stop"}` + "\n\n", gemini},
		{"/v1/responses", "openai", `{"model":"m","input":"hi"`, "", openAI},
		{"/v1/responses", "anthropic", `{"model":"m","input":"hi"`, "", anthropic},
	} {
		t.Run(tc.provider+tc.path, func(t *testing.T) {
			c := newCacheRig(t, CacheExact, nil)
			c.m.Upstreams[0].Provider = tc.provider
			for i, suffix := range []string{"}", `,"stream":true}`} {
				c.reply = tc.replies[i]
				miss := c.expect(t, "miss"+suffix, "miss", tc.path, tc.body+suffix)
				hit := c.expect(t, "hit"+suffix, "hit", tc.path, tc.body+suffix)
				if !strings.Contains(hit.Body.String(), "llo") || hit.Header().Get("Content-Type") != miss.Header().Get("Content-Type") {
					t.Fatalf("replay: %v %s", hit.Header(), hit.Body)
				}
				if tc.path != "/v1/responses" {
					if hit.Body.String() != miss.Body.String() {
						t.Errorf("replay differs:\n%s\nfrom\n%s", hit.Body, miss.Body)
					}
					if i == 1 && !strings.HasSuffix(hit.Body.String(), tc.end) {
						t.Errorf("stream does not end with %q:\n%s", tc.end, hit.Body)
					}
					continue
				}
				// Converted again, with ids of its own in a stream.
				if i == 0 {
					var v struct{ Object, Status string }
					if json.Unmarshal(hit.Body.Bytes(), &v) != nil || v.Object != "response" || v.Status != "completed" {
						t.Errorf("replayed response = %s", hit.Body)
					}
				} else if n := strings.Count(hit.Body.String(), "event: response.completed\n"); n != 1 || strings.Contains(hit.Body.String(), "[DONE]") ||
					strings.Count(hit.Body.String(), "event: ") != strings.Count(miss.Body.String(), "event: ") {
					t.Errorf("replayed events:\n%s\nwant like\n%s", hit.Body, miss.Body)
				}
			}
		})
	}
}

func TestCacheEmbeddings(t *testing.T) {
	c := newCacheRig(t, CacheReworded, rawJSON(`{"object":"list","data":[{"index":0,"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":4,"total_tokens":4}}`))
	c.expect(t, "first", "miss", "/v1/embeddings", `{"model":"m","input":"a"}`)
	c.expect(t, "same", "hit", "/v1/embeddings", `{"model":"m","input":"a"}`)
	c.expect(t, "other input", "miss", "/v1/embeddings", `{"model":"m","input":"b"}`)
	c.expect(t, "dimensions", "miss", "/v1/embeddings", `{"model":"m","input":"a","dimensions":1}`)
	c.expect(t, "other endpoint", "", "/v1/rerank", `{"model":"m","query":"a","documents":["b"]}`)
}

// Requests whose answer must not be repeated never touch the cache.
func TestCacheSkippedRequests(t *testing.T) {
	with := func(extra string) string { return strings.Replace(helloBody, `"temperature":0.1`, extra, 1) }
	for name, tc := range map[string]struct {
		mode, body string
		opts       []askOpt
	}{
		"off":         {"", helloBody, nil},
		"tools":       {CacheExact, with(`"tools":[{"type":"function","function":{"name":"f"}}]`), nil},
		"functions":   {CacheExact, with(`"functions":[{"name":"f"}]`), nil},
		"web search":  {CacheExact, with(`"enable_search":true`), nil},
		"search opts": {CacheExact, with(`"web_search_options":{}`), nil},
		"n":           {CacheExact, with(`"n":2`), nil},
		"creative":    {CacheExact, with(`"temperature":1.2`), nil},
		"no-store":    {CacheExact, helloBody, []askOpt{header("Cache-Control", "max-age=0, no-store")}},
		"playground":  {CacheExact, helloBody, []askOpt{withKey(func(k *store.APIKey) { k.ID = PlaygroundKeyID })}},
	} {
		c := newCacheRig(t, tc.mode, jsonReply("hello"))
		for range 2 {
			c.expect(t, name, "", chatPath, tc.body, tc.opts...)
		}
		if n := len(c.g.Cache.entries); n != 0 {
			t.Errorf("%s: %d entries stored", name, n)
		}
	}
	c := newCacheRig(t, CacheExact, jsonReply("hello"))
	c.expect(t, "harmless fields", "miss", chatPath, with(`"tools":[],"enable_search":false,"n":1,"temperature":1`))
	c.expect(t, "harmless fields", "hit", chatPath, with(`"tools":[],"enable_search":false,"n":1,"temperature":1`))
}

func TestCacheNoCacheRefreshes(t *testing.T) {
	c := newCacheRig(t, CacheExact, jsonReply("old"))
	c.expect(t, "first", "miss", chatPath, helloBody)
	c.reply = jsonReply("new")
	c.expect(t, "no-cache", "miss", chatPath, helloBody, header("Cache-Control", "no-cache"))
	if w := c.expect(t, "after", "hit", chatPath, helloBody); !strings.Contains(w.Body.String(), "new") {
		t.Errorf("stored answer not replaced: %s", w.Body)
	}
}

// Only whole, successful answers are stored.
func TestCacheIncompleteReplies(t *testing.T) {
	chunk := func(finish string) string {
		return `{"choices":[{"index":0,"delta":{"content":"par"},"finish_reason":` + finish + `}]}`
	}
	whole := func(choice string) func(http.ResponseWriter, string) {
		return rawJSON(`{"choices":[` + choice + `],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}
	for name, tc := range map[string]struct {
		stream bool
		reply  func(http.ResponseWriter, string)
	}{
		"500":              {false, func(w http.ResponseWriter, b string) { status(500, `{"error":{"message":"x"}}`)(w, nil) }},
		"400":              {false, func(w http.ResponseWriter, b string) { status(400, `{"error":{"message":"x"}}`)(w, nil) }},
		"length":           {false, whole(`{"index":0,"message":{"content":"par"},"finish_reason":"length"}`)},
		"filtered":         {false, whole(`{"index":0,"message":{"content":"par"},"finish_reason":"content_filter"}`)},
		"aborted":          {false, whole(`{"index":0,"message":{"content":"par"},"finish_reason":"abort"}`)},
		"unfinished":       {false, whole(`{"index":0,"message":{"content":"par"},"finish_reason":null}`)},
		"tool call":        {false, whole(`{"index":0,"message":{"content":"a","tool_calls":[{"id":"1"}]},"finish_reason":"stop"}`)},
		"empty":            {false, whole(`{"index":0,"message":{"content":""},"finish_reason":"stop"}`)},
		"cut body":         {false, rawJSON(`{"choices":[{"index":0,"message":{"content":"par`)},
		"stream length":    {true, cacheSSE(chatSSE(chunk(`"length"`)))},
		"stream aborted":   {true, cacheSSE(chatSSE(chunk(`"abort"`)))},
		"stream no end":    {true, cacheSSE("data: " + chunk("null") + "\n\n")},
		"stream no finish": {true, cacheSSE("data: " + chunk("null") + "\n\ndata: [DONE]\n\n")},
		"stream error":     {true, cacheSSE(chatSSE(chunk(`"stop"`), `{"error":{"message":"boom"}}`))},
		"stream tool":      {true, cacheSSE(chatSSE(`{"choices":[{"index":0,"delta":{"content":"a","tool_calls":[{"index":0}]},"finish_reason":"stop"}]}`))},
		"stream broken": {true, func(w http.ResponseWriter, _ string) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+chunk("null")+"\n\n")
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}},
		"too large": {false, jsonReply(strings.Repeat("x", cacheMaxReply))},
	} {
		// On /v1/messages the chat answer is converted, which hides some finish reasons.
		for _, path := range []string{chatPath, "/v1/messages", "/v1/responses"} {
			c := newCacheRig(t, CacheExact, tc.reply)
			body := fmt.Sprintf(`{"model":"m","max_tokens":9,"input":"hi","messages":[{"role":"user","content":"hi"}],"stream":%v}`, tc.stream)
			for range 2 {
				c.ask(t, path, body)
			}
			if n := len(c.g.Cache.entries); n != 0 {
				t.Errorf("%s on %s: stored", name, path)
			}
		}
	}
}

// failingWriter is a client that goes away after n bytes.
type failingWriter struct {
	*httptest.ResponseRecorder
	left int
}

func (f *failingWriter) Write(p []byte) (int, error) {
	if f.left -= len(p); f.left < 0 {
		return 0, errors.New("broken pipe")
	}
	return f.ResponseRecorder.Write(p)
}

func TestCacheClientDisconnect(t *testing.T) {
	c := newCacheRig(t, CacheExact, cacheSSE(goodStream))
	body := `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true}`
	c.askTo(t, &failingWriter{httptest.NewRecorder(), len(goodStream) - 20}, chatPath, body)
	if len(c.g.Cache.entries) != 0 {
		t.Fatal("answer of a disconnected client stored")
	}
	c.expect(t, "complete", "miss", chatPath, body)
	if l := c.askTo(t, &failingWriter{httptest.NewRecorder(), 10}, chatPath, body); l.Error == nil || l.Cache != "hit" {
		t.Errorf("disconnect during a replay: %+v", l)
	}
}

func TestCacheFallbackNotStored(t *testing.T) {
	c := newCacheRig(t, CacheExact, func(w http.ResponseWriter, body string) {
		if strings.Contains(body, `"model":"m"`) {
			status(503, `{}`)(w, nil)
			return
		}
		jsonReply("from b")(w, body)
	})
	b := testModel("b", strings.TrimSuffix(c.m.Upstreams[0].URL, "/v1"))
	b.CacheMode, b.CacheTTL = CacheExact, 60
	c.g.Catalog.models["b"] = b
	c.m.FallbackModels = []string{"b"}
	for range 2 {
		w := c.expect(t, "fallback", "miss", chatPath, helloBody)
		if !strings.Contains(w.Body.String(), "from b") {
			t.Fatalf("no fallback: %s", w.Body)
		}
	}
	if len(c.g.Cache.entries) != 0 {
		t.Error("fallback answer stored")
	}
}

func TestCachePurge(t *testing.T) {
	c := newCacheRig(t, CacheExact, jsonReply("hello"))
	c.expect(t, "first", "miss", chatPath, helloBody)
	if n := c.g.Cache.PurgeModel("mdl_other"); n != 0 {
		t.Errorf("other model: cleared %d", n)
	}
	c.expect(t, "other model cleared", "hit", chatPath, helloBody)
	if n := c.g.Cache.PurgeModel(c.m.ID); n != 1 {
		t.Errorf("cleared %d, want 1", n)
	}
	c.expect(t, "cleared", "miss", chatPath, helloBody)
	c.g.SetSafety(SafetyConfig{Action: "block"})
	if len(c.g.Cache.entries) != 0 || c.g.Cache.bytes != 0 {
		t.Error("content-safety change kept answers")
	}
	// The settings change while the model is answering: that answer was
	// screened under the old ones and must not come back.
	c.reply = func(w http.ResponseWriter, b string) {
		c.g.SetSafety(SafetyConfig{Action: "block"})
		jsonReply("hello")(w, b)
	}
	c.expect(t, "in flight", "miss", chatPath, helloBody)
	if len(c.g.Cache.entries) != 0 {
		t.Error("in-flight answer stored after a purge")
	}
}

// Output masking is part of what is stored.
func TestCacheStoresScreenedOutput(t *testing.T) {
	c := newCacheRig(t, CacheExact, jsonReply("call "+tPhone))
	c.g.SetSafety(piiOn("mask", true))
	c.expect(t, "first", "miss", chatPath, helloBody)
	w := c.expect(t, "second", "hit", chatPath, helloBody)
	assertNoRaw(t, "replay", w.Body.String())
	for _, el := range c.g.Cache.entries {
		assertNoRaw(t, "stored", string(el.Value.(*cacheEntry).body))
	}
}

func entry(n int, size int, expires time.Time) *cacheEntry {
	e := &cacheEntry{modelID: "m", body: make([]byte, size), expires: expires}
	e.key[0], e.key[1] = byte(n), byte(n>>8)
	return e
}

func TestCacheTTLAndBounds(t *testing.T) {
	now := time.Now()
	c := NewResponseCache()
	e := entry(1, 10, now.Add(time.Minute))
	c.put(e, 0)
	if c.get(e.key, now.Add(59*time.Second)) == nil {
		t.Error("gone before its TTL")
	}
	if c.get(e.key, now.Add(time.Minute)) != nil {
		t.Error("served after its TTL")
	}
	c.put(e, 0)
	c.Sweep(now.Add(time.Minute))
	if len(c.entries)+c.lru.Len()+c.bytes != 0 {
		t.Errorf("sweep left %d entries, %d bytes", len(c.entries), c.bytes)
	}

	// Entries: the least recently used goes first.
	c.maxEntries = 3
	for i := range 3 {
		c.put(entry(i, 10, now.Add(time.Hour)), 0)
	}
	c.get(entry(0, 0, now).key, now)
	c.put(entry(3, 10, now.Add(time.Hour)), 0)
	for i, want := range []bool{true, false, true, true} {
		if got := c.get(entry(i, 0, now).key, now) != nil; got != want {
			t.Errorf("entry %d kept = %v, want %v", i, got, want)
		}
	}
	// Bytes.
	c.maxBytes = 5000
	for i := range 20 {
		c.put(entry(100+i, 1000, now.Add(time.Hour)), 0)
		if c.bytes > c.maxBytes {
			t.Fatalf("%d bytes held, limit %d", c.bytes, c.maxBytes)
		}
	}
	c.put(entry(200, 6000, now.Add(time.Hour)), 0)
	if c.get(entry(200, 0, now).key, now) != nil || len(c.entries) == 0 {
		t.Error("an oversized answer was stored or emptied the cache")
	}
}

func TestCacheConcurrent(t *testing.T) {
	c := newCacheRig(t, CacheExact, func(w http.ResponseWriter, body string) {
		var v struct{ User string }
		_ = json.Unmarshal([]byte(body), &v)
		jsonReply("answer for "+v.User+".")(w, body)
	})
	c.g.Cache.maxEntries = 5
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() {
			user := fmt.Sprintf("u%d", i%10)
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, chatPath, strings.NewReader(
				`{"model":"m","user":"`+user+`","messages":[{"role":"user","content":"hi"}]}`))
			c.g.handle(w, r, endpoints[0], &store.APIKey{ID: "key", ProjectID: "p", Status: "active"})
			if !strings.Contains(w.Body.String(), "answer for "+user+".") {
				t.Errorf("%s got %s", user, w.Body)
			}
			if i%50 == 0 {
				c.g.Cache.Purge()
			}
		})
	}
	wg.Wait()
	if len(c.g.Cache.entries) > 5 {
		t.Errorf("%d entries", len(c.g.Cache.entries))
	}
}

// ---------- reworded mode ----------

func question(q string) string {
	b, _ := json.Marshal(q)
	return `{"model":"m","messages":[{"role":"system","content":"s"},{"role":"user","content":` + string(b) + `}]}`
}

func TestCacheRewordedHit(t *testing.T) {
	c := newCacheRig(t, CacheReworded, jsonReply("hello"))
	c.expect(t, "first", "miss", chatPath, question("怎么申请退货？"))
	w, l := c.ask(t, chatPath, question("如何申请退货"))
	if w.Header().Get("X-Fabric-Cache") != "reworded-hit" || !strings.Contains(w.Body.String(), "hello") || l.Cache != "reworded-hit" ||
		l.CacheTokens != 8 || l.Cost != 0 || l.PromptTokens != 0 {
		t.Fatalf("reworded: %v %+v", w.Header(), l)
	}
	c.expect(t, "exact", "hit", chatPath, question("怎么申请退货？"))
	c.expect(t, "other subject", "miss", chatPath, question("怎么申请发票？"))

	// A fresh answer replaces the stored one for every wording.
	c.reply = jsonReply("new")
	c.expect(t, "no-cache", "miss", chatPath, question("如何申请退货"), header("Cache-Control", "no-cache"))
	if w := c.expect(t, "after no-cache", "reworded-hit", chatPath, question("怎么申请退货？")); !strings.Contains(w.Body.String(), "new") {
		t.Errorf("old answer: %s", w.Body)
	}

	// Exact mode does not tolerate any of it.
	c = newCacheRig(t, CacheExact, jsonReply("hello"))
	c.expect(t, "exact mode", "miss", chatPath, question("怎么申请退货？"))
	c.expect(t, "exact mode, reworded", "miss", chatPath, question("如何申请退货"))
}

// The same question reworded, in each format, streamed or not.
func TestCacheRewordedFormats(t *testing.T) {
	for path, body := range map[string]string{
		chatPath:        `{"model":"m","messages":[{"role":"user","content":%q}],"stream":%v}`,
		"/v1/messages":  `{"model":"m","max_tokens":9,"system":"s","messages":[{"role":"user","content":[{"type":"text","text":%q}]}],"stream":%v}`,
		"/v1/responses": `{"model":"m","instructions":"s","input":%q,"stream":%v}`,
	} {
		for _, stream := range []bool{false, true} {
			c := newCacheRig(t, CacheReworded, jsonReply("hello"))
			if stream {
				c.reply = cacheSSE(goodStream)
			}
			c.expect(t, path, "miss", path, fmt.Sprintf(body, "How can I reset it?", stream))
			w := c.expect(t, path, "reworded-hit", path, fmt.Sprintf(body, "how to reset it", stream))
			if !strings.Contains(w.Body.String(), "llo") {
				t.Errorf("%s: %s", path, w.Body)
			}
		}
	}
}

func TestCacheRewordedStrict(t *testing.T) {
	c := newCacheRig(t, CacheReworded, jsonReply("hello"))
	c.expect(t, "first", "miss", chatPath, question("订单 3 天内可以退款吗"))
	c.expect(t, "reworded", "reworded-hit", chatPath, question("订单 3 天内可以退款吗？谢谢"))
	c.expect(t, "number", "miss", chatPath, question("订单 7 天内可以退款吗"))
	c.expect(t, "unit", "miss", chatPath, question("订单 3 年内可以退款吗"))
	c.expect(t, "negation", "miss", chatPath, question("订单 3 天内不可以退款吗"))
	// Same words the other way round, and an opposite no list would have.
	c.expect(t, "exchange", "miss", chatPath, question("人民币兑换成美元"))
	c.expect(t, "exchange reversed", "miss", chatPath, question("美元兑换成人民币"))
	c.expect(t, "freeze", "miss", chatPath, question("怎么冻结账户"))
	c.expect(t, "unfreeze", "miss", chatPath, question("怎么解冻账户"))

	same := question("订单 3 天内可以退款吗？")
	history := `"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},`
	c.expect(t, "project", "miss", chatPath, same, withKey(func(k *store.APIKey) { k.ProjectID = "q" }))
	c.expect(t, "key output cap", "miss", chatPath, same, withKey(func(k *store.APIKey) { k.MaxTokensCap = 100 }))
	c.expect(t, "system prompt", "miss", chatPath, strings.Replace(same, `"s"`, `"t"`, 1))
	c.expect(t, "history", "miss", chatPath, strings.Replace(same, `"messages":[`, history, 1))
	c.expect(t, "parameter", "miss", chatPath, strings.Replace(same, `{"model"`, `{"top_p":0.3,"model"`, 1))
	c.expect(t, "stream", "miss", chatPath, strings.Replace(same, `{"model"`, `{"stream":true,"model"`, 1))
	c.expect(t, "tools", "", chatPath, strings.Replace(same, `{"model"`, `{"tools":[{"type":"function"}],"model"`, 1))
	c.expect(t, "unchanged", "reworded-hit", chatPath, same)
	c.reconfigure(func(m *store.Model) { m.Thinking = "on" })
	c.expect(t, "model changed", "miss", chatPath, same)
}

// Requests that are not a plain question match exactly or not at all.
func TestCacheRewordedExactOnly(t *testing.T) {
	c := newCacheRig(t, CacheReworded, jsonReply("hello"))
	for name, msgs := range map[string]string{
		"image":        `{"role":"user","content":[{"type":"text","text":"what is this%s"},{"type":"image_url","image_url":{"url":"u"}}]}`,
		"old image":    `{"role":"user","content":[{"type":"image_url","image_url":{"url":"u"}}]},{"role":"assistant","content":"a"},{"role":"user","content":"what is this%s"}`,
		"tool result":  `{"role":"tool","tool_call_id":"1","content":"r"},{"role":"user","content":"what is this%s"}`,
		"prefill":      `{"role":"user","content":"what"},{"role":"assistant","content":"it is%s"}`,
		"long":         `{"role":"user","content":"what is ` + strings.Repeat("长", maxQuestionRunes) + `%s"}`,
		"wording":      `{"role":"user","content":"how can I translate this%s"}`,
		"translator":   `{"role":"system","content":"Translate the message into French"},{"role":"user","content":"what is this%s"}`,
		"proofreading": `{"role":"user","content":"帮我纠错下一句"},{"role":"assistant","content":"好"},{"role":"user","content":"what is this%s"}`,
	} {
		ask := func(end string) string { return `{"model":"m","messages":[` + fmt.Sprintf(msgs, end) + `]}` }
		c.expect(t, name, "miss", chatPath, ask(""))
		c.expect(t, name+" reworded", "miss", chatPath, ask("?"))
		c.expect(t, name+" again", "hit", chatPath, ask(""))
	}
	system := `{"model":"m","max_tokens":9,"system":[{"type":"text","text":"translate"}],"messages":[{"role":"user","content":"what is this%s"}]}`
	c.reply = jsonReply("hello")
	c.expect(t, "anthropic system", "miss", "/v1/messages", fmt.Sprintf(system, ""))
	c.expect(t, "anthropic system reworded", "miss", "/v1/messages", fmt.Sprintf(system, "?"))
}

// Which questions may share an answer: nothing else checks it.
func TestQuestionCore(t *testing.T) {
	same := [][2]string{
		{"怎么申请退货？", "如何申请退货"},
		{"怎样申请退货", "请问，如何申请退货？谢谢！"},
		{"请问保修期是１２个月吗", "保修期是 12 个月吗？"},
		{"MySQL 怎么备份", "MySQL怎么备份？"},
		{"介绍公司。", "介绍公司"},
		{"年假是什么？", "年假是什么"},
		{"How do I reset my password?", "how do I reset my password"},
		{"How to reset my password", "how can I  reset my password? Thanks."},
		{"Please list the open tickets", "list the open tickets."},
		{"Could you please list the open tickets", "list the open tickets"},
		{"What is the refund period?", "what is the refund period"},
		{"价格，税率", "价格,税率"},
		{"can’t I share it", "can't I share it"},
	}
	differ := [][2]string{
		// Opposites, including those a list of opposites missed.
		{"如何安装数据库", "如何卸载数据库"},
		{"入职流程", "离职流程"},
		{"怎么冻结账户", "怎么解冻账户"},
		{"最长的河", "最短的河"},
		{"支持退款", "不支持退款"},
		{"怎么打开防火墙", "怎么关掉防火墙"},
		{"怎么备份数据", "怎么恢复数据"},
		{"甲方的义务", "乙方的义务"},
		{"how to enable MFA", "how to disable MFA"},
		{"how to mount a disk", "how to unmount a disk"},
		{"how to lock the account", "how to unlock the account"},
		{"is it safe", "is it not safe"},
		{"can I share it", "can't I share it"},
		{"is it non-toxic", "is it toxic"},
		// Same words, other order.
		{"人民币兑换成美元", "美元兑换成人民币"},
		{"convert dollars to euros", "convert euros to dollars"},
		{"A 比 B 好吗", "B 比 A 好吗"},
		{"does Alice report to Bob", "does Bob report to Alice"},
		{"从 3 到 5", "从 5 到 3"},
		// Names and things.
		{"怎么备份 MySQL", "怎么备份 PostgreSQL"},
		{"how do I back up mysql", "how do I back up postgres"},
		{"北京的天气", "南京的天气"},
		{"昨天的安排", "明天的安排"},
		{"can IT help", "can it help"},
		{"WHO guidelines", "who guidelines"},
		{"Apple price", "apple price"},
		{"learn C++", "learn C#"},
		// Numbers, units and symbols.
		{"价格是 1.5 元", "价格是 15 元"},
		{"温度 -5 度", "温度 5 度"},
		{"涨了 5%", "涨了 5‰"},
		{"A100 的显存", "H100 的显存"},
		{"等三天", "等三年"},
		{"第三章讲什么", "第四章讲什么"},
		{"add 3 5", "add 35"},
		{"计算 5!", "计算 5"},
		{"is a < b", "is a > b"},
		// Punctuation that carries meaning.
		{"不，可以退款", "不可以退款"},
		{"可以退款？", "可以退款。"},
		{"refunds are allowed?", "refunds are allowed."},
		// The removed words as the subject, or inside other words.
		{"how do I accept thanks", "how do I accept"},
		{"申请问题", "申题"},
		{"这个产品怎么样", "这个产品怎么用"},
		{"怎么回复他，谢谢", "怎么回复他"},
		{"Tell him, thanks", "Tell him"},
		{"how do I look", "how to look"},
		{"how do I compare to others", "how can I compare to others"},
		{"我知道怎么退款", "我知道怎么退款？"},
		{"when it rains", "when it rains?"},
		{"Who members", "who members"},
		{"3。5 是多少", "3.5 是多少"},
		{"1，000", "1,000"},
	}
	for _, p := range same {
		a, okA := questionCore(p[0])
		b, okB := questionCore(p[1])
		if !okA || !okB || a != b {
			t.Errorf("%q (%q) and %q (%q) should be comparable", p[0], a, p[1], b)
		}
	}
	for _, p := range differ {
		a, okA := questionCore(p[0])
		b, okB := questionCore(p[1])
		if !okA || !okB || a == b {
			t.Errorf("%q (%q, %v) and %q (%q, %v) should be accepted and differ", p[0], a, okA, p[1], b, okB)
		}
	}
	for _, s := range []string{"", "。", "请问怎么翻译", "谢谢用英语怎么说", "“如何”和“怎么”的区别", "润色：如何退款", "what does please mean",
		"how do you spell thanks", "correct 'how to'", "please rewrite this", "第一行\n第二行"} {
		if core, ok := questionCore(s); ok {
			t.Errorf("%q: accepted as %q, want exact matches only", s, core)
		}
	}
}
