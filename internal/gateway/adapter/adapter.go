// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package adapter turns a client request (OpenAI or Anthropic format) into a
// call to one upstream provider (OpenAI-compatible, Azure OpenAI, Anthropic,
// Google Gemini or Amazon Bedrock) and rewrites the upstream response back into the client's
// format, so token metering and content capture in the gateway keep parsing
// the formats they already know (OpenAI final usage chunk; Anthropic
// message_start / message_delta).
//
// OpenAI chat completions is the hub format: Anthropic <-> Gemini goes
// through it in two steps.
package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Upstream providers.
const (
	OpenAI    = "openai"    // OpenAI-compatible: vLLM, SGLang, Ollama, OpenAI, DeepSeek, DashScope, GLM ...
	Azure     = "azure"     // Azure OpenAI
	Anthropic = "anthropic" // Claude Messages API
	Gemini    = "gemini"    // Google Gemini API
	Bedrock   = "bedrock"   // Amazon Bedrock runtime API
)

// Providers lists every valid provider value.
var Providers = []string{OpenAI, Azure, Anthropic, Gemini, Bedrock}

const (
	DefaultAnthropicVersion = "2023-06-01"
	DefaultAzureAPIVersion  = "2024-10-21"
	// DefaultMaxTokens is sent to Anthropic when an OpenAI client omits
	// max_tokens (Anthropic requires it).
	DefaultMaxTokens = 4096

	maxResponseBody = 64 << 20
)

// ErrUnsupported means the provider cannot serve the client endpoint.
var ErrUnsupported = errors.New("endpoint not supported by upstream provider")

// Normalize maps the empty value (rows predating providers) to OpenAI.
func Normalize(p string) string {
	if p == "" {
		return OpenAI
	}
	return p
}

// Valid reports whether p is a known provider ("" counts as OpenAI).
func Valid(p string) bool {
	switch Normalize(p) {
	case OpenAI, Azure, Anthropic, Gemini, Bedrock:
		return true
	}
	return false
}

// IsCloud reports whether the provider is a hosted vendor API (no vLLM
// /metrics to scrape).
func IsCloud(p string) bool { return Normalize(p) != OpenAI }

type format int

const (
	fmtOther     format = iota // completions, embeddings, rerank, score: OpenAI-compatible only
	fmtChat                    // OpenAI chat completions
	fmtAnthropic               // Anthropic messages
)

func clientFormat(path string) format {
	switch path {
	case "/v1/chat/completions":
		return fmtChat
	case "/v1/messages":
		return fmtAnthropic
	}
	return fmtOther
}

// Supports reports whether provider p can serve the client endpoint path.
func Supports(p, path string) bool {
	switch Normalize(p) {
	case OpenAI:
		return true
	case Azure:
		return path != "/v1/rerank" && path != "/v1/score" && path != "/v1/videos"
	case Anthropic, Gemini, Bedrock:
		return clientFormat(path) != fmtOther
	}
	return false
}

// Upstream is what the adapter needs to know about one upstream.
type Upstream struct {
	Provider string
	URL      string
	APIKey   string
	Model    string // upstream model name (Azure: ignored by the service, the deployment is in the URL)
	// Thinking forces chat_template_kwargs.enable_thinking ("off" / "on") on
	// chat requests to OpenAI-compatible (vLLM) upstreams; "" leaves it alone.
	Thinking string
}

// Call is a prepared upstream request.
type Call struct {
	URL    string
	Header http.Header
	Body   []byte
	// conv rewrites the upstream response into the client's format; nil for passthrough.
	conv *conversion
	// framed: streams come in AWS event stream messages.
	framed bool
}

// Converted reports whether the response is translated between formats.
func (c *Call) Converted() bool { return c.conv != nil }

// Unframe turns a stream in AWS event stream messages into server-sent events
// with the provider's own events. It is a no-op for everything else.
func (c *Call) Unframe(resp *http.Response) {
	if c.framed && resp.StatusCode/100 == 2 && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/vnd.amazon.eventstream") {
		resp.Body = newFrameBody(resp.Body)
		resp.Header.Set("Content-Type", "text/event-stream")
	}
}

