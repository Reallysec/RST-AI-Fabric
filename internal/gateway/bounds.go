// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"errors"
	"net/http"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
)

// clientWriteTimeout is how long a client may take to accept writeChunk bytes
// of an answer. One that stops reading is cut off: until its answer is
// written it holds one of the model's slots, which others are waiting for.
const (
	clientWriteTimeout = time.Minute
	writeChunk         = 64 << 10
)

// deadlineWriter gives every chunk of an answer its own write deadline. There is
// none for the answer as a whole: generating it may take minutes.
type deadlineWriter struct {
	http.ResponseWriter
	rc      *http.ResponseController
	timeout time.Duration
}

func newDeadlineWriter(w http.ResponseWriter) *deadlineWriter {
	return &deadlineWriter{ResponseWriter: w, rc: http.NewResponseController(w), timeout: clientWriteTimeout}
}

func (d *deadlineWriter) Unwrap() http.ResponseWriter { return d.ResponseWriter }

func (d *deadlineWriter) extend() { _ = d.rc.SetWriteDeadline(time.Now().Add(d.timeout)) }

func (d *deadlineWriter) Write(b []byte) (n int, err error) {
	for {
		part := b[n:min(n+writeChunk, len(b))]
		d.extend()
		m, err := d.ResponseWriter.Write(part)
		if n += m; err != nil || n >= len(b) {
			return n, err
		}
	}
}

func (d *deadlineWriter) Flush() {
	d.extend()
	_ = d.rc.Flush()
}

// done lifts the deadline: the connection may be reused.
func (d *deadlineWriter) done() { _ = d.rc.SetWriteDeadline(time.Time{}) }

// A decoded JSON body takes far more memory than its text when it consists of
// many small values: 30 MB of "{}" become more than 1 GB. Such bodies (lists of
// token ids are the ordinary ones) are counted against a pool while they are in
// use. Chats and documents stay far below freeJSON and are never counted.
const (
	freeJSON    = 8 << 20
	maxJSON     = 256 << 20 // one request, and all of one project
	maxJSONHeld = 2 * maxJSON
)

var (
	errJSONTooComplex = errors.New("request body has too many values")
	errJSONBusy       = errors.New("too many large requests in progress")
)

var decoded = uploadPool{byProject: map[string]int64{}, perProject: maxJSON, max: maxJSONHeld}

// maxNestedJSON bounds a JSON document inside a string that is decoded on its own.
const maxNestedJSON = 64 << 20

// holdJSON counts body against the pool; release must be called when its
// decoded form is no longer used.
func holdJSON(project string, body []byte) (release func(), err error) {
	n := adapter.JSONSize(body)
	if n <= freeJSON {
		return func() {}, nil
	}
	if n > maxJSON {
		return nil, errJSONTooComplex
	}
	if decoded.reserve(project, n) != nil {
		return nil, errJSONBusy
	}
	return func() { decoded.release(project, n) }, nil
}
