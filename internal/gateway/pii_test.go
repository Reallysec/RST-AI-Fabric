// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/safety"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Synthetic, checksum-valid values (see internal/safety/pii_test.go).
var (
	tPhone = "13812345678"
	tID    = "11010519900307" + "123" + string(safety.IDChecksum("11010519900307123"))
	tCard  = luhnComplete("622202000012345")
)

func luhnComplete(prefix string) string {
	for d := byte('0'); d <= '9'; d++ {
		s := prefix + string(d)
		sum, dbl := 0, false
		for i := len(s) - 1; i >= 0; i-- {
			n := int(s[i] - '0')
			if dbl {
				if n *= 2; n > 9 {
					n -= 9
				}
			}
			sum, dbl = sum+n, !dbl
		}
		if sum%10 == 0 {
			return s
		}
	}
	panic("unreachable")
}

// piiHarness is a gateway in front of a fake upstream, with content capture on.
type piiHarness struct {
	g        *Gateway
	mu       sync.Mutex
	received []string // request bodies seen by the upstream
}

func newPIIHarness(t *testing.T, cfg SafetyConfig, upstream func(w http.ResponseWriter, body string)) *piiHarness {
	t.Helper()
	h := &piiHarness{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.received = append(h.received, string(b))
		h.mu.Unlock()
		upstream(w, string(b))
	}))
	t.Cleanup(up.Close)
	cat := NewCatalog(nil)
	m := &store.Model{ID: "m1", Name: "m", Enabled: true,
		Upstreams: []store.Upstream{{ID: "u1", URL: up.URL + "/v1", UpstreamModel: "m", Weight: 1, Enabled: true}}}
	cat.models = map[string]*store.Model{"m": m}
	cat.modelList = []*store.Model{m}
	cat.budgets = map[string]store.ProjectBudget{"p": {RecordContent: true}}
	cat.loadedAt = time.Now().Add(time.Hour) // never reload from the (absent) store
	h.g = New(cat, NewRecorder(nil), nil, time.Second, nil)
	h.g.SetSafety(cfg)
	return h
}

// anthropicUpstream makes the upstream speak Anthropic, so /v1/messages passes
// through unconverted (an OpenAI-compatible upstream would get a translated body).
func (h *piiHarness) anthropicUpstream() *piiHarness {
	h.g.Catalog.models["m"].Upstreams[0].Provider = "anthropic"
	return h
}

