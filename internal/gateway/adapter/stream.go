// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// event is one server-sent event. name is empty for OpenAI/Gemini streams.
type event struct {
	name string
	data []byte
}

// eventConv translates a stream event by event. close is called once at
// upstream EOF and returns any trailing events.
type eventConv interface {
	event(e event) []event
	close() []event
}

// chain runs converters in sequence (e.g. Gemini -> OpenAI -> Anthropic).
type chain []eventConv

func (c chain) event(e event) []event {
	evs := []event{e}
	for _, cv := range c {
		var next []event
		for _, x := range evs {
			next = append(next, cv.event(x)...)
		}
		evs = next
	}
	return evs
}

func (c chain) close() []event {
	var evs []event
	for _, cv := range c {
		var next []event
		for _, x := range evs {
			next = append(next, cv.event(x)...)
		}
		evs = append(next, cv.close()...)
	}
	return evs
}

// streamBody reads upstream SSE and yields translated SSE.
type streamBody struct {
	src  io.ReadCloser
	rd   *bufio.Reader
	conv eventConv
	buf  bytes.Buffer
	err  error
}

func newStreamBody(src io.ReadCloser, conv eventConv) *streamBody {
	return &streamBody{src: src, rd: bufio.NewReaderSize(src, 64<<10), conv: conv}
}

func (s *streamBody) Close() error { return s.src.Close() }

func (s *streamBody) Read(p []byte) (int, error) {
	for s.buf.Len() == 0 {
		if s.err != nil {
			return 0, s.err
		}
		ev, err := s.next()
		if ev != nil {
			s.write(s.conv.event(*ev))
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				s.write(s.conv.close())
			}
			s.err = err
		}
	}
	return s.buf.Read(p)
}

func (s *streamBody) write(evs []event) {
	for _, e := range evs {
		if e.name != "" {
			s.buf.WriteString("event: ")
			s.buf.WriteString(e.name)
			s.buf.WriteByte('\n')
		}
		s.buf.WriteString("data: ")
		s.buf.Write(e.data)
		s.buf.WriteString("\n\n")
	}
}

// next reads one event (lines up to a blank line). It returns the event
// pending at EOF together with io.EOF.
func (s *streamBody) next() (*event, error) {
	var ev event
	var data [][]byte
	have, size := false, 0
	for {
		line, err := ReadLine(s.rd)
		if size += len(line); size > MaxEvent {
			return nil, ErrEventTooLarge
		}
		line = bytes.TrimRight(line, "\r\n")
		switch {
		case len(line) == 0:
			if have && err == nil {
				ev.data = bytes.Join(data, []byte("\n"))
				return &ev, nil
			}
		case line[0] == ':': // comment / keep-alive
		default:
			field, value, _ := bytes.Cut(line, []byte(":"))
			value = bytes.TrimPrefix(value, []byte(" "))
			switch string(field) {
			case "event":
				ev.name = string(value)
				have = true
			case "data":
				data = append(data, append([]byte(nil), value...))
				have = true
			}
		}
		if err != nil {
			if have && len(data) > 0 {
				ev.data = bytes.Join(data, []byte("\n"))
				return &ev, err
			}
			return nil, err
		}
	}
}
