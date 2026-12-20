// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func frame(headers [][2]string, payload string) []byte {
	var h bytes.Buffer
	for _, kv := range headers {
		h.WriteByte(byte(len(kv[0])))
		h.WriteString(kv[0])
		h.WriteByte(7)
		_ = binary.Write(&h, binary.BigEndian, uint16(len(kv[1])))
		h.WriteString(kv[1])
	}
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(16+h.Len()+len(payload)))
	_ = binary.Write(&b, binary.BigEndian, uint32(h.Len()))
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	b.Write(h.Bytes())
	b.WriteString(payload)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	return b.Bytes()
}

func evFrame(name, payload string) []byte {
	return frame([][2]string{{":event-type", name}, {":content-type", "application/json"}, {":message-type", "event"}}, payload)
}

func chunkFrame(event string) []byte {
	b, _ := json.Marshal(map[string]any{"bytes": []byte(event), "p": "abc"})
	return evFrame("chunk", string(b))
}

func bedrockCall(t *testing.T, model, path, body string, h http.Header) (*Call, obj) {
	t.Helper()
	in, err := decode([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Prepare(Upstream{Provider: Bedrock, URL: "https://bedrock-runtime.us-east-1.amazonaws.com", APIKey: "ABSKkey", Model: model}, path, in, h)
	if err != nil {
		t.Fatal(err)
	}
	out, err := decode(c.Body)
	if err != nil {
		t.Fatal(err)
	}
	return c, out
}

func reply(t *testing.T, c *Call, contentType string, body []byte) (string, error) {
	t.Helper()
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(bytes.NewReader(body))}
	c.Response(resp)
	b, err := io.ReadAll(resp.Body)
	if strings.Contains(contentType, "eventstream") && resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("content type %q", resp.Header.Get("Content-Type"))
	}
	return string(b), err
}

const eventStream = "application/vnd.amazon.eventstream"