func (h *piiHarness) do(t *testing.T, path, body string) (*httptest.ResponseRecorder, store.RequestLog) {
	t.Helper()
	var ep endpoint
	for _, e := range endpoints {
		if e.path == path {
			ep = e
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	h.g.handle(w, r, ep, &store.APIKey{ID: "k", ProjectID: "p", Status: "active", Priority: "normal"})
	select {
	case l := <-h.g.Recorder.ch:
		return w, l
	case <-time.After(time.Second):
		t.Fatal("no request log recorded")
	}
	return nil, store.RequestLog{}
}

func piiOn(action string, output bool, types ...string) SafetyConfig {
	if len(types) == 0 {
		types = []string{"phone", "id_card", "bank_card", "email"}
	}
	return SafetyConfig{Action: "block", PII: &PIIConfig{Enabled: true, Types: types, Action: action, MaskStyle: "placeholder", MaskOutput: output}}
}

func jsonReply(content string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "application/json")
		b, _ := json.Marshal(map[string]any{"id": "c1", "object": "chat.completion",
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": content}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 5, "completion_tokens": 3}})
		_, _ = w.Write(b)
	}
}

func assertNoRaw(t *testing.T, where, s string) {
	t.Helper()
	for _, v := range []string{tPhone, tID, tCard, "zhang.san@example.com"} {
		if strings.Contains(s, v) {
			t.Errorf("%s contains raw value %s: %s", where, v, s)
		}
	}
}

func TestPIIMaskRequestOpenAI(t *testing.T) {
	h := newPIIHarness(t, piiOn("mask", false), jsonReply("ok"))
	body := `{"model":"m","messages":[
		{"role":"system","content":"客户电话 ` + tPhone + `"},
		{"role":"user","content":[{"type":"text","text":"身份证` + tID + `，卡号 ` + tCard + `"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]},
		{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"phone\":` + tPhone + `,\"email\":\"zhang.san@example.com\"}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"{\"card\":\"` + tCard + `\"}"}
	],"seed":12345}`
	w, l := h.do(t, "/v1/chat/completions", body)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if got := w.Header().Get("X-PII-Masked"); got != "6" {
		t.Errorf("X-PII-Masked = %q, want 6", got)
	}
	sent := h.received[0]
	assertNoRaw(t, "upstream request", sent)
	for _, want := range []string{"客户电话 [手机号]", "身份证[身份证号]，卡号 [银行卡号]", `\"phone\":\"[手机号]\"`, `\"email\":\"[邮箱]\"`, `"seed":12345`, "data:image/png;base64,AAAA"} {
		if !strings.Contains(sent, want) {
			t.Errorf("upstream request missing %s: %s", want, sent)
		}
	}
	// Tool arguments remain valid JSON after masking a bare number.
	var parsed struct {
		Messages []struct {
			ToolCalls []struct {
				Function struct{ Arguments string } `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(sent), &parsed); err != nil {
		t.Fatal(err)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(parsed.Messages[2].ToolCalls[0].Function.Arguments), &args); err != nil || args["phone"] != "[手机号]" {
		t.Errorf("arguments = %q (%v)", parsed.Messages[2].ToolCalls[0].Function.Arguments, err)
	}
	if l.Content == nil {
		t.Fatal("content not captured")
	}
	assertNoRaw(t, "captured request", l.Content.Request)
}

func TestPIIMaskRequestAnthropic(t *testing.T) {
	h := newPIIHarness(t, piiOn("mask", false), jsonReply("ok")).anthropicUpstream()
	body := `{"model":"m","max_tokens":10,"system":[{"type":"text","text":"卡 ` + tCard + `"}],"messages":[
		{"role":"user","content":[{"type":"text","text":"我的手机是+86 138 1234 5678"}]},
		{"role":"assistant","content":[{"type":"tool_use","id":"tu_1","name":"crm","input":{"id_number":"` + tID + `"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":[{"type":"text","text":"found ` + tPhone + `"}]}]}
	]}`
	w, _ := h.do(t, "/v1/messages", body)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	sent := h.received[0]
	assertNoRaw(t, "upstream request", sent)
	if strings.Contains(sent, "138 1234 5678") {
		t.Errorf("grouped phone leaked: %s", sent)
	}
	for _, want := range []string{"卡 [银行卡号]", "我的手机是[手机号]", `"id_number":"[身份证号]"`, "found [手机号]", `"tool_use_id":"tu_1"`} {
		if !strings.Contains(sent, want) {
			t.Errorf("upstream request missing %s: %s", want, sent)
		}
	}
}

func TestPIIMaskAnthropicTextDocument(t *testing.T) {
	// A plain-text document keeps its text in source.data, next to base64
	// payloads that must stay untouched.
	h := newPIIHarness(t, piiOn("mask", false), jsonReply("ok")).anthropicUpstream()
	body := `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":[
		{"type":"document","source":{"type":"text","media_type":"text/plain","data":"手机 ` + tPhone + `"}},
		{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + tPhone + `"}}]}]}`
	w, _ := h.do(t, "/v1/messages", body)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	sent := h.received[0]
	if !strings.Contains(sent, "手机 [手机号]") {
		t.Errorf("text document not masked: %s", sent)
	}
	if !strings.Contains(sent, `"data":"`+tPhone+`"`) {
		t.Errorf("base64 payload altered: %s", sent)
	}
}

func TestPIIBlock(t *testing.T) {
	h := newPIIHarness(t, piiOn("block", false), jsonReply("ok"))
	w, l := h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"卡号`+tCard+` 电话`+tPhone+`"}]}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"pii_blocked"`) {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "mobile number, bank card number") {
		t.Errorf("message must list the kinds: %s", w.Body)
	}
	assertNoRaw(t, "error response", w.Body.String())
	if l.Error == nil || !strings.HasPrefix(*l.Error, "pii_blocked:") {
		t.Fatalf("log error = %v", l.Error)
	}
	assertNoRaw(t, "log error", *l.Error)
	if l.Content != nil || len(h.received) != 0 {
		t.Error("blocked request must not be captured or forwarded")
	}
	// Anthropic error shape.
	w, _ = h.do(t, "/v1/messages", `{"model":"m","messages":[{"role":"user","content":"`+tID+`"}]}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "pii_blocked: request contains personal information (resident ID number)") {
		t.Fatalf("anthropic: %d %s", w.Code, w.Body)
	}
	// Clean requests pass.
	if w, _ := h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"订单 20240601001 共 12345 元"}]}`); w.Code != 200 {
		t.Fatalf("clean request: %d %s", w.Code, w.Body)
	}
}

func TestPIIDisabledAndBackwardCompatible(t *testing.T) {
	var cfg SafetyConfig // a setting stored before PII existed
	if err := json.Unmarshal([]byte(`{"enabled":true,"action":"mask","words":["机密"]}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.PII != nil {
		t.Fatal("missing pii must decode as nil")
	}
	h := newPIIHarness(t, cfg, jsonReply("ok"))
	w, _ := h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"机密 `+tPhone+`"}]}`)
	if w.Code != 200 || !strings.Contains(h.received[0], "*** "+tPhone) || w.Header().Get("X-PII-Masked") != "" {
		t.Fatalf("keywords masked, PII untouched expected: %s", h.received[0])
	}
	// Enabled but no types selected = off.
	h.g.SetSafety(SafetyConfig{PII: &PIIConfig{Enabled: true, Action: "mask"}})
	if h.g.safety.Load() != nil {
		t.Fatal("PII without types must compile to nothing")
	}
	// Only selected kinds are masked.
	h.g.SetSafety(piiOn("mask", false, "bank_card"))
	h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"`+tPhone+` `+tCard+`"}]}`)
	if got := h.received[len(h.received)-1]; !strings.Contains(got, tPhone+" [银行卡号]") {
		t.Fatalf("only cards expected: %s", got)
	}
}

