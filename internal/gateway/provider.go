// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"net/http"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Provider glue: which upstreams can serve an endpoint, and how a request
// is shaped for one. Format conversion lives in package adapter.

// supportedUpstreams drops upstreams whose provider cannot serve path (e.g.
// embeddings on a Gemini upstream), so they are never sent a request.
func supportedUpstreams(ups []store.Upstream, path string) []store.Upstream {
	out := make([]store.Upstream, 0, len(ups))
	for _, u := range ups {
		if adapter.Supports(u.Provider, path) {
			out = append(out, u)
		}
	}
	return out
}

// prepareCall builds the upstream request body, URL and auth headers for u
// and the response converter (passthrough when formats match), applying m's
// thinking mode.
func prepareCall(m *store.Model, u store.Upstream, req *request, client http.Header) (*adapter.Call, error) {
	return adapter.Prepare(adapter.Upstream{Provider: u.Provider, URL: u.URL, APIKey: u.APIKey, Model: u.UpstreamModel, Thinking: m.Thinking},
		req.ep.upstreamPath(), req.body, client)
}