// Response rewrites resp in place (body, Content-Type) into the client's
// format. It is a no-op for passthrough calls. The caller still closes
// resp.Body.
func (c *Call) Response(resp *http.Response) {
	c.Unframe(resp)
	if c.conv != nil {
		c.conv.apply(resp)
	}
}

// Prepare builds the upstream request for a client request on path with the
// decoded JSON body. body is not modified. client carries the caller's
// headers (anthropic-version / anthropic-beta are forwarded to Anthropic).
func Prepare(u Upstream, path string, body map[string]any, client http.Header) (*Call, error) {
	p := Normalize(u.Provider)
	if !Supports(p, path) {
		return nil, ErrUnsupported
	}
	cf := clientFormat(path)
	stream := body["stream"] == true
	base := strings.TrimRight(u.URL, "/")
	c := &Call{Header: http.Header{"Content-Type": {"application/json"}}}
	var out map[string]any

	switch p {
	case OpenAI, Azure:
		suffix := strings.TrimPrefix(path, "/v1")
		if cf == fmtAnthropic {
			out = anthropicToOpenAIRequest(body)
			suffix = "/chat/completions"
			c.conv = &conversion{to: fmtAnthropic, json: openAIToAnthropicResponse,
				stream: func() eventConv { return newOpenAIToAnthropicStream(u.Model) }}
		} else {
			out = clone(body)
		}
		out["model"] = u.Model
		if p == OpenAI && suffix == "/chat/completions" && u.Thinking != "" {
			setThinking(out, u.Thinking == "on")
		}
		if p == Azure {
			delete(out, "priority") // vLLM-only scheduling hint
			c.URL = azureURL(base, suffix)
			if u.APIKey != "" {
				c.Header.Set("api-key", u.APIKey)
			}
		} else {
			c.URL = joinURL(base, suffix, nil)
			if u.APIKey != "" {
				c.Header.Set("Authorization", "Bearer "+u.APIKey)
			}
		}

	case Anthropic:
		c.URL = joinURL(anthropicBase(base), "/messages", nil)
		version := DefaultAnthropicVersion
		if cf == fmtChat {
			out = openAIToAnthropicRequest(body)
			c.conv = &conversion{to: fmtChat, json: anthropicToOpenAIResponse,
				stream: func() eventConv { return newAnthropicToOpenAIStream() }}
		} else {
			out = clone(body)
			delete(out, "priority")
			if v := client.Get("anthropic-version"); v != "" {
				version = v
			}
			if v := client.Get("anthropic-beta"); v != "" {
				c.Header.Set("anthropic-beta", v)
			}
		}
		out["model"] = u.Model
		c.Header.Set("anthropic-version", version)
		anthropicAuth(c.Header, base, u.APIKey)

	case Bedrock:
		if err := prepareBedrock(c, u, base, cf, stream, body, client); err != nil {
			return nil, err
		}
		c.conv.model = u.Model
		return c, nil

	case Gemini:
		oai := body
		if cf == fmtAnthropic {
			oai = anthropicToOpenAIRequest(body)
		}
		out = openAIToGeminiRequest(oai)
		model := url.PathEscape(strings.TrimPrefix(u.Model, "models/"))
		gbase := withDefaultPath(base, "/v1beta")
		if stream {
			c.URL = joinURL(gbase, "/models/"+model+":streamGenerateContent", url.Values{"alt": {"sse"}})
		} else {
			c.URL = joinURL(gbase, "/models/"+model+":generateContent", nil)
		}
		if u.APIKey != "" {
			c.Header.Set("x-goog-api-key", u.APIKey)
		}
		c.conv = &conversion{to: fmtChat, json: geminiToOpenAIResponse,
			stream: func() eventConv { return newGeminiToOpenAIStream(u.Model) }}
		if cf == fmtAnthropic {
			c.conv = &conversion{to: fmtAnthropic,
				json: func(b []byte, model string) ([]byte, error) {
					o, err := geminiToOpenAIResponse(b, model)
					if err != nil {
						return nil, err
					}
					return openAIToAnthropicResponse(o, model)
				},
				stream: func() eventConv {
					return chain{newGeminiToOpenAIStream(u.Model), newOpenAIToAnthropicStream(u.Model)}
				}}
		}
	}
	if c.conv != nil {
		c.conv.model = u.Model
	}
	var err error
	c.Body, err = json.Marshal(out)
	return c, err
}

