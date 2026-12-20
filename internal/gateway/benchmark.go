// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/bench"
	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// BenchmarkUpstreams are the upstreams of m that a benchmark loads: those in
// rotation that speak the OpenAI API, which self-hosted engines do.
func BenchmarkUpstreams(m *store.Model) []store.Upstream {
	return slices.DeleteFunc(slices.Clone(m.Upstreams), func(u store.Upstream) bool {
		return !u.Routable() || adapter.IsCloud(u.Provider)
	})
}

// BenchmarkSender sends a benchmark's requests straight to ups: they need no
// key, use no budget, are not logged as calls, and do not wait in the model's
// queue, whose limit is what the benchmark is to find. They do count as
// running requests, so that real ones go to the less loaded upstream.
func (g *Gateway) BenchmarkSender(ups []store.Upstream) bench.Sender {
	return func(ctx context.Context, body map[string]any) (*http.Response, func(), error) {
		u, done, ok := g.Balancer.Pick(ups, nil, time.Now())
		if !ok {
			return nil, nil, errors.New("no upstream in rotation")
		}
		call, err := adapter.Prepare(adapter.Upstream{Provider: u.Provider, URL: u.URL, APIKey: u.APIKey, Model: u.UpstreamModel},
			"/v1/chat/completions", body, nil)
		if err != nil {
			done()
			return nil, nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, call.URL, bytes.NewReader(call.Body))
		if err != nil {
			done()
			return nil, nil, err
		}
		req.Header = call.Header
		resp, err := g.HTTP.Do(req)
		if err != nil {
			done()
			return nil, nil, err
		}
		return resp, done, nil
	}
}
