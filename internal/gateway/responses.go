// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
)

// OpenAI Responses API (POST /v1/responses).
//
// The request body is converted to a chat completion right after it is read
// (handle), so everything downstream — content safety, PII, limits, routing,
// upstream providers, metering and content capture — sees the chat format.
// responsesWriter converts the chat completion back into a Response as it is
// written to the client. Errors keep the OpenAI error shape, which is also
// the Responses API's.

// upstreamPath is the client endpoint the upstream request is built for.
func (ep endpoint) upstreamPath() string {
	if ep.responses {
		return "/v1/chat/completions"
	}
	return ep.path
}

type responsesWriter struct {
	http.ResponseWriter
	// req is the original Responses request, echoed in the Response; nil
	// until the body was read (until then only errors are written).
	req map[string]any

	mode   int // one of the rw* modes; decided at WriteHeader
	status int
	buf    bytes.Buffer // JSON body, or the partial SSE line
	stream *adapter.ResponsesStream
	err    error
}

const (
	rwUndecided = iota
	rwPassthrough
	rwJSON
	rwSSE
)

func (rw *responsesWriter) WriteHeader(code int) {
	if rw.mode != rwUndecided {
		return
	}
	switch {
	case code/100 != 2 || rw.req == nil:
		rw.mode = rwPassthrough
		rw.ResponseWriter.WriteHeader(code)
	case strings.HasPrefix(rw.Header().Get("Content-Type"), "text/event-stream"):
		rw.mode = rwSSE
		rw.stream = adapter.NewResponsesStream(rw.req)
		rw.Header().Del("Content-Length")
		rw.ResponseWriter.WriteHeader(code)
	default:
		rw.mode, rw.status = rwJSON, code // written converted in finish
	}
}

func (rw *responsesWriter) Write(p []byte) (int, error) {
	if rw.mode == rwUndecided {
		rw.WriteHeader(http.StatusOK)
	}
	switch rw.mode {
	case rwPassthrough:
		return rw.ResponseWriter.Write(p)
	case rwJSON:
		return rw.buf.Write(p)
	}
	rw.buf.Write(p)
	for {
		line, err := rw.buf.ReadBytes('\n')
		if err != nil { // incomplete line: keep it for the next write
			rest := append([]byte(nil), line...)
			rw.buf.Reset()
			rw.buf.Write(rest)
			break
		}
		rw.sseLine(line)
	}
	if rw.err != nil {
		return 0, rw.err
	}
	return len(p), nil
}

// sseLine converts one chat SSE line; only data lines carry anything.
func (rw *responsesWriter) sseLine(line []byte) {
	data, ok := bytes.CutPrefix(bytes.TrimRight(line, "\r\n"), []byte("data:"))
	if !ok {
		return
	}
	rw.out(rw.stream.Feed(bytes.TrimSpace(data)))
}

func (rw *responsesWriter) out(b []byte) {
	if len(b) == 0 || rw.err != nil {
		return
	}
	_, rw.err = rw.ResponseWriter.Write(b)
}

func (rw *responsesWriter) Flush() {
	if f, ok := rw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (rw *responsesWriter) Unwrap() http.ResponseWriter { return rw.ResponseWriter }

// finish writes the converted JSON body, or ends the event stream.
func (rw *responsesWriter) finish() {
	switch rw.mode {
	case rwJSON:
		body := rw.buf.Bytes()
		if out, err := adapter.ChatToResponse(body, rw.req); err == nil {
			body = out
		}
		rw.ResponseWriter.WriteHeader(rw.status)
		_, _ = rw.ResponseWriter.Write(body)
	case rwSSE:
		if rw.buf.Len() > 0 {
			rw.sseLine(rw.buf.Bytes())
			rw.buf.Reset()
		}
		rw.out(rw.stream.Close())
		rw.Flush()
	}
}