func TestPIIPartialStyle(t *testing.T) {
	cfg := piiOn("mask", false)
	cfg.PII.MaskStyle = "partial"
	h := newPIIHarness(t, cfg, jsonReply("ok"))
	h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"电话`+tPhone+`"}]}`)
	if !strings.Contains(h.received[0], "电话138****5678") {
		t.Fatalf("partial: %s", h.received[0])
	}
}

func TestPIIOutputNonStreaming(t *testing.T) {
	reply := "请联系 " + tPhone + " 或 zhang.san@example.com"
	// Output masking off: the client gets the model's text, the log does not.
	h := newPIIHarness(t, piiOn("mask", false), jsonReply(reply))
	w, l := h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	if !strings.Contains(w.Body.String(), tPhone) {
		t.Fatalf("output must pass through when mask_output is off: %s", w.Body)
	}
	assertNoRaw(t, "captured response", l.Content.Response)

	h = newPIIHarness(t, piiOn("mask", true), jsonReply(reply))
	w, l = h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	assertNoRaw(t, "client response", w.Body.String())
	if !strings.Contains(w.Body.String(), "请联系 [手机号] 或 [邮箱]") || !strings.Contains(w.Body.String(), `"prompt_tokens":5`) {
		t.Fatalf("masked response: %s", w.Body)
	}
	if l.PromptTokens != 5 || l.CompletionTokens != 3 {
		t.Errorf("usage lost: %+v", l)
	}
	assertNoRaw(t, "captured response", l.Content.Response)

	// Responses without findings are relayed byte for byte.
	h = newPIIHarness(t, piiOn("mask", true), func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"<b>hi</b>"}}],  "usage":{"total_tokens":1}}`))
	})
	if w, _ := h.do(t, "/v1/chat/completions", `{"model":"m","messages":[]}`); w.Body.String() != `{"choices":[{"message":{"content":"<b>hi</b>"}}],  "usage":{"total_tokens":1}}` {
		t.Fatalf("unchanged body rewritten: %s", w.Body)
	}
}

func sseReply(lines ...string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		for _, l := range lines {
			_, _ = io.WriteString(w, l+"\n")
			fl.Flush()
		}
	}
}

func oaDelta(field, text string) string {
	b, _ := json.Marshal(map[string]any{"id": "c1", "object": "chat.completion.chunk", "model": "m",
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{field: text}, "finish_reason": nil}}})
	return "data: " + string(b) + "\n"
}