// ProbeRequest builds a cheap authenticated GET used for health checks and
// the console's connectivity test: the models list (OpenAI-compatible,
// Azure) or the model's own metadata (Anthropic, Gemini).
func ProbeRequest(ctx context.Context, u Upstream) (*http.Request, error) {
	base := strings.TrimRight(u.URL, "/")
	h := http.Header{}
	var target string
	switch Normalize(u.Provider) {
	case Azure:
		target = azureModelsURL(base)
		if u.APIKey != "" {
			h.Set("api-key", u.APIKey)
		}
	case Anthropic:
		target = joinURL(anthropicBase(base), "/models/"+url.PathEscape(u.Model), nil)
		h.Set("anthropic-version", DefaultAnthropicVersion)
		anthropicAuth(h, base, u.APIKey)
	case Gemini:
		target = joinURL(withDefaultPath(base, "/v1beta"), "/models/"+url.PathEscape(strings.TrimPrefix(u.Model, "models/")), nil)
		if u.APIKey != "" {
			h.Set("x-goog-api-key", u.APIKey)
		}
	case Bedrock:
		target = joinURL(base, "/", nil) // only whether it answers; see TestRequest
	default:
		target = joinURL(base, "/models", nil)
		if u.APIKey != "" {
			h.Set("Authorization", "Bearer "+u.APIKey)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header = h
	return req, nil
}

// VideoRequest builds a call about a video job ("/videos/{id}...") to the
// OpenAI-compatible upstream that runs it.
func VideoRequest(ctx context.Context, u Upstream, method, suffix string, query url.Values) (*http.Request, error) {
	if !Supports(u.Provider, "/v1/videos") {
		return nil, ErrUnsupported
	}
	req, err := http.NewRequestWithContext(ctx, method, joinURL(strings.TrimRight(u.URL, "/"), suffix, query), nil)
	if err == nil && u.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+u.APIKey)
	}
	return req, err
}

// joinURL appends suffix to base's path, keeping base's query and adding
// extra query parameters that base does not already set.
func joinURL(base, suffix string, extra url.Values) string {
	path, query, _ := strings.Cut(base, "?")
	path = strings.TrimRight(path, "/") + suffix
	if len(extra) > 0 {
		have, _ := url.ParseQuery(query)
		add := url.Values{}
		for k, v := range extra {
			if !have.Has(k) {
				add[k] = v
			}
		}
		if enc := add.Encode(); enc != "" {
			if query != "" {
				query += "&"
			}
			query += enc
		}
	}
	if query == "" {
		return path
	}
	return path + "?" + query
}

// withDefaultPath appends p when base is a bare origin (https://host).
// anthropicBase follows the Anthropic SDK / Claude Code ANTHROPIC_BASE_URL
// convention: the client appends /v1/messages to the base. So vendor bases
// such as https://api.minimaxi.com/anthropic or
// https://ark.cn-beijing.volces.com/api/coding get /v1 added, while a base
// that already ends in /v1 is used as is.
func anthropicBase(base string) string {
	path, query, hasQuery := strings.Cut(base, "?")
	path = strings.TrimRight(path, "/")
	if !strings.HasSuffix(path, "/v1") {
		path += "/v1"
	}
	if hasQuery {
		return path + "?" + query
	}
	return path
}

// anthropicAuth sets the API key. Anthropic itself takes x-api-key; the
// Anthropic-compatible endpoints of other vendors (Volcengine Ark, MiniMax,
// Zhipu, Moonshot...) document Authorization: Bearer (Claude Code
// ANTHROPIC_AUTH_TOKEN), so they get both.
func anthropicAuth(h http.Header, base, key string) {
	if key == "" {
		return
	}
	h.Set("x-api-key", key)
	if u, err := url.Parse(base); err != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), "anthropic.com") {
		h.Set("Authorization", "Bearer "+key)
	}
}

func withDefaultPath(base, p string) string {
	path, query, hasQuery := strings.Cut(base, "?")
	if pu, err := url.Parse(path); err == nil && (pu.Path == "" || pu.Path == "/") {
		path = strings.TrimRight(path, "/") + p
	}
	if hasQuery {
		return path + "?" + query
	}
	return path
}

