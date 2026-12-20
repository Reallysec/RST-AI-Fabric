// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Amazon Bedrock, without the AWS SDK. Claude models are called through
// InvokeModel, whose body is the Anthropic Messages format, so nothing is
// lost for Anthropic clients (thinking signatures, prompt caching). All other
// models go through Converse, which has one format for every vendor.

const bedrockAnthropicVersion = "bedrock-2023-05-31"

// bedrockBetas are the anthropic-beta values Bedrock documents. It rejects the
// whole request for one it does not know, and Claude Code sends many.
var bedrockBetas = map[string]bool{
	"computer-use-2025-01-24": true, "token-efficient-tools-2025-02-19": true,
	"interleaved-thinking-2025-05-14": true, "output-128k-2025-02-19": true,
	"dev-full-thinking-2025-05-14": true, "context-1m-2025-08-07": true,
	"context-management-2025-06-27": true, "effort-2025-11-24": true, "tool-examples-2025-10-29": true,
}

// ErrImageURL means the upstream only takes embedded images.
var ErrImageURL = errors.New("this model does not load images by URL: send them as base64 data URLs")

// bedrockClaude reports whether a model id ("anthropic.claude-...", also with a
// region prefix or inside an ARN) is a Claude model. The ARN of an application
// inference profile does not tell; Converse serves those too.
func bedrockClaude(model string) bool { return strings.Contains(model, "anthropic.") }

func prepareBedrock(c *Call, u Upstream, base string, cf format, stream bool, body obj, client http.Header) error {
	claude := bedrockClaude(u.Model)
	var out obj
	var op string
	switch {
	case claude && cf == fmtAnthropic:
		out = clone(body)
		var betas []string
		for _, v := range strings.Split(strings.Join(client.Values("anthropic-beta"), ","), ",") {
			if v = strings.ToLower(strings.TrimSpace(v)); bedrockBetas[v] {
				betas = append(betas, v)
			}
		}
		if len(betas) > 0 {
			out["anthropic_beta"] = betas
		}
		same := func(b []byte, _ string) ([]byte, error) { return b, nil }
		c.conv = &conversion{to: fmtAnthropic, json: same, stream: func() eventConv { return sameStream{} }}
	case claude:
		out = openAIToAnthropicRequest(body)
		c.conv = &conversion{to: fmtChat, json: anthropicToOpenAIResponse,
			stream: func() eventConv { return newAnthropicToOpenAIStream() }}
	default:
		if cf == fmtAnthropic {
			body = anthropicToOpenAIRequest(body)
		}
		var err error
		if out, err = openAIToConverseRequest(body); err != nil {
			return err
		}
		c.conv = &conversion{to: fmtChat, json: converseToOpenAIResponse,
			stream: func() eventConv { return newConverseToOpenAIStream(u.Model) }}
		if cf == fmtAnthropic {
			c.conv = &conversion{to: fmtAnthropic,
				json: func(b []byte, model string) ([]byte, error) {
					o, err := converseToOpenAIResponse(b, model)
					if err != nil {
						return nil, err
					}
					return openAIToAnthropicResponse(o, model)
				},
				stream: func() eventConv {
					return chain{newConverseToOpenAIStream(u.Model), newOpenAIToAnthropicStream(u.Model)}
				}}
		}
	}
	if claude {
		out["anthropic_version"] = bedrockAnthropicVersion
		// The model is in the URL; the rest exists only on Anthropic's own API.
		for _, k := range []string{"model", "stream", "priority", "service_tier", "container", "mcp_servers", "inference_geo"} {
			delete(out, k)
		}
		op = map[bool]string{true: "/invoke-with-response-stream", false: "/invoke"}[stream]
	} else {
		op = map[bool]string{true: "/converse-stream", false: "/converse"}[stream]
	}
	c.framed = true
	c.URL = joinURL(base, "/model/"+awsEscape(u.Model)+op, nil)
	var err error
	if c.Body, err = json.Marshal(out); err != nil {
		return err
	}
	return bedrockAuth(c, u.APIKey, time.Now())
}

type sameStream struct{}

func (sameStream) event(e event) []event { return []event{e} }
func (sameStream) close() []event        { return nil }

// ---------------------------------------------------------------------------
// Authentication

var (
	awsKeyRe    = regexp.MustCompile(`^(A[KS]IA[A-Z0-9]{12,}):([^:\s]+)(?::(\S+))?$`)
	awsRegionRe = regexp.MustCompile(`(?:^|\.)([a-z]{2}(?:-[a-z]+)+-\d)\.`)
)