// streamText concatenates the delta texts of an OpenAI stream.
func streamText(t *testing.T, body string) (content, args string) {
	t.Helper()
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var c struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Function struct{ Arguments string } `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatalf("bad chunk %q: %v", data, err)
		}
		for _, ch := range c.Choices {
			content += ch.Delta.Content
			for _, tc := range ch.Delta.ToolCalls {
				args += tc.Function.Arguments
			}
		}
	}
	return content, args
}

func TestPIIOutputStreamAcrossChunks(t *testing.T) {
	finish := `data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n"
	usage := `data: {"id":"c1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":4,"completion_tokens":9}}` + "\n"
	h := newPIIHarness(t, piiOn("mask", true), sseReply(
		oaDelta("content", "电话是"),
		oaDelta("content", tPhone[:2]),
		oaDelta("content", tPhone[2:7]),
		oaDelta("content", tPhone[7:]+"，卡号 "+tCard[:4]+" "),
		oaDelta("content", tCard[4:8]+" "+tCard[8:12]+" "+tCard[12:]),
		finish, usage, "data: [DONE]\n",
	))
	w, l := h.do(t, "/v1/chat/completions", `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	content, _ := streamText(t, w.Body.String())
	if content != "电话是[手机号]，卡号 [银行卡号]" {
		t.Fatalf("stream content = %q\n%s", content, w.Body)
	}
	assertNoRaw(t, "stream", w.Body.String())
	if strings.Contains(w.Body.String(), tCard[4:8]+" "+tCard[8:12]) {
		t.Errorf("card fragments leaked: %s", w.Body)
	}
	if !strings.HasSuffix(strings.TrimRight(w.Body.String(), "\n"), "data: [DONE]") {
		t.Errorf("stream must end with [DONE]: %q", w.Body)
	}
	if l.PromptTokens != 4 || l.CompletionTokens != 9 {
		t.Errorf("usage: %+v", l)
	}
	assertNoRaw(t, "captured stream", l.Content.Response)
	if l.Content.Response != content {
		t.Errorf("captured %q, want %q", l.Content.Response, content)
	}
}

func TestPIIOutputStreamDataWithoutSpace(t *testing.T) {
	// "data:" without the optional space is valid SSE: it must be masked and metered too.
	nospace := func(s string) string { return "data:" + strings.TrimPrefix(s, "data: ") }
	h := newPIIHarness(t, piiOn("mask", true), sseReply(
		nospace(oaDelta("content", "电话 "+tPhone[:5])),
		nospace(oaDelta("content", tPhone[5:]+" 。")),
		`data:{"id":"c1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":11}}`+"\n",
		"data:[DONE]\n",
	))
	w, l := h.do(t, "/v1/chat/completions", `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	assertNoRaw(t, "stream", w.Body.String())
	if content, _ := streamText(t, w.Body.String()); content != "电话 [手机号] 。" {
		t.Fatalf("content = %q\n%s", content, w.Body)
	}
	if l.PromptTokens != 7 || l.CompletionTokens != 11 {
		t.Errorf("usage: prompt %d completion %d", l.PromptTokens, l.CompletionTokens)
	}
	if l.TTFTMS == nil {
		t.Error("TTFT not recorded")
	}
	assertNoRaw(t, "captured stream", l.Content.Response)
}

func TestPIIOutputStreamReasoning(t *testing.T) {
	// Newer vLLM streams reasoning in delta.reasoning.
	h := newPIIHarness(t, piiOn("mask", true), sseReply(
		oaDelta("reasoning", "用户电话 "+tPhone[:5]),
		oaDelta("reasoning", tPhone[5:]+" 。"),
		oaDelta("content", "好的"),
		"data: [DONE]\n",
	))
	w, _ := h.do(t, "/v1/chat/completions", `{"model":"m","stream":true,"messages":[]}`)
	assertNoRaw(t, "stream", w.Body.String())
	if !strings.Contains(w.Body.String(), "[手机号]") {
		t.Fatalf("reasoning not masked: %s", w.Body)
	}
}

func TestPIIOutputStreamHeldUntilDone(t *testing.T) {
	// No finish_reason chunk: held text is released before [DONE], and a run
	// that turns out to be a longer number is released unmasked.
	h := newPIIHarness(t, piiOn("mask", true), sseReply(
		oaDelta("content", "编号 "+tPhone[:6]),
		oaDelta("content", tPhone[6:]+"9"),
		oaDelta("content", " 以及 "+tPhone[:5]),
		"data: [DONE]\n",
	))
	w, _ := h.do(t, "/v1/chat/completions", `{"model":"m","stream":true,"messages":[]}`)
	content, _ := streamText(t, w.Body.String())
	if content != "编号 "+tPhone+"9 以及 "+tPhone[:5] {
		t.Fatalf("content = %q\n%s", content, w.Body)
	}
	// And a whole number held at end of stream (no [DONE]) is still masked.
	h = newPIIHarness(t, piiOn("mask", true), sseReply(oaDelta("content", "号码"), oaDelta("content", tPhone)))
	w, _ = h.do(t, "/v1/chat/completions", `{"model":"m","stream":true,"messages":[]}`)
	if content, _ := streamText(t, w.Body.String()); content != "号码[手机号]" {
		t.Fatalf("eof flush = %q\n%s", content, w.Body)
	}
}

