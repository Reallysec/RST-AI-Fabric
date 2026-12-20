// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// A translated Anthropic stream cut before message_delta must not be billed
// from the zero usage of message_start.
func TestMeterAnthropicStreamCutShort(t *testing.T) {
	h := newPIIHarness(t, SafetyConfig{Action: "block"}, sseReply(
		oaDelta("content", "一"),
		oaDelta("content", "二"),
		oaDelta("content", "三"),
		// upstream dies: no finish_reason, no usage, no [DONE]
	))
	body := `{"model":"m","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"请数到三，并且说明每个数字的含义，越详细越好。"}]}`
	w, l := h.do(t, "/v1/messages", body)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if l.CompletionTokens < 3 {
		t.Errorf("completion tokens = %d, want an estimate of at least 3", l.CompletionTokens)
	}
	if l.PromptTokens == 0 {
		t.Errorf("prompt tokens = 0, want an estimate from the request size")
	}
}

// Anthropic passthrough: cached input counts as prompt tokens.
func TestMeterAnthropicCacheTokens(t *testing.T) {
	h := newPIIHarness(t, SafetyConfig{Action: "block"}, func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],
			"stop_reason":"end_turn","usage":{"input_tokens":3,"cache_creation_input_tokens":100,"cache_read_input_tokens":1000,"output_tokens":7}}`))
	}).anthropicUpstream()
	w, l := h.do(t, "/v1/messages", `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if l.PromptTokens != 1103 || l.CompletionTokens != 7 {
		t.Errorf("metered %d/%d, want 1103/7", l.PromptTokens, l.CompletionTokens)
	}
}

// Anthropic passthrough stream cut after message_start: the prompt count from
// message_start is kept, the output is estimated, not the placeholder 1.
func TestMeterAnthropicPassthroughStreamCut(t *testing.T) {
	ev := func(typ, data string) string { return "event: " + typ + "\ndata: " + data + "\n" }
	h := newPIIHarness(t, SafetyConfig{Action: "block"}, sseReply(
		ev("message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"usage":{"input_tokens":50,"cache_read_input_tokens":500,"output_tokens":1}}}`),
		ev("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
		ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a"}}`),
		ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"b"}}`),
		ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"c"}}`),
	)).anthropicUpstream()
	w, l := h.do(t, "/v1/messages", `{"model":"m","max_tokens":10,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if l.PromptTokens != 550 {
		t.Errorf("prompt tokens = %d, want 550 from message_start", l.PromptTokens)
	}
	if l.CompletionTokens < 3 {
		t.Errorf("completion tokens = %d, want an estimate of at least 3", l.CompletionTokens)
	}
}

// stallingUpstream sends head, then stalls until stop is called; started is
// closed once head is on the wire. stop must run before the upstream server
// closes (defer it in the test).
func stallingUpstream(ctype, head string, extra http.Header) (up func(http.ResponseWriter, string), started <-chan struct{}, stop func()) {
	st, done := make(chan struct{}), make(chan struct{})
	return func(w http.ResponseWriter, _ string) {
		for k, v := range extra {
			w.Header()[k] = v
		}
		w.Header().Set("Content-Type", ctype)
		_, _ = io.WriteString(w, head)
		w.(http.Flusher).Flush()
		close(st)
		<-done
	}, st, func() { close(done) }
}

// doCancelled sends body and cancels the client's request once the upstream
// has started answering.
func (h *piiHarness) doCancelled(t *testing.T, path, body string, started <-chan struct{}) (*httptest.ResponseRecorder, store.RequestLog) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-started
		time.Sleep(50 * time.Millisecond) // let the gateway relay what was sent
		cancel()
	}()
	var ep endpoint
	for _, e := range endpoints {
		if e.path == path {
			ep = e
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(ctx)
	h.g.handle(w, r, ep, &store.APIKey{ID: "k", ProjectID: "p", Status: "active", Priority: "normal"})
	select {
	case l := <-h.g.Recorder.ch:
		return w, l
	case <-time.After(2 * time.Second):
		t.Fatal("no request log recorded")
	}
	return nil, store.RequestLog{}
}

// A client that goes away mid-stream is logged as a disconnect, not as an
// upstream interruption.
func TestMeterStreamClientDisconnect(t *testing.T) {
	up, started, stop := stallingUpstream("text/event-stream", oaDelta("content", "一")+"\n", nil)
	defer stop()
	h := newPIIHarness(t, SafetyConfig{Action: "block"}, up)
	_, l := h.doCancelled(t, "/v1/chat/completions", `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`, started)
	if l.Error == nil || *l.Error != "client disconnected" {
		t.Fatalf("error = %v, want client disconnected", l.Error)
	}
	if l.PromptTokens == 0 || l.CompletionTokens < 1 {
		t.Errorf("usage not estimated: prompt %d completion %d", l.PromptTokens, l.CompletionTokens)
	}
}

// A non-stream call cancelled while the answer is being read is billed the
// prompt estimate, not 0.
func TestMeterNonStreamCancelledMidRead(t *testing.T) {
	up, started, stop := stallingUpstream("application/json", `{"id":"c1","choices":[`, http.Header{"Content-Length": {"100000"}})
	defer stop()
	h := newPIIHarness(t, SafetyConfig{Action: "block"}, up)
	body := `{"model":"m","messages":[{"role":"user","content":"请详细解释一下这个问题的背景和原因。"}]}`
	w, l := h.doCancelled(t, "/v1/chat/completions", body, started)
	if w.Code != http.StatusBadGateway || l.StatusCode != http.StatusBadGateway {
		t.Fatalf("status %d (log %d), want 502", w.Code, l.StatusCode)
	}
	if want := len(body) / 3; l.PromptTokens != want {
		t.Errorf("prompt tokens = %d, want estimate %d", l.PromptTokens, want)
	}
}