func TestBedrockClaude(t *testing.T) {
	const model = "us.anthropic.claude-sonnet-4-5-20250929-v1:0"
	c, out := bedrockCall(t, model, "/v1/messages",
		`{"model":"x","stream":true,"priority":1,"max_tokens":9,"thinking":{"type":"enabled"},"messages":[{"role":"user","content":[{"type":"text","text":"hi","cache_control":{"type":"ephemeral"}}]}]}`,
		http.Header{"Anthropic-Beta": {"claude-code-20250219, Interleaved-thinking-2025-05-14"}})
	if c.URL != "https://bedrock-runtime.us-east-1.amazonaws.com/model/us.anthropic.claude-sonnet-4-5-20250929-v1%3A0/invoke-with-response-stream" {
		t.Errorf("url %s", c.URL)
	}
	if c.Header.Get("Authorization") != "Bearer ABSKkey" {
		t.Errorf("auth %v", c.Header)
	}
	if out["model"] != nil || out["stream"] != nil || out["priority"] != nil || out["thinking"] == nil ||
		out["anthropic_version"] != "bedrock-2023-05-31" || !strings.Contains(string(c.Body), `"cache_control"`) ||
		!strings.Contains(string(c.Body), `"anthropic_beta":["interleaved-thinking-2025-05-14"]`) {
		t.Errorf("body %s", c.Body)
	}
	events := [][2]string{
		{"message_start", `{"type":"message_start","message":{"id":"msg_1","model":"claude","usage":{"input_tokens":5,"output_tokens":1}}}`},
		{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`},
		{"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hey"}}`},
		{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`},
		{"message_stop", `{"type":"message_stop"}`}}
	var raw []byte
	want := ""
	for _, e := range events {
		raw = append(raw, chunkFrame(e[1])...)
		want += "event: " + e[0] + "\ndata: " + e[1] + "\n\n"
	}
	if got, err := reply(t, c, eventStream, raw); err != nil || got != want {
		t.Errorf("stream %v\n%s", err, got)
	}

	c, out = bedrockCall(t, model, "/v1/chat/completions", `{"stream":true,"messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}]}`, nil)
	if out["system"] != "s" || out["max_tokens"] == nil || out["stream"] != nil {
		t.Errorf("body %s", c.Body)
	}
	got, err := reply(t, c, eventStream, raw)
	if err != nil || !strings.Contains(got, `"content":"hey"`) || !strings.Contains(got, `"prompt_tokens":5`) || !strings.Contains(got, `"completion_tokens":7`) || !strings.HasSuffix(got, "data: [DONE]\n\n") {
		t.Errorf("stream %v\n%s", err, got)
	}
}

func TestBedrockConverseRequest(t *testing.T) {
	c, _ := bedrockCall(t, "amazon.nova-pro-v1:0", "/v1/chat/completions", `{"max_tokens":50,"temperature":0.5,"top_p":0.9,"stop":"END","tool_choice":"required",
		"response_format":{"type":"json_schema","json_schema":{"name":"r","schema":{"type":"object"}}},
		"tools":[{"type":"function","function":{"name":"f","description":"","parameters":{"type":"object"}}}],
		"messages":[{"role":"system","content":"sys"},
		 {"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/jpg;base64,AAAA"}}]},
		 {"role":"assistant","content":" ","tool_calls":[{"id":"a b","type":"function","function":{"name":"f","arguments":"{\"x\":1}"}}]},
		 {"role":"tool","tool_call_id":"a b","content":""},{"role":"user","content":"go on"}]}`, nil)
	if !strings.HasSuffix(c.URL, "/model/amazon.nova-pro-v1%3A0/converse") {
		t.Errorf("url %s", c.URL)
	}
	want := `{"inferenceConfig":{"maxTokens":50,"stopSequences":["END"],"temperature":0.5,"topP":0.9},` +
		`"messages":[{"content":[{"text":"look"},{"image":{"format":"jpeg","source":{"bytes":"AAAA"}}}],"role":"user"},` +
		`{"content":[{"toolUse":{"input":{"x":1},"name":"f","toolUseId":"a_b"}}],"role":"assistant"},` +
		`{"content":[{"toolResult":{"content":[{"text":"(empty)"}],"toolUseId":"a_b"}},{"text":"go on"}],"role":"user"}],` +
		`"outputConfig":{"textFormat":{"structure":{"jsonSchema":{"name":"r","schema":"{\"type\":\"object\"}"}},"type":"json_schema"}},` +
		`"system":[{"text":"sys"}],"toolConfig":{"toolChoice":{"any":{}},"tools":[{"toolSpec":{"inputSchema":{"json":{"type":"object"}},"name":"f"}}]}}`
	if string(c.Body) != want {
		t.Errorf("body\n%s\nwant\n%s", c.Body, want)
	}
	// "none" drops the tools, unless the conversation already used one.
	const tools = `"tool_choice":"none","tools":[{"type":"function","function":{"name":"f"}}],"messages":[{"role":"user","content":"q"}`
	if c, _ := bedrockCall(t, "m", "/v1/chat/completions", `{`+tools+`]}`, nil); strings.Contains(string(c.Body), "toolConfig") {
		t.Errorf("body %s", c.Body)
	}
	if c, _ := bedrockCall(t, "m", "/v1/chat/completions", `{"messages":[{"role":"user","content":"q"},{"role":"assistant","tool_calls":[{"id":"1","function":{"name":"g"}}]}]}`, nil); !strings.Contains(string(c.Body), `"toolSpec":{"inputSchema":{"json":{"properties":{},"type":"object"}},"name":"g"}`) {
		t.Errorf("body %s", c.Body)
	}
	in, _ := decode([]byte(`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://x/a.png"}}]}]}`))
	if _, err := Prepare(Upstream{Provider: Bedrock, URL: "https://h", Model: "m"}, "/v1/chat/completions", in, nil); !errors.Is(err, ErrImageURL) {
		t.Errorf("err %v", err)
	}
}

func TestBedrockConverseResponse(t *testing.T) {
	const body = `{"messages":[{"role":"user","content":"q"}],"max_tokens":5}`
	c, _ := bedrockCall(t, "amazon.nova-pro-v1:0", "/v1/chat/completions", body, nil)
	got, _ := reply(t, c, "application/json", []byte(`{"output":{"message":{"role":"assistant","content":[{"reasoningContent":{"reasoningText":{"text":"hm","signature":"s"}}},{"text":"hi"},{"toolUse":{"toolUseId":"t1","name":"f","input":{"a":1}}}]}},"stopReason":"tool_use","usage":{"inputTokens":3,"outputTokens":4,"cacheReadInputTokens":10}}`))
	for _, w := range []string{`"content":"hi"`, `"reasoning_content":"hm"`, `"arguments":"{\"a\":1}"`, `"finish_reason":"tool_calls"`, `"prompt_tokens":13`, `"completion_tokens":4`} {
		if !strings.Contains(got, w) {
			t.Errorf("no %s in %s", w, got)
		}
	}
	raw := bytes.Join([][]byte{
		evFrame("messageStart", `{"role":"assistant","p":"ab"}`),
		evFrame("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"reasoningContent":{"text":"hm"}}}`),
		evFrame("contentBlockDelta", `{"contentBlockIndex":1,"delta":{"text":"hi"}}`),
		evFrame("contentBlockStop", `{"contentBlockIndex":1}`),
		evFrame("contentBlockStart", `{"contentBlockIndex":2,"start":{"toolUse":{"toolUseId":"t1","name":"f"}}}`),
		evFrame("contentBlockDelta", `{"contentBlockIndex":2,"delta":{"toolUse":{"input":"{\"a\":"}}}`),
		evFrame("contentBlockDelta", `{"contentBlockIndex":2,"delta":{"toolUse":{"input":"1}"}}}`),
		evFrame("messageStop", `{"stopReason":"tool_use"}`),
		evFrame("metadata", `{"usage":{"inputTokens":3,"outputTokens":4,"totalTokens":7},"metrics":{"latencyMs":1}}`)}, nil)
	got, err := reply(t, c, eventStream, raw)
	for _, w := range []string{`"content":"hi"`, `"reasoning_content":"hm"`, `"id":"t1","index":0`, `"arguments":"1}"`, `"finish_reason":"tool_calls"`, `"prompt_tokens":3`, "data: [DONE]\n\n"} {
		if err != nil || !strings.Contains(got, w) {
			t.Errorf("%v, no %s in %s", err, w, got)
		}
	}
	c, _ = bedrockCall(t, "amazon.nova-pro-v1:0", "/v1/messages", body, nil)
	got, _ = reply(t, c, eventStream, raw)
	for _, w := range []string{"event: message_start", `"text_delta"`, `"partial_json":"1}"`, `"stop_reason":"tool_use"`, `"input_tokens":3`, "event: message_stop"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %s in %s", w, got)
		}
	}
	// An exception in the stream reaches the client, and no usage is made up.
	c, _ = bedrockCall(t, "amazon.nova-pro-v1:0", "/v1/chat/completions", body, nil)
	got, _ = reply(t, c, eventStream, append(evFrame("messageStart", `{}`),
		frame([][2]string{{":exception-type", "throttlingException"}, {":message-type", "exception"}}, `{"message":"slow down"}`)...))
	if !strings.Contains(got, `"message":"slow down"`) || strings.Contains(got, "[DONE]") {
		t.Errorf("stream %s", got)
	}
	// Damaged and cut-off streams end with an error.
	bad := bytes.Clone(raw)
	bad[40] ^= 1
	if _, err := reply(t, c, eventStream, bad); err == nil {
		t.Error("damaged frame accepted")
	}
	if _, err := reply(t, c, eventStream, raw[:len(raw)-3]); err == nil {
		t.Error("cut-off frame accepted")
	}
	resp := &http.Response{StatusCode: 403, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"Message":"no access"}`))}
	c.Response(resp)
	if b, _ := io.ReadAll(resp.Body); !strings.Contains(string(b), `"message":"no access"`) {
		t.Errorf("error %s", b)
	}
}

// The example request of the AWS documentation on Signature Version 4.
func TestSignV4(t *testing.T) {
	h := http.Header{"Content-Type": {"application/x-www-form-urlencoded; charset=utf-8"}}
	err := signV4(h, "GET", "https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08", nil, "AKIDEXAMPLE",
		"wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "", "us-east-1", "iam", time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC))
	if got := h.Get("Authorization"); err != nil || !strings.HasSuffix(got, "Signature=5d672d79c15b13162d9279b0855cfba6789a8edb4c82c400e06b5924a6f2b5d7") {
		t.Errorf("%v %s", err, got)
	}
}

func TestBedrockSignature(t *testing.T) {
	c := &Call{URL: "https://bedrock-runtime.us-east-1.amazonaws.com/model/amazon.nova-pro-v1%3A0/converse",
		Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{"messages":[]}`)}
	if err := bedrockAuth(c, "AKIDEXAMPLE", time.Time{}); err != nil || c.Header.Get("Authorization") != "Bearer AKIDEXAMPLE" {
		t.Fatalf("bearer: %v %v", err, c.Header)
	}
	if err := bedrockAuth(c, "AKIAIOSFODNN7EXAMPLE:wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY:tok/en==", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20260102/us-east-1/bedrock/aws4_request, SignedHeaders=content-type;host;x-amz-date;x-amz-security-token, Signature="
	if got := c.Header.Get("Authorization"); !strings.HasPrefix(got, want) || c.Header.Get("X-Amz-Security-Token") != "tok/en==" {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	for base, region := range map[string]string{
		"https://bedrock-runtime-fips.us-gov-west-1.amazonaws.com":               "us-gov-west-1",
		"https://vpce-0a1-b2.bedrock-runtime.ap-northeast-1.vpce.amazonaws.com/": "ap-northeast-1",
		"https://bedrock.internal.example.com":                                   "",
	} {
		if got := awsRegion(base); got != region {
			t.Errorf("%s: region %q", base, got)
		}
		if missing := BedrockRegionMissing(base, "AKIAIOSFODNN7EXAMPLE:s"); missing != (region == "") {
			t.Errorf("%s: missing %v", base, missing)
		}
	}
}

func TestBedrockTestRequest(t *testing.T) {
	u := Upstream{Provider: Bedrock, URL: "https://bedrock-runtime.us-east-1.amazonaws.com", APIKey: "k", Model: "amazon.nova-pro-v1:0"}
	r, err := TestRequest(context.Background(), u)
	if err != nil || r.Method != http.MethodPost || !strings.HasSuffix(r.URL.EscapedPath(), "%3A0/converse") {
		t.Errorf("%v %v", r, err)
	}
	// The probe every 10 seconds costs nothing and carries no credentials.
	r, err = ProbeRequest(context.Background(), u)
	if err != nil || r.Method != http.MethodGet || len(r.Header) != 0 {
		t.Errorf("%v %v", r, err)
	}
}
