// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// upstreamClient checks upstreams from the console.
var upstreamClient = adapter.NewClient(http.DefaultTransport)

// servesMedia reports whether an OpenAI-compatible upstream that has no model
// list serves an image or audio endpoint. A GET of a POST-only route answers
// 405 and runs nothing; under a wrong base URL every path is a 404, so that
// mistake is still reported.
func servesMedia(ctx context.Context, u store.Upstream) bool {
	if adapter.Normalize(u.Provider) != adapter.OpenAI {
		return false
	}
	base, query, _ := strings.Cut(u.URL, "?")
	for _, path := range []string{"/images/generations", "/images/edits", "/audio/transcriptions", "/audio/speech"} {
		target := strings.TrimRight(base, "/") + path
		if query != "" {
			target += "?" + query
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return false
		}
		if u.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+u.APIKey)
		}
		resp, err := upstreamClient.Do(req)
		if err != nil {
			return false
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusMethodNotAllowed {
			return true
		}
	}
	return false
}