func awsRegion(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	if m := awsRegionRe.FindStringSubmatch(u.Hostname()); m != nil {
		return m[1]
	}
	return ""
}

// BedrockRegionMissing reports whether key is an IAM access key and base does
// not name the region, which the signature needs.
func BedrockRegionMissing(base, key string) bool {
	return awsKeyRe.MatchString(key) && awsRegion(base) == ""
}

// bedrockAuth takes a Bedrock API key (a bearer token) or an IAM access key
// as "access key id:secret[:session token]", with which it signs the request
// (Signature Version 4).
func bedrockAuth(c *Call, key string, at time.Time) error {
	m := awsKeyRe.FindStringSubmatch(key)
	if m == nil {
		if key != "" {
			c.Header.Set("Authorization", "Bearer "+key)
		}
		return nil
	}
	region := awsRegion(c.URL)
	if region == "" {
		return errors.New("bedrock: no AWS region in the upstream URL")
	}
	return signV4(c.Header, http.MethodPost, c.URL, c.Body, m[1], m[2], m[3], region, "bedrock", at)
}

// signV4 adds the headers of an AWS Signature Version 4 to h, which must have
// a Content-Type.
func signV4(h http.Header, method, target string, body []byte, id, secret, token, region, service string, at time.Time) error {
	u, err := url.Parse(target)
	if err != nil {
		return err
	}
	stamp := at.UTC().Format("20060102T150405Z")
	h.Set("X-Amz-Date", stamp)
	signed := "content-type;host;x-amz-date"
	headers := "content-type:" + h.Get("Content-Type") + "\nhost:" + u.Host + "\nx-amz-date:" + stamp + "\n"
	if token != "" {
		h.Set("X-Amz-Security-Token", token)
		signed += ";x-amz-security-token"
		headers += "x-amz-security-token:" + token + "\n"
	}
	// Services other than S3 sign the path encoded once more than it is sent.
	path := strings.Split(cmp.Or(u.EscapedPath(), "/"), "/")
	for i := range path {
		path[i] = awsEscape(path[i])
	}
	canonical := strings.Join([]string{method, strings.Join(path, "/"),
		strings.ReplaceAll(u.Query().Encode(), "+", "%20"), headers, signed, sha256Hex(body)}, "\n")
	scope := stamp[:8] + "/" + region + "/" + service + "/aws4_request"
	k := []byte("AWS4" + secret)
	for _, s := range []string{stamp[:8], region, service, "aws4_request",
		"AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + sha256Hex([]byte(canonical))} {
		mac := hmac.New(sha256.New, k)
		mac.Write([]byte(s))
		k = mac.Sum(nil)
	}
	h.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+id+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(k))
	return nil
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// awsEscape percent-encodes everything but unreserved characters.
func awsEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// TestRequest is the request of the console's connectivity test: ProbeRequest,
// except for Bedrock, which has no free call that the permissions for running a
// model cover. There it asks the model for a few tokens.
func TestRequest(ctx context.Context, u Upstream) (*http.Request, error) {
	if Normalize(u.Provider) != Bedrock {
		return ProbeRequest(ctx, u)
	}
	c, err := Prepare(u, "/v1/chat/completions", obj{"max_tokens": 16,
		"messages": []any{obj{"role": "user", "content": "ping"}}}, nil)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(c.Body))
	if err != nil {
		return nil, err
	}
	req.Header = c.Header
	return req, nil
}

// ---------------------------------------------------------------------------
// Event stream framing

const maxFrame = 25 << 20

// frameBody turns AWS event stream messages into server-sent events: the
// Anthropic event in an InvokeModel chunk, or a Converse event under its name.
type frameBody struct {
	src io.ReadCloser
	rd  *bufio.Reader
	buf bytes.Buffer
	err error
}

func newFrameBody(src io.ReadCloser) *frameBody {
	return &frameBody{src: src, rd: bufio.NewReaderSize(src, 64<<10)}
}

func (f *frameBody) Close() error { return f.src.Close() }

func (f *frameBody) Read(p []byte) (int, error) {
	for f.buf.Len() == 0 {
		if f.err != nil {
			return 0, f.err
		}
		h, payload, err := readFrame(f.rd)
		if err != nil {
			f.err = err
			continue
		}
		name, data := h[":event-type"], payload
		if h[":message-type"] != "event" {
			name = "error"
			msg := h[":error-message"]
			if m, err := decode(payload); err == nil && str(m["message"]) != "" {
				msg = str(m["message"])
			}
			if msg == "" {
				msg = h[":exception-type"] + h[":error-code"]
			}
			data = mustJSON(obj{"type": "error", "error": obj{"type": "api_error", "message": msg}})
		} else if name == "chunk" {
			var v struct {
				Bytes []byte `json:"bytes"`
			}
			if json.Unmarshal(payload, &v) != nil {
				continue
			}
			m, err := decode(v.Bytes)
			if err != nil {
				continue
			}
			name, data = str(m["type"]), v.Bytes
		}
		data = bytes.ReplaceAll(data, []byte("\n"), []byte(" ")) // only between JSON tokens
		fmt.Fprintf(&f.buf, "event: %s\ndata: %s\n\n", name, data)
	}
	return f.buf.Read(p)
}

