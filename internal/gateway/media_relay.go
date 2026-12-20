// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// maxMediaResponse bounds one image or audio response. It is streamed, so
	// this stops an upstream that never ends; it is not held in memory.
	maxMediaResponse = 512 << 20
	// maxScan bounds what is kept of a JSON response (or one SSE event) to
	// read its usage, with strings cut to maxScanString.
	maxScan       = 8 << 20
	maxScanString = maxCapture
)

// relayMedia streams a successful image or audio response to the client and
// decides what it is charged:
//
//   - The tokens the upstream reports. They are estimated only when the client
//     left before the usage arrived, which is usually after the image data.
//   - The images it returned, or one audio call. A response the upstream broke
//     off or ended with an error event costs nothing beyond the images already
//     delivered; one the client abandoned is charged, since the work was done.
func (g *Gateway) relayMedia(w http.ResponseWriter, resp *http.Response, req *request) {
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	scan := newMediaScan(req, mt)
	copyHeaders(w, resp)
	if resp.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	var total int64
	var failed error
	gone := false
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if total == 0 {
				if scan.kind == scanSSE || scan.kind == scanBinary && resp.ContentLength < 0 {
					ttft := int(time.Since(req.log.CreatedAt).Milliseconds())
					req.log.TTFTMS = &ttft
				}
				w.WriteHeader(resp.StatusCode)
			}
			total += int64(n)
			scan.write(buf[:n])
			if _, werr := w.Write(buf[:n]); werr != nil {
				gone = true
				break
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err == io.EOF {
			break
		}
		if err == nil && total > maxMediaResponse {
			err = errors.New("response too large")
		}
		if err != nil {
			// The upstream request carries the client's context, as in pipeStream.
			if gone = resp.Request != nil && resp.Request.Context().Err() != nil; !gone {
				failed = err
			}
			break
		}
	}
	scan.finish(mt, total)

	req.units = scan.images
	fail := func(msg string) { req.log.Error = &msg }
	switch {
	case gone && scan.failure == "":
		fail("client disconnected")
		req.units = max(scan.images, requestedUnits(req.ep, req.body))
		if !req.gotUsage {
			req.tok = req.estimateTokens()
		}
	case failed != nil && total == 0:
		fail("upstream read failed: " + failed.Error())
		req.log.StatusCode = http.StatusBadGateway
		w.Header().Del("Content-Length")
		writeError(w, false, http.StatusBadGateway, "server_error", "upstream_error", "upstream read failed")
	case failed != nil:
		fail("stream interrupted: " + failed.Error())
		req.abort = true // a cut-off file must not look complete
	case scan.failure != "":
		fail("upstream error in response: " + scan.failure)
	case total == 0:
		w.WriteHeader(resp.StatusCode) // nothing was produced: not charged
	case !scan.counted:
		req.units = requestedUnits(req.ep, req.body)
	}
}

const (
	scanBinary = iota
	scanText
	scanJSON
	scanSSE
)

// mediaScan reads a response as it streams past: usage, images returned, an
// error event and, for projects that retain conversations, its text.
type mediaScan struct {
	req     *request
	kind    int
	doc     jsonScan
	images  int
	counted bool // images is what the upstream returned, even when 0
	failure string
}

func newMediaScan(req *request, mediaType string) *mediaScan {
	s := &mediaScan{req: req}
	switch {
	case mediaType == "text/event-stream":
		s.kind = scanSSE
	case mediaType == "application/json":
		s.kind = scanJSON
	case strings.HasPrefix(mediaType, "text/"), mediaType == "application/x-subrip":
		s.kind = scanText // transcripts as text, srt or vtt
	}
	return s
}

func (s *mediaScan) write(p []byte) {
	switch s.kind {
	case scanText:
		s.req.capture.add(string(p))
	case scanJSON:
		s.doc.write(p)
	case scanSSE:
		for {
			i := bytes.IndexByte(p, '\n')
			if i < 0 {
				s.doc.write(p)
				return
			}
			s.doc.write(p[:i])
			s.event()
			p = p[i+1:]
		}
	}
}

