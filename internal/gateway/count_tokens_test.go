// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// The route reaches countTokens (the key check answers), not the /v1/ catch-all.
func TestCountTokensRoute(t *testing.T) {
	mux := http.NewServeMux()
	(&Gateway{}).Register(mux)
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{"POST", "/v1/messages/count_tokens", 401},
		{"POST", "/v1/messages/count_tokens?beta=true", 401},
		{"GET", "/v1/messages/count_tokens", 405},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, strings.NewReader("{}")))
		if rec.Code != c.status {
			t.Errorf("%s %s: %d %s, want %d", c.method, c.path, rec.Code, rec.Body, c.status)
		}
	}
}

func TestCountTokens(t *testing.T) {
	var vllmHits atomic.Int32
	vllm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tokenize" {
			http.NotFound(w, r)
			return
		}
		vllmHits.Add(1)
		_, _ = w.Write([]byte(`{"count": 31, "max_model_len": 32768, "tokens": []}`))
	}))
	defer vllm.Close()
	anthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages/count_tokens" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"input_tokens": 12}`))
	}))
	defer anthropic.Close()
	noTokenize := httptest.NewServer(http.NotFoundHandler()) // a cloud OpenAI-compatible API
	defer noTokenize.Close()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer broken.Close()
	huge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"count": 1, "tokens": [` + strings.Repeat("1,", maxCountResponse/2) + `1]}`))
	}))
	defer huge.Close()

	vllmUp := store.Upstream{Provider: "openai", URL: vllm.URL + "/v1", UpstreamModel: "qwen"}
	body := map[string]any{"model": "public", "messages": []any{map[string]any{"role": "user", "content": "hi"}}}
	cases := []struct {
		name     string
		ups      []store.Upstream
		want     int
		err      error // nil, errNoCounter, errCountTooLarge, or errSome (any other failure)
		vllmHits int32
	}{
		{"vllm", []store.Upstream{vllmUp}, 31, nil, 1},
		{"anthropic", []store.Upstream{{Provider: "anthropic", URL: anthropic.URL, UpstreamModel: "claude"}}, 12, nil, 0},
		{"skips non-counting and failing upstreams", []store.Upstream{
			{Provider: "gemini", URL: "http://127.0.0.1:1"},
			{Provider: "openai", URL: noTokenize.URL + "/v1"},
			{Provider: "openai", URL: broken.URL + "/v1"},
			vllmUp,
		}, 31, nil, 1},
		{"none can count", []store.Upstream{{Provider: "openai", URL: noTokenize.URL + "/v1"}, {Provider: "azure", URL: "http://127.0.0.1:1"}}, 0, errNoCounter, 0},
		{"no upstreams", nil, 0, errNoCounter, 0},
		{"upstream failure", []store.Upstream{{Provider: "openai", URL: broken.URL + "/v1"}}, 0, errSome, 0},
		{"response too large", []store.Upstream{{Provider: "openai", URL: huge.URL + "/v1"}}, 0, errCountTooLarge, 0},
	}
	for _, c := range cases {
		vllmHits.Store(0)
		g := testGateway()
		m := model(c.ups...)
		r := httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", strings.NewReader(""))
		n, err := g.count(r, m, body)
		switch {
		case n != c.want:
			t.Errorf("%s: count %d, want %d", c.name, n, c.want)
		case c.err == nil && err != nil, c.err == errSome && (err == nil || errors.Is(err, errNoCounter)),
			c.err != nil && c.err != errSome && !errors.Is(err, c.err):
			t.Errorf("%s: err %v, want %v", c.name, err, c.err)
		case vllmHits.Load() != c.vllmHits:
			t.Errorf("%s: vLLM hit %d times, want %d", c.name, vllmHits.Load(), c.vllmHits)
		}
	}
}

var errSome = errors.New("any upstream failure")