// readFrame reads one message: total length, headers length, CRC of those,
// headers, payload, CRC of all. io.EOF only between messages.
func readFrame(r io.Reader) (map[string]string, []byte, error) {
	var pre [12]byte
	if _, err := io.ReadFull(r, pre[:]); err != nil {
		return nil, nil, err
	}
	total, hlen := binary.BigEndian.Uint32(pre[:]), binary.BigEndian.Uint32(pre[4:])
	if crc32.ChecksumIEEE(pre[:8]) != binary.BigEndian.Uint32(pre[8:]) || total > maxFrame || total < 16 || hlen > total-16 {
		return nil, nil, errors.New("bedrock: corrupt event stream")
	}
	rest := make([]byte, total-12)
	if _, err := io.ReadFull(r, rest); err != nil {
		return nil, nil, io.ErrUnexpectedEOF
	}
	body := rest[:len(rest)-4]
	if crc32.Update(crc32.ChecksumIEEE(pre[:]), crc32.IEEETable, body) != binary.BigEndian.Uint32(rest[len(rest)-4:]) {
		return nil, nil, errors.New("bedrock: corrupt event stream")
	}
	headers := map[string]string{}
	for h := body[:hlen]; len(h) > 0; {
		n := int(h[0])
		if len(h) < n+2 {
			return nil, nil, errors.New("bedrock: corrupt event stream header")
		}
		name, typ := string(h[1:n+1]), h[n+1]
		h = h[n+2:]
		size, skip := 0, 0
		switch typ {
		case 0, 1: // booleans
		case 2:
			size = 1
		case 3:
			size = 2
		case 4:
			size = 4
		case 5, 8:
			size = 8
		case 9:
			size = 16
		case 6, 7:
			if len(h) >= 2 {
				skip, size = 2, int(binary.BigEndian.Uint16(h))
			} else {
				size = 2
			}
		default:
			size = len(h) + 1
		}
		if len(h) < skip+size {
			return nil, nil, errors.New("bedrock: corrupt event stream header")
		}
		if typ == 7 {
			headers[name] = string(h[skip : skip+size])
		}
		h = h[skip+size:]
	}
	return headers, body[hlen:], nil
}

// ---------------------------------------------------------------------------
// Converse

var toolIDRe = regexp.MustCompile(`[^a-zA-Z0-9_.:-]`)

// converseToolID fits a client's tool call id into the 64 characters allowed.
func converseToolID(id string) string {
	id = toolIDRe.ReplaceAllString(id, "_")
	if id == "" {
		return "call"
	}
	return id[max(0, len(id)-64):]
}

