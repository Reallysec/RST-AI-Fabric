// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// MaxEvent bounds one line and one event of an event stream. It leaves room for
// an image in a chunk; a server that never ends a line cannot use up the
// gateway's memory.
const MaxEvent = 16 << 20

// ErrEventTooLarge ends a stream whose line or event is larger than MaxEvent.
var ErrEventTooLarge = errors.New("event too large")

// ReadLine is r.ReadBytes('\n') for lines of at most MaxEvent bytes.
func ReadLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > MaxEvent {
			return nil, ErrEventTooLarge
		}
		line = append(line, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

// NewClient returns a client for model servers. It follows redirects only to
// the same server: requests carry the upstream's key and the user's prompt,
// and their target must be one an administrator has entered.
func NewClient(tr http.RoundTripper) *http.Client {
	return &http.Client{Transport: tr, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !sameServer(via[0].URL, next.URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

// sameServer also accepts a move from http to https on the default ports.
func sameServer(from, to *url.URL) bool {
	if !strings.EqualFold(from.Hostname(), to.Hostname()) {
		return false
	}
	return from.Scheme == to.Scheme && port(from) == port(to) ||
		from.Scheme == "http" && port(from) == "80" && to.Scheme == "https" && port(to) == "443"
}

func port(u *url.URL) string {
	switch {
	case u.Port() != "":
		return u.Port()
	case u.Scheme == "https":
		return "443"
	}
	return "80"
}

// JSONSize estimates the memory b's values take once decoded, strings excluded.
// The arguments of tool calls are JSON in a string and decoded later
// (guard.go, parseArgs), so they count too.
func JSONSize(b []byte) (n int64) {
	var last []byte // the last string
	quoted, start, args := false, 0, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if quoted {
			switch c {
			case '\\':
				i++
			case '"':
				quoted, last = false, b[start:i+1]
				var s string
				if args && json.Unmarshal(last, &s) == nil {
					n += JSONSize([]byte(s))
				}
				args = false
			}
			continue
		}
		switch c {
		case '"':
			quoted, start = true, i
		case '{':
			n, args = n+96, false
		case '[':
			n, args = n+64, false
		case ':':
			n += 64
			args = string(last) == `"arguments"` || bytes.IndexByte(last, '\\') >= 0 // maybe an escaped "arguments"
		case ',':
			n, args = n+48, false
		}
	}
	return n
}