// mediaPayload is what the gateway reads of a JSON response or SSE event.
type mediaPayload struct {
	Type  string             `json:"type"`
	Usage *usage             `json:"usage"`
	Data  *[]json.RawMessage `json:"data"`
	Error json.RawMessage    `json:"error"`
	Delta json.RawMessage    `json:"delta"`
}

func (s *mediaScan) read(b []byte) (p mediaPayload) {
	_ = json.Unmarshal(b, &p) // fields of another shape are left out
	if s.req.tok.merge(p.Usage) {
		s.req.gotUsage = true
	}
	if p.Type == "error" || len(p.Error) > 0 && string(p.Error) != "null" {
		s.failure = truncate(string(b), 500)
	}
	return p
}

// event handles one complete SSE line.
func (s *mediaScan) event() {
	defer s.doc.reset()
	data, ok := sseData(bytes.TrimRight(s.doc.buf, "\r"))
	if !ok || s.doc.overflow || bytes.HasPrefix(data, []byte("[DONE]")) {
		return
	}
	p := s.read(data)
	if s.req.ep.media == mediaImage && strings.HasSuffix(p.Type, ".completed") { // image_generation.completed, image_edit.completed
		s.images++
		s.counted = true
	}
	if s.req.capture == nil {
		return
	}
	var delta string
	if p.Type == "transcript.text.delta" && json.Unmarshal(p.Delta, &delta) == nil {
		s.req.capture.add(delta)
	} else {
		s.req.capture.addChunk(data) // vLLM streams transcripts as chat chunks
	}
}

// finish reads what is complete only now, and leaves a placeholder in the
// retained conversation when the response had no text.
func (s *mediaScan) finish(mediaType string, total int64) {
	c := s.req.capture
	switch {
	case s.kind == scanSSE:
		s.event()
	case s.kind == scanJSON && !s.doc.overflow:
		p := s.read(s.doc.buf)
		if s.req.ep.media == mediaImage && p.Data != nil {
			s.images, s.counted = len(*p.Data), true
		}
		var v any
		if c != nil && json.Unmarshal(s.doc.buf, &v) == nil {
			b, _ := marshalNoEscape(withoutBinary("", v))
			c.add(string(b))
		}
	}
	if c != nil && c.response.Len() == 0 && total > 0 {
		c.add(fmt.Sprintf("[%s, %d bytes]", truncate(mediaType, 100), total))
	}
}

// jsonScan keeps a copy of a JSON document with every long string cut short,
// so the usage next to megabytes of base64 can be read in little memory.
type jsonScan struct {
	buf      []byte
	overflow bool // the document is too large even so; buf is incomplete

	inString, escaped, dropping bool
	hex                         int // digits left of a \uXXXX escape, which must not be split
	n                           int // bytes of the current string kept
}

func (s *jsonScan) reset() { *s = jsonScan{buf: s.buf[:0]} }

func (s *jsonScan) write(p []byte) {
	for i := 0; i < len(p); i++ {
		if s.dropping && !s.escaped { // skip ahead to the end of the string
			j := bytes.IndexAny(p[i:], `"\`)
			if j < 0 {
				return
			}
			i += j
		}
		s.step(p[i])
	}
}

func (s *jsonScan) step(c byte) {
	switch {
	case !s.inString:
		if c == '"' {
			s.inString, s.dropping, s.n, s.hex = true, false, 0, 0
		}
	case s.escaped:
		s.escaped = false
		if c == 'u' {
			s.hex = 4
		}
	case c == '"':
		s.inString, s.dropping = false, false
	default:
		if s.hex > 0 {
			s.hex--
		} else if s.n >= maxScanString {
			s.dropping = true
		}
		s.escaped = c == '\\'
	}
	if s.dropping {
		return
	}
	if len(s.buf) >= maxScan {
		s.overflow = true
		return
	}
	s.buf = append(s.buf, c)
	s.n++
}