// openAIToConverseRequest converts an OpenAI chat completions body into a
// Converse body.
func openAIToConverseRequest(in obj) (obj, error) {
	out := obj{}
	var system []any
	var msgs []obj
	push := func(role string, blocks ...obj) {
		if len(blocks) == 0 {
			return
		}
		if n := len(msgs); n > 0 && msgs[n-1]["role"] == role {
			msgs[n-1]["content"] = append(msgs[n-1]["content"].([]any), toAny(blocks)...)
			return
		}
		msgs = append(msgs, obj{"role": role, "content": toAny(blocks)})
	}
	var used []string // tools called in the conversation
	for _, raw := range asArr(in["messages"]) {
		m := asObj(raw)
		switch str(m["role"]) {
		case "system", "developer":
			if t := textOf(m["content"]); strings.TrimSpace(t) != "" {
				system = append(system, obj{"text": t})
			}
		case "user":
			blocks, err := openAIPartsToConverse(m["content"])
			if err != nil {
				return nil, err
			}
			push("user", blocks...)
		case "assistant":
			var blocks []obj
			if t := textOf(m["content"]); strings.TrimSpace(t) != "" { // blank text is rejected
				blocks = append(blocks, obj{"text": t})
			}
			for _, tc := range asArr(m["tool_calls"]) {
				tcm := asObj(tc)
				fn := asObj(tcm["function"])
				used = append(used, str(fn["name"]))
				blocks = append(blocks, obj{"toolUse": obj{"toolUseId": converseToolID(str(tcm["id"])),
					"name": str(fn["name"]), "input": parseArgs(str(fn["arguments"]))}})
			}
			push("assistant", blocks...)
		case "tool", "function":
			t := textOf(m["content"])
			if strings.TrimSpace(t) == "" {
				t = "(empty)"
			}
			push("user", obj{"toolResult": obj{"toolUseId": converseToolID(str(m["tool_call_id"])), "content": []any{obj{"text": t}}}})
		}
	}
	if msgs == nil {
		msgs = []obj{}
	}
	out["messages"] = msgs
	if len(system) > 0 {
		out["system"] = system
	}

	ic := obj{}
	for _, p := range [][2]string{{"max_completion_tokens", "maxTokens"}, {"max_tokens", "maxTokens"}, {"temperature", "temperature"}, {"top_p", "topP"}} {
		if v := in[p[0]]; v != nil {
			ic[p[1]] = v
		}
	}
	switch s := in["stop"].(type) {
	case string:
		if s != "" {
			ic["stopSequences"] = []string{s}
		}
	case []any:
		if len(s) > 0 {
			ic["stopSequences"] = s
		}
	}
	if len(ic) > 0 {
		out["inferenceConfig"] = ic
	}
	if rf := asObj(in["response_format"]); str(rf["type"]) == "json_schema" {
		js := asObj(rf["json_schema"])
		if schema := js["schema"]; schema != nil {
			def := obj{"schema": string(mustJSON(schema))}
			copyKeys(def, js, "name", "description")
			out["outputConfig"] = obj{"textFormat": obj{"type": "json_schema", "structure": obj{"jsonSchema": def}}}
		}
	}

	var tools []any
	for _, t := range asArr(in["tools"]) {
		fn := asObj(asObj(t)["function"])
		if fn == nil {
			continue
		}
		schema := fn["parameters"]
		if schema == nil {
			schema = obj{"type": "object", "properties": obj{}}
		}
		spec := obj{"name": str(fn["name"]), "inputSchema": obj{"json": schema}}
		if d := str(fn["description"]); d != "" {
			spec["description"] = d
		}
		tools = append(tools, obj{"toolSpec": spec})
	}
	// Converse has no "none", and wants the tools defined once the conversation
	// has a tool call.
	if in["tool_choice"] == "none" && len(used) == 0 {
		tools = nil
	}
	if len(tools) == 0 {
		seen := map[string]bool{}
		for _, name := range used {
			if !seen[name] {
				seen[name] = true
				tools = append(tools, obj{"toolSpec": obj{"name": name, "inputSchema": obj{"json": obj{"type": "object", "properties": obj{}}}}})
			}
		}
	}
	if len(tools) > 0 {
		tc := obj{"tools": tools}
		switch c := in["tool_choice"].(type) {
		case string:
			if c == "required" {
				tc["toolChoice"] = obj{"any": obj{}}
			}
		case map[string]any:
			if name := str(asObj(c["function"])["name"]); name != "" {
				tc["toolChoice"] = obj{"tool": obj{"name": name}}
			}
		}
		out["toolConfig"] = tc
	}
	return out, nil
}

func openAIPartsToConverse(content any) ([]obj, error) {
	if s, ok := content.(string); ok {
		content = []any{obj{"type": "text", "text": s}}
	}
	var out []obj
	for _, p := range asArr(content) {
		pm := asObj(p)
		switch str(pm["type"]) {
		case "text", "input_text":
			if t := str(pm["text"]); strings.TrimSpace(t) != "" {
				out = append(out, obj{"text": t})
			}
		case "image_url":
			u := str(pm["image_url"])
			if u == "" {
				u = str(asObj(pm["image_url"])["url"])
			}
			mt, data, ok := parseDataURL(u)
			if !ok {
				return nil, ErrImageURL
			}
			f := strings.TrimPrefix(strings.ToLower(mt), "image/")
			if f == "jpg" {
				f = "jpeg"
			}
			out = append(out, obj{"image": obj{"format": f, "source": obj{"bytes": data}}})
		}
	}
	return out, nil
}

func mapConverseStop(s string) string {
	switch s {
	case "":
		return ""
	case "tool_use":
		return "tool_calls"
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "guardrail_intervened", "content_filtered":
		return "content_filter"
	}
	return "stop"
}

// converseUsage counts cached prompt tokens too, as OpenAI does.
func converseUsage(u obj) (int, int) {
	return toInt(u["inputTokens"]) + toInt(u["cacheReadInputTokens"]) + toInt(u["cacheWriteInputTokens"]), toInt(u["outputTokens"])
}

