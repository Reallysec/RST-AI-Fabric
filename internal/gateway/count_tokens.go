// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	// maxCountResponse bounds a token count response: vLLM's /tokenize also
	// returns the token ids, a few MB for a long context.
	maxCountResponse = 16 << 20
	// countTimeout bounds one count across all upstreams tried.
	countTimeout = 30 * time.Second
	// maxCountInflight caps concurrent counts gateway-wide. Counting renders the
	// chat template and tokenizes in the vLLM API process, beside inference
	// preprocessing; it is not charged to a key's RPM, so this is its guard.
	maxCountInflight = 16
)

var countSlots = make(chan struct{}, maxCountInflight)

var (
	// errNoCounter: no upstream of the model can count (provider or server lacks the endpoint).
	errNoCounter = errors.New("no upstream serves count_tokens or /tokenize")
	// errCountTooLarge: the upstream answer exceeded maxCountResponse; another upstream would too.
	errCountTooLarge = errors.New("token count response too large")
)

// countTokens serves POST /v1/messages/count_tokens (Anthropic format). Claude
// Code uses it to decide when to compact a conversation. The count comes from
// an upstream of the model: Anthropic's own endpoint, or vLLM's /tokenize with
// the model's chat template. It is not inference, so it is not metered, logged
// or charged to the key's limits; the key, the model allowlist, input toggles
// and content safety still apply, since the content does reach the upstream.
func (g *Gateway) countTokens(w http.ResponseWriter, r *http.Request) {
	k := g.lookupKey(w, r, true)
	if k == nil {
		return
	}
	w.Header().Set("X-Request-Id", newRequestID())
	fail := func(status int, typ, code, msg string) { writeError(w, true, status, typ, code, msg) }
	if status, typ, code, msg := g.keyDenial(k, g.clientIP(r), time.Now()); status != 0 {
		fail(status, typ, code, msg)
		return
	}
	busy := func() {
		w.Header().Set("Retry-After", "1")
		fail(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_concurrency", "too many token counts in flight, retry later")
	}
	raw, err := readBody(w, r) // before taking a slot: a slow upload must not keep the others waiting
	if err != nil {
		status, code, msg := bodyError(err)
		fail(status, "invalid_request_error", code, msg)
		return
	}
	select {
	case countSlots <- struct{}{}:
		defer func() { <-countSlots }()
	default:
		busy()
		return
	}
	free, err := holdJSON(k.ProjectID, raw)
	if errors.Is(err, errJSONTooComplex) {
		fail(http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large", err.Error())
		return
	}
	if err != nil {
		busy()
		return
	}
	defer free()
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		fail(http.StatusBadRequest, "invalid_request_error", "invalid_json", "request body must be a JSON object")
		return
	}
	requested, _ := body["model"].(string)
	m, err := g.Catalog.Model(r.Context(), requested)
	if err != nil {
		fail(http.StatusInternalServerError, "server_error", "internal", "internal error")
		return
	}
	if m == nil {
		fail(http.StatusNotFound, "invalid_request_error", "model_not_found", fmt.Sprintf("model %q does not exist", truncate(requested, 100)))
		return
	}
	if !modelAllowed(k, requested, m) {
		fail(http.StatusForbidden, "permission_error", "model_not_allowed", fmt.Sprintf("this API key cannot access model %q", requested))
		return
	}
	// Everything but the external moderation service (guard.go).
	scr := g.screenLocal(body)
	if scr.PIIMasked > 0 {
		w.Header().Set("X-PII-Masked", strconv.Itoa(scr.PIIMasked))
	}
	if scr.Blocked() {
		fail(scr.Status, scr.Type, scr.Code, scr.Reason)
		return
	}
	// As serve() does: a blocked image would otherwise make vLLM fetch its URL.
	if kind := deniedInput(m, body); kind != "" {
		fail(http.StatusBadRequest, "invalid_request_error", "unsupported_input", fmt.Sprintf("model %q does not accept %s input", m.Name, kind))
		return
	}

	// Either error makes Claude Code fall back to its own estimate.
	n, err := g.count(r, m, body)
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int{"input_tokens": n})
	case r.Context().Err() != nil: // client gone
	case errors.Is(err, errNoCounter):
		fail(http.StatusBadRequest, "invalid_request_error", "unsupported_endpoint", fmt.Sprintf("model %q cannot count tokens (%v)", m.Name, err))
	default:
		fail(http.StatusBadGateway, "api_error", "upstream_unavailable", fmt.Sprintf("model %q: token count failed on every upstream", m.Name))
	}
}

// count tries m's upstreams in balancer order until one counts the tokens of
// body. It returns errNoCounter when none serves a count endpoint, and the
// last upstream failure otherwise.
func (g *Gateway) count(r *http.Request, m *store.Model, body map[string]any) (int, error) {
	ctx, cancel := context.WithTimeout(r.Context(), countTimeout)
	defer cancel()
	ups := supportedUpstreams(m.Upstreams, "/v1/messages")
	tried := map[string]bool{}
	var last error
	for range ups {
		u, done, ok := g.Balancer.PickAffine(ups, tried, time.Now(), 0)
		if !ok {
			break
		}
		tried[u.ID] = true
		n, err := g.countOn(ctx, r.Header, adapter.Upstream{Provider: u.Provider, URL: u.URL, APIKey: u.APIKey, Model: u.UpstreamModel, Thinking: m.Thinking}, body)
		done()
		switch {
		case err == nil:
			return n, nil
		case errors.Is(err, errNoCounter):
			continue
		}
		slog.DebugContext(r.Context(), "count tokens", "model", m.Name, "upstream", u.ID, "err", err)
		last = err
		if ctx.Err() != nil || errors.Is(err, errCountTooLarge) {
			break
		}
	}
	if last == nil {
		return 0, errNoCounter
	}
	return 0, last
}

func (g *Gateway) countOn(ctx context.Context, client http.Header, u adapter.Upstream, body map[string]any) (int, error) {
	req, err := adapter.CountTokensRequest(ctx, u, body, client)
	if errors.Is(err, adapter.ErrUnsupported) {
		return 0, errNoCounter
	}
	if err != nil {
		return 0, err
	}
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxCountResponse+1))
	if err != nil {
		return 0, err
	}
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented:
		return 0, errNoCounter // the server has no count endpoint (cloud OpenAI-compatible APIs)
	case resp.StatusCode != http.StatusOK:
		return 0, fmt.Errorf("upstream status %d: %s", resp.StatusCode, truncate(string(bytes.TrimSpace(b)), 200))
	case len(b) > maxCountResponse:
		return 0, errCountTooLarge
	}
	return adapter.ParseTokenCount(u.Provider, b)
}
