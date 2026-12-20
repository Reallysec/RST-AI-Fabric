// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// Turns a .csv or .txt file with one prompt per row into batch lines. The
// custom_id is the row number the person sees in the spreadsheet or editor,
// and a line carries the row's other columns, so a result finds its row again.

const maxBatchColumns = 200

// maxWideRows is how many rows wider than the first one are named.
const maxWideRows = 5

var errBatchEncoding = badUpload("bad_encoding", "the file is neither UTF-8 nor GB18030 text")

// rowReader returns the file's rows. A row is never empty: blank ones are
// left out, but counted in the row number.
type rowReader interface {
	next() (row int, cells []string, err error) // io.EOF at the end
}

// lineEnds turns CRLF and the bare CR of old Mac files into LF, as the
// console's preview does. It applies inside quotes too: there csv.Reader would
// turn CRLF into LF anyway.
type lineEnds struct {
	r  io.Reader
	cr bool // the last byte read was a CR
}

func (l *lineEnds) Read(p []byte) (int, error) {
	for {
		n, err := l.r.Read(p)
		out := p[:0]
		for _, c := range p[:n] {
			if c != '\n' || !l.cr {
				if c == '\r' {
					out = append(out, '\n')
				} else {
					out = append(out, c)
				}
			}
			l.cr = c == '\r'
		}
		if len(out) > 0 || err != nil || len(p) == 0 {
			return len(out), err
		}
	}
}

// txtRows takes every line as one cell.
type txtRows struct {
	sc  *bufio.Scanner
	row int
}

func newTxtRows(src io.Reader) *txtRows {
	sc := bufio.NewScanner(&lineEnds{r: src})
	sc.Buffer(make([]byte, 64<<10), maxBatchLineBytes)
	return &txtRows{sc: sc}
}

func (t *txtRows) next() (int, []string, error) {
	for t.sc.Scan() {
		t.row++
		if s := t.sc.Text(); strings.TrimSpace(s) != "" {
			return t.row, []string{s}, nil
		}
	}
	err := t.sc.Err()
	switch {
	case err == nil:
		err = io.EOF
	case errors.Is(err, bufio.ErrTooLong):
		err = rowTooLong(t.row + 1)
	}
	return t.row, nil, err
}

func rowTooLong(row int) error {
	return badUploadLine("line_too_long", row, fmt.Sprintf("row %d is longer than %d MB", row, maxBatchLineBytes>>20))
}

type csvRows struct {
	src  *rowLimit
	rd   *csv.Reader
	row  int
	line int // of the file, where the last row ended
}

// rowLimit fails once a single row has read more than a line may hold: an
// unclosed quote would otherwise take the whole file into memory.
type rowLimit struct {
	r    io.Reader
	left int
	err  error // why reading failed: inside quotes csv.Reader reports a missing quote instead
}

func (l *rowLimit) Read(p []byte) (n int, err error) {
	if l.left <= 0 {
		err = bufio.ErrTooLong
	} else {
		n, err = l.r.Read(p[:min(len(p), l.left)])
		l.left -= n
	}
	if err != nil && err != io.EOF {
		l.err = err
	}
	return n, err
}

func newCSVRows(src io.Reader) *csvRows {
	limit := &rowLimit{r: &lineEnds{r: src}}
	rd := csv.NewReader(limit)
	rd.FieldsPerRecord = -1
	return &csvRows{src: limit, rd: rd}
}

func (c *csvRows) next() (int, []string, error) {
	for {
		c.src.left = maxBatchLineBytes
		cells, err := c.rd.Read()
		if err != nil && c.src.err != nil {
			err = c.src.err
		}
		var pe *csv.ParseError
		switch {
		case errors.Is(err, bufio.ErrTooLong):
			return 0, nil, rowTooLong(c.row + 1)
		case errors.As(err, &pe):
			// The line of the file, where an editor finds the quote.
			return 0, nil, badUploadLine("invalid_csv", pe.StartLine, fmt.Sprintf("line %d: %v", pe.StartLine, pe.Err))
		case err != nil:
			return 0, nil, err
		}
		// The reader passes over empty lines; a spreadsheet counts them.
		first, _ := c.rd.FieldPos(0)
		last, _ := c.rd.FieldPos(len(cells) - 1)
		c.row += first - c.line
		c.line = last + strings.Count(cells[len(cells)-1], "\n")
		if slices.ContainsFunc(cells, func(s string) bool { return strings.TrimSpace(s) != "" }) {
			return c.row, cells, nil
		}
	}
}

// batchConverter reads as the JSONL file made from the rows.
type batchConverter struct {
	text          *textReader
	rows          rowReader
	model, system string
	prompt        int      // index of the prompt's column
	columns       []string // names of the other columns; nil = the file has none
	header        bool     // the first row holds names
	started       bool
	width         int   // cells in the first row
	skipped       int   // rows with no prompt
	wide          int   // rows with more cells than the first one
	wideRows      []int // the first of them
	buf           []byte
}

func (c *batchConverter) Read(p []byte) (int, error) {
	for len(c.buf) == 0 {
		row, cells, err := c.rows.next()
		if err != nil {
			return 0, err
		}
		if err := c.add(row, cells); err != nil {
			return 0, err
		}
	}
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n, nil
}

type batchMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// convertedLine is a batch line with the row's other cells.
type convertedLine struct {
	CustomID string   `json:"custom_id"`
	Method   string   `json:"method"`
	URL      string   `json:"url"`
	Columns  []string `json:"columns,omitempty"`
	Body     struct {
		Model    string         `json:"model"`
		Messages []batchMessage `json:"messages"`
	} `json:"body"`
}

func (c *batchConverter) add(row int, cells []string) error {
	for _, s := range cells {
		if !utf8.ValidString(s) || c.text.decoded && strings.ContainsRune(s, utf8.RuneError) {
			return badUploadLine("bad_encoding", row, fmt.Sprintf("row %d is neither UTF-8 nor GB18030 text", row))
		}
	}
	if !c.started {
		c.started, c.width = true, len(cells)
		if len(cells) > maxBatchColumns {
			return badUpload("too_many_columns", fmt.Sprintf("a file can have at most %d columns", maxBatchColumns))
		}
		if c.prompt < 0 || c.prompt >= len(cells) {
			return badUpload("invalid_prompt_column", "the file has no such column")
		}
		for i := range cells {
			name := ""
			if c.header {
				name = truncateRunes(strings.TrimSpace(cells[i]), 200)
			}
			if name == "" {
				name = fmt.Sprintf("column %d", i+1)
			}
			if i != c.prompt {
				c.columns = append(c.columns, name)
			}
		}
		if c.header {
			return nil
		}
	}
	for len(cells) > c.width && strings.TrimSpace(cells[len(cells)-1]) == "" {
		cells = cells[:len(cells)-1]
	}
	// More cells than the first row: most likely a comma in a text without
	// quotes, so the prompt may be cut. The cells are kept, and the person told.
	if len(cells) > c.width {
		if c.wide++; len(c.wideRows) < maxWideRows {
			c.wideRows = append(c.wideRows, row)
		}
	}
	if c.prompt >= len(cells) || strings.TrimSpace(cells[c.prompt]) == "" {
		c.skipped++
		return nil
	}
	l := convertedLine{CustomID: fmt.Sprintf("row-%d", row), Method: "POST", URL: batchEndpoints[0]}
	others := slices.Concat(cells[:c.prompt], cells[c.prompt+1:])
	if len(others) > maxBatchColumns {
		others = append(others[:maxBatchColumns-1], strings.Join(others[maxBatchColumns-1:], ","))
	}
	for len(c.columns) < len(others) {
		c.columns = append(c.columns, fmt.Sprintf("column %d", len(c.columns)+2)) // the prompt's is not among them
	}
	if len(c.columns) > 0 {
		l.Columns = make([]string, len(c.columns))
		copy(l.Columns, others)
	}
	l.Body.Model = c.model
	if c.system != "" {
		l.Body.Messages = append(l.Body.Messages, batchMessage{"system", c.system})
	}
	l.Body.Messages = append(l.Body.Messages, batchMessage{"user", cells[c.prompt]})
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(l); err != nil {
		return err
	}
	if c.buf = b.Bytes(); len(c.buf) > maxBatchLineBytes {
		return rowTooLong(row)
	}
	return nil
}

// textReader reads a text file as UTF-8. Chinese Excel saves .csv in GB18030
// (GBK) unless told otherwise, so the encoding is taken from the first part
// of the file that is not plain ASCII.
type textReader struct {
	src   *bufio.Reader
	out   io.Reader // set once the encoding is known
	begun bool
	// decoded: the file is GB18030; what that cannot be reads as U+FFFD.
	decoded bool
}

const textSniff = 64 << 10

func newTextReader(src io.Reader) *textReader {
	return &textReader{src: bufio.NewReaderSize(src, textSniff)}
}

func (t *textReader) Read(p []byte) (int, error) {
	if t.out == nil {
		head, err := t.src.Peek(textSniff)
		if len(head) == 0 {
			return 0, err
		}
		if !t.begun {
			t.begun = true
			if bom := []byte("\xef\xbb\xbf"); bytes.HasPrefix(head, bom) {
				_, _ = t.src.Discard(len(bom))
				t.out = t.src
				return t.Read(p)
			}
		}
		if bytes.IndexByte(head, 0) >= 0 { // UTF-16, or no text at all
			return 0, errBatchEncoding
		}
		if i := bytes.IndexFunc(head, func(r rune) bool { return r >= utf8.RuneSelf }); i < 0 {
			return t.src.Read(p[:min(len(p), len(head))]) // both encodings read alike
		} else if i > 0 {
			return t.src.Read(p[:min(len(p), i)])
		}
		if validUTF8Head(head) {
			t.out = t.src
		} else {
			t.out, t.decoded = simplifiedchinese.GB18030.NewDecoder().Reader(t.src), true
		}
	}
	n, err := t.out.Read(p)
	if bytes.IndexByte(p[:n], 0) >= 0 {
		return 0, errBatchEncoding
	}
	return n, err
}

// validUTF8Head is utf8.Valid for a text that may end inside a character.
func validUTF8Head(b []byte) bool {
	for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
		if c := b[len(b)-i]; utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-i:]) {
				b = b[:len(b)-i]
			}
			break
		}
	}
	return utf8.Valid(b)
}
