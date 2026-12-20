// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMetricsAuth(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	cases := []struct {
		name, token, remote, auth, xff string
		want                           int
	}{
		{"no token, loopback", "", "127.0.0.1:5000", "", "", 200},
		{"no token, ipv6 loopback", "", "[::1]:5000", "", "", 200},
		{"no token, remote", "", "10.0.0.8:5000", "", "", 403},
		{"no token, proxied via loopback", "", "127.0.0.1:5000", "", "203.0.113.9", 403},
		{"token, missing", "s3cret", "127.0.0.1:5000", "", "", 401},
		{"token, wrong", "s3cret", "10.0.0.8:5000", "Bearer nope", "", 401},
		{"token, right", "s3cret", "10.0.0.8:5000", "Bearer s3cret", "", 200},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "/metrics", nil)
		req.RemoteAddr = c.remote
		if c.auth != "" {
			req.Header.Set("Authorization", c.auth)
		}
		if c.xff != "" {
			req.Header.Set("X-Forwarded-For", c.xff)
		}
		rec := httptest.NewRecorder()
		metricsAuth(c.token, ok).ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, rec.Code, c.want)
		}
	}
}