// azureURL handles both the deployment form
// (.../openai/deployments/{name}?api-version=...) and the v1 form
// (.../openai/v1), which takes no api-version.
func azureURL(base, suffix string) string {
	path, _, _ := strings.Cut(base, "?")
	if strings.Contains(path, "/openai/v1") {
		return joinURL(base, suffix, nil)
	}
	return joinURL(base, suffix, url.Values{"api-version": {DefaultAzureAPIVersion}})
}

func azureModelsURL(base string) string {
	path, query, _ := strings.Cut(base, "?")
	if strings.Contains(path, "/openai/v1") {
		return joinURL(base, "/models", nil)
	}
	version := DefaultAzureAPIVersion
	if q, err := url.ParseQuery(query); err == nil && q.Get("api-version") != "" {
		version = q.Get("api-version")
	}
	root := path
	if i := strings.Index(path, "/openai/"); i >= 0 {
		root = path[:i]
	} else if pu, err := url.Parse(path); err == nil {
		root = pu.Scheme + "://" + pu.Host
	}
	return root + "/openai/models?api-version=" + url.QueryEscape(version)
}

// conversion rewrites an upstream response into the client format.
type conversion struct {
	to     format
	model  string
	json   func(b []byte, model string) ([]byte, error)
	stream func() eventConv
}

func (c *conversion) apply(resp *http.Response) {
	orig := resp.Body
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(orig, 1<<20))
		orig.Close()
		setBody(resp, convertError(b, resp.StatusCode, c.to), "application/json")
		return
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		resp.Body = newStreamBody(orig, c.stream())
		resp.Header.Set("Content-Type", "text/event-stream")
		resp.Header.Del("Content-Length")
		resp.ContentLength = -1
		return
	}
	b, err := io.ReadAll(io.LimitReader(orig, maxResponseBody))
	orig.Close()
	var out []byte
	if err == nil {
		out, err = c.json(b, c.model)
	}
	if err != nil {
		resp.StatusCode = http.StatusBadGateway
		out = errorBody(c.to, http.StatusBadGateway, "upstream returned an unreadable response")
	}
	setBody(resp, out, "application/json")
}

func setBody(resp *http.Response, b []byte, contentType string) {
	resp.Body = io.NopCloser(bytes.NewReader(b))
	resp.ContentLength = int64(len(b))
	resp.Header.Set("Content-Type", contentType)
	resp.Header.Del("Content-Length")
}

// convertError re-shapes a provider error body into the client's error format.
func convertError(b []byte, status int, to format) []byte {
	msg := strings.TrimSpace(string(b))
	if m, err := decode(b); err == nil {
		switch e := m["error"].(type) {
		case map[string]any:
			if s := str(e["message"]); s != "" {
				msg = s
			}
		case string:
			msg = e
		default:
			for _, k := range []string{"message", "Message"} { // AWS uses both
				if s := str(m[k]); s != "" {
					msg = s
				}
			}
		}
	} else if arr, ok := decodeAny(b).([]any); ok && len(arr) > 0 { // Gemini sometimes wraps errors in an array
		if e := asObj(asObj(arr[0])["error"]); e != nil && str(e["message"]) != "" {
			msg = str(e["message"])
		}
	}
	if len(msg) > 1000 {
		msg = msg[:1000]
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return errorBody(to, status, msg)
}

func errorBody(to format, status int, msg string) []byte {
	var v any
	if to == fmtAnthropic {
		atype := map[int]string{400: "invalid_request_error", 401: "authentication_error", 403: "permission_error",
			404: "not_found_error", 413: "request_too_large", 429: "rate_limit_error", 529: "overloaded_error", 503: "overloaded_error"}[status]
		if atype == "" {
			atype = "api_error"
		}
		v = obj{"type": "error", "error": obj{"type": atype, "message": msg}}
	} else {
		otype := map[int]string{400: "invalid_request_error", 401: "authentication_error", 403: "permission_error",
			404: "not_found_error", 429: "rate_limit_error"}[status]
		if otype == "" {
			otype = "server_error"
		}
		v = obj{"error": obj{"message": msg, "type": otype, "code": nil}}
	}
	b, _ := json.Marshal(v)
	return b
}