func converseToOpenAIResponse(b []byte, model string) ([]byte, error) {
	m, err := decode(b)
	if err != nil {
		return nil, err
	}
	var text, thinking strings.Builder
	var calls []any
	for _, raw := range asArr(asObj(asObj(m["output"])["message"])["content"]) {
		p := asObj(raw)
		text.WriteString(str(p["text"]))
		thinking.WriteString(str(asObj(asObj(p["reasoningContent"])["reasoningText"])["text"]))
		if tu := asObj(p["toolUse"]); tu != nil {
			args := tu["input"]
			if args == nil {
				args = obj{}
			}
			calls = append(calls, obj{"id": str(tu["toolUseId"]), "type": "function",
				"function": obj{"name": str(tu["name"]), "arguments": string(mustJSON(args))}})
		}
	}
	msg := obj{"role": "assistant", "content": text.String()}
	if thinking.Len() > 0 {
		msg["reasoning_content"] = thinking.String()
	}
	if len(calls) > 0 {
		msg["tool_calls"] = calls
		if text.Len() == 0 {
			msg["content"] = nil
		}
	}
	finish := mapConverseStop(str(m["stopReason"]))
	if finish == "" {
		finish = "stop"
	}
	in, out := converseUsage(asObj(m["usage"]))
	return json.Marshal(obj{
		"id": randomID("chatcmpl-"), "object": "chat.completion", "created": now(), "model": model,
		"choices": []any{obj{"index": 0, "message": msg, "finish_reason": finish}},
		"usage":   openAIUsage(in, out),
	})
}

// converseToOpenAIStream turns ConverseStream events into chat completion
// chunks. The metadata event with the usage comes last, after messageStop.
type converseToOpenAIStream struct {
	id, model string
	created   int64
	tools     map[int]int // content block index -> tool_calls index
	stopped   bool
	in, out   int
}

func newConverseToOpenAIStream(model string) *converseToOpenAIStream {
	return &converseToOpenAIStream{model: model, created: now(), id: randomID("chatcmpl-"), tools: map[int]int{}}
}

func (s *converseToOpenAIStream) chunk(delta obj, finish any) []event {
	return []event{{data: mustJSON(obj{"id": s.id, "object": "chat.completion.chunk", "created": s.created, "model": s.model,
		"choices": []any{obj{"index": 0, "delta": delta, "finish_reason": finish}}})}}
}

func (s *converseToOpenAIStream) event(e event) []event {
	d, err := decode(e.data)
	if err != nil {
		return nil
	}
	block := toInt(d["contentBlockIndex"])
	switch e.name {
	case "messageStart":
		return s.chunk(obj{"role": "assistant", "content": ""}, nil)
	case "contentBlockStart":
		if tu := asObj(asObj(d["start"])["toolUse"]); tu != nil {
			s.tools[block] = len(s.tools)
			return s.chunk(obj{"tool_calls": []any{obj{"index": s.tools[block], "id": str(tu["toolUseId"]), "type": "function",
				"function": obj{"name": str(tu["name"]), "arguments": ""}}}}, nil)
		}
	case "contentBlockDelta":
		delta := asObj(d["delta"])
		if t := str(delta["text"]); t != "" {
			return s.chunk(obj{"content": t}, nil)
		}
		if t := str(asObj(delta["reasoningContent"])["text"]); t != "" {
			return s.chunk(obj{"reasoning_content": t}, nil)
		}
		if t := str(asObj(delta["toolUse"])["input"]); t != "" {
			return s.chunk(obj{"tool_calls": []any{obj{"index": s.tools[block], "function": obj{"arguments": t}}}}, nil)
		}
	case "messageStop":
		s.stopped = true
		finish := mapConverseStop(str(d["stopReason"]))
		if finish == "" {
			finish = "stop"
		}
		return s.chunk(obj{}, finish)
	case "metadata":
		s.in, s.out = converseUsage(asObj(d["usage"]))
	case "error":
		return []event{{data: mustJSON(obj{"error": obj{"message": str(asObj(d["error"])["message"]), "type": "server_error"}})}}
	}
	return nil
}

func (s *converseToOpenAIStream) close() []event {
	if !s.stopped {
		return nil // interrupted: no usage, the gateway estimates
	}
	return []event{
		{data: mustJSON(obj{"id": s.id, "object": "chat.completion.chunk", "created": s.created, "model": s.model,
			"choices": []any{}, "usage": openAIUsage(s.in, s.out)})},
		{data: []byte("[DONE]")},
	}
}