func TestPIIOutputStreamToolArguments(t *testing.T) {
	tc := func(args string, finish any) string {
		b, _ := json.Marshal(map[string]any{"id": "c1", "choices": []any{map[string]any{"index": 0, "finish_reason": finish,
			"delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"arguments": args}}}}}}})
		return "data: " + string(b) + "\n"
	}
	h := newPIIHarness(t, piiOn("mask", true), sseReply(
		tc(`{"phone":"`+tPhone[:4], nil),
		tc(tPhone[4:], nil),
		`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`+"\n",
		"data: [DONE]\n",
	))
	w, _ := h.do(t, "/v1/chat/completions", `{"model":"m","stream":true,"messages":[]}`)
	_, args := streamText(t, w.Body.String())
	if args != `{"phone":"[手机号]` {
		t.Fatalf("args = %q\n%s", args, w.Body)
	}
}

func TestPIIOutputStreamAnthropic(t *testing.T) {
	ev := func(typ, data string) string { return "event: " + typ + "\ndata: " + data + "\n" }
	delta := func(text string) string {
		b, _ := json.Marshal(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": text}})
		return ev("content_block_delta", string(b))
	}
	h := newPIIHarness(t, piiOn("mask", true), sseReply(
		ev("message_start", `{"type":"message_start","message":{"usage":{"input_tokens":7}}}`),
		ev("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
		delta("身份证 "+tID[:9]),
		delta(tID[9:]),
		ev("content_block_stop", `{"type":"content_block_stop","index":0}`),
		ev("message_delta", `{"type":"message_delta","usage":{"output_tokens":5}}`),
		ev("message_stop", `{"type":"message_stop"}`),
	)).anthropicUpstream()
	w, l := h.do(t, "/v1/messages", `{"model":"m","stream":true,"max_tokens":5,"messages":[]}`)
	body := w.Body.String()
	assertNoRaw(t, "anthropic stream", body)
	var text string
	sc := bufio.NewScanner(strings.NewReader(body))
	var lastEvent string
	for sc.Scan() {
		line := sc.Text()
		if e, ok := strings.CutPrefix(line, "event: "); ok {
			lastEvent = e
			continue
		}
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var c struct {
			Type  string `json:"type"`
			Delta struct {
				Text string `json:"text"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatalf("bad data %q", data)
		}
		if c.Type != lastEvent {
			t.Fatalf("event %q paired with data type %q:\n%s", lastEvent, c.Type, body)
		}
		text += c.Delta.Text
	}
	if text != "身份证 [身份证号]" {
		t.Fatalf("text = %q\n%s", text, body)
	}
	if strings.Index(body, "[身份证号]") > strings.Index(body, "content_block_stop") {
		t.Errorf("held text must be flushed before content_block_stop:\n%s", body)
	}
	if l.PromptTokens != 7 || l.CompletionTokens != 5 {
		t.Errorf("usage: %+v", l)
	}
}

func TestPIIEscapedJSON(t *testing.T) {
	// "电话" (电话) is escaped in the JSON text, so the raw text reads
	// "...话13812345678" where the number looks glued to a word.
	escaped := `{\"note\":\"\\u7535\\u8bdd` + tPhone + `\"}`
	h := newPIIHarness(t, piiOn("mask", false), func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"电话`+tPhone+`"}}]}`)
	})
	w, l := h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"tool","tool_call_id":"c","content":"`+escaped+`"}]}`)
	assertNoRaw(t, "upstream request", h.received[0])
	if w.Header().Get("X-PII-Masked") != "1" {
		t.Errorf("X-PII-Masked = %q", w.Header().Get("X-PII-Masked"))
	}
	if !strings.Contains(w.Body.String(), tPhone) {
		t.Errorf("output masking is off; client should get the reply as is: %s", w.Body)
	}
	assertNoRaw(t, "captured response", l.Content.Response)

	h = newPIIHarness(t, piiOn("block", false), jsonReply("ok"))
	if w, _ := h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"tool","tool_call_id":"c","content":"`+escaped+`"}]}`); w.Code != 400 {
		t.Fatalf("escaped value must be blocked: %d %s", w.Code, w.Body)
	}
}

func TestMaskPIIText(t *testing.T) {
	out, counts := MaskPIIText("电话 "+tPhone+"，"+tPhone, []string{"phone"}, "partial")
	if out != "电话 138****5678，138****5678" || counts["phone"] != 2 {
		t.Fatalf("%q %v", out, counts)
	}
	before := PIICounters().Input["phone"]
	h := newPIIHarness(t, piiOn("mask", false), jsonReply("ok"))
	h.do(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"`+tPhone+`"}]}`)
	if PIICounters().Input["phone"] != before+1 {
		t.Fatal("input counter not incremented")
	}
}
