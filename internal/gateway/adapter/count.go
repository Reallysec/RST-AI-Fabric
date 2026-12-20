// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// CountTokensRequest builds the upstream request that counts the input tokens
// of an Anthropic Messages body (POST /v1/messages/count_tokens):
//
//   - Anthropic upstreams get the body as is, at their /v1/messages/count_tokens.
//   - OpenAI-compatible upstreams get the body converted to chat messages at the
//     server's /tokenize (vLLM serves it at the root, beside /v1), which applies
//     the model's chat template, so the count includes the template's tokens.
//
// Azure, Gemini and Bedrock are not supported: ErrUnsupported. body is not modified.
func CountTokensRequest(ctx context.Context, u Upstream, body map[string]any, client http.Header) (*http.Request, error) {
	base := strings.TrimRight(u.URL, "/")
	h := http.Header{"Content-Type": {"application/json"}}
	var target string
	var out obj
	switch Normalize(u.Provider) {
	case Anthropic:
		target = joinURL(anthropicBase(base), "/messages/count_tokens", nil)
		out = obj{"model": u.Model}
		// Only the fields count_tokens accepts; Claude Code may send a full Messages body.
		copyKeys(out, body, "messages", "system", "tools", "tool_choice", "thinking", "mcp_servers")
		version := DefaultAnthropicVersion
		if v := client.Get("anthropic-version"); v != "" {
			version = v
		}
		h.Set("anthropic-version", version)
		if v := client.Get("anthropic-beta"); v != "" {
			h.Set("anthropic-beta", v)
		}
		anthropicAuth(h, base, u.APIKey)
	case OpenAI:
		target = joinURL(serverRoot(base), "/tokenize", nil)
		chat := anthropicToOpenAIRequest(body)
		out = obj{"model": u.Model, "messages": chat["messages"], "add_generation_prompt": true}
		copyKeys(out, chat, "tools")
		if u.Thinking != "" {
			setThinking(out, u.Thinking == "on")
		}
		if u.APIKey != "" {
			h.Set("Authorization", "Bearer "+u.APIKey)
		}
	default:
		return nil, ErrUnsupported
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header = h
	return req, nil
}

// ParseTokenCount reads the input token count from a successful
// CountTokensRequest response: Anthropic's input_tokens or vLLM's count.
func ParseTokenCount(provider string, b []byte) (int, error) {
	var v struct {
		InputTokens *int `json:"input_tokens"`
		Count       *int `json:"count"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return 0, err
	}
	n := v.Count
	if Normalize(provider) == Anthropic {
		n = v.InputTokens
	}
	if n == nil || *n < 0 {
		return 0, errors.New("no token count in upstream response")
	}
	return *n, nil
}

// serverRoot strips a trailing /v1 from an OpenAI-compatible base URL:
// vLLM serves /tokenize at http://host:8000/tokenize, not under /v1.
func serverRoot(base string) string {
	path, query, hasQuery := strings.Cut(base, "?")
	path = strings.TrimSuffix(strings.TrimRight(path, "/"), "/v1")
	if hasQuery {
		return path + "?" + query
	}
	return path
}
