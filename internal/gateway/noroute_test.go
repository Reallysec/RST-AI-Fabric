// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNoRoute(t *testing.T) {
	mux := http.NewServeMux()
	(&Gateway{}).Register(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>")) })

	cases := []struct {
		method, path string
		status       int
		anthropic    bool
		code         string
	}{
		{"POST", "/v1/messages/batches", 404, true, "endpoint_not_found"},
		{"POST", "/v1/messages/batches?beta=true", 404, true, "endpoint_not_found"},
		{"POST", "/v1/moderations", 404, false, "endpoint_not_found"},
		{"GET", "/v1/audio/speech", 405, false, "method_not_allowed"},
		{"GET", "/v1/chat/completions", 405, false, "method_not_allowed"},
		{"GET", "/v1/messages", 405, true, "method_not_allowed"},
		{"POST", "/v1/models", 405, false, "method_not_allowed"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != c.status {
			t.Errorf("%s %s: status %d, want %d", c.method, c.path, rec.Code, c.status)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s %s: content type %q", c.method, c.path, ct)
		}
		var body struct {
			Type  string `json:"type"`
			Error struct {
				Type    string `json:"type"`
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s %s: %v", c.method, c.path, err)
		}
		if c.anthropic {
			if body.Type != "error" || body.Error.Type == "" {
				t.Errorf("%s %s: not an Anthropic error: %s", c.method, c.path, rec.Body)
			}
		} else if body.Error.Code != c.code {
			t.Errorf("%s %s: code %q, want %q", c.method, c.path, body.Error.Code, c.code)
		}
	}

	// The console still owns everything outside /v1.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/keys", nil))
	if rec.Body.String() != "<html>" {
		t.Errorf("/keys: %q", rec.Body)
	}
}
