// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func convert(t *testing.T, c batchConverter, format, content string) ([]convertedLine, batchConverter, error) {
	t.Helper()
	c.text = newTextReader(strings.NewReader(content))
	c.model = "m"
	if format == "csv" {
		c.rows = newCSVRows(c.text)
	} else {
		c.rows = newTxtRows(c.text)
	}
	b, err := io.ReadAll(&c)
	var out []convertedLine
	for l := range strings.Lines(string(b)) {
		var v convertedLine
		if err := json.Unmarshal([]byte(l), &v); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		out = append(out, v)
	}
	return out, c, err
}

func gbk(t *testing.T, s string) string {
	t.Helper()
	b, err := simplifiedchinese.GB18030.NewEncoder().String(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Row numbers are the spreadsheet's: a cell over several lines is one row and
// an empty line counts. Other cells stay with their column, also in rows
// shorter or longer than the header.
func TestConvertCSV(t *testing.T) {
	content := "工号,问题,部门\r\n" +
		"1,\"第一行\n第二行\",销售\r\n" +
		"\r\n" +
		"2,你好,\r\n" +
		"3,  ,财务\r\n" +
		",,\r\n" +
		"4,<b>&\"\r\n"
	content = strings.Replace(content, `<b>&"`, `"<b>&"""`, 1)
	for name, text := range map[string]string{
		"utf-8":          content,
		"utf-8 with BOM": "\xef\xbb\xbf" + content,
		"gb18030":        gbk(t, content),
		// The encoding shows only far into the file.
		"gb18030 late": "id,q,dept\r\n" + strings.Repeat("1,hello,x\r\n", 20_000) + gbk(t, "9,你好,销售\r\n"),
	} {
		lines, c, err := convert(t, batchConverter{prompt: 1, header: true, system: "简短"}, "csv", text)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if name == "gb18030 late" {
			if l := lines[len(lines)-1]; len(lines) != 20_001 || l.CustomID != "row-20002" || l.Body.Messages[1].Content != "你好" {
				t.Errorf("%s: %d lines, last %+v", name, len(lines), l)
			}
			continue
		}
		if !slices.Equal(c.columns, []string{"工号", "部门"}) || c.skipped != 1 || len(lines) != 3 {
			t.Fatalf("%s: columns %q, %d skipped, lines %+v", name, c.columns, c.skipped, lines)
		}
		for i, want := range []struct {
			id, prompt string
			columns    []string
		}{{"row-2", "第一行\n第二行", []string{"1", "销售"}}, {"row-4", "你好", []string{"2", ""}}, {"row-7", `<b>&"`, []string{"4", ""}}} {
			l := lines[i]
			if l.CustomID != want.id || !slices.Equal(l.Columns, want.columns) || l.Body.Model != "m" || len(l.Body.Messages) != 2 ||
				l.Body.Messages[0] != (batchMessage{"system", "简短"}) || l.Body.Messages[1] != (batchMessage{"user", want.prompt}) {
				t.Errorf("%s: line %d = %+v", name, i, l)
			}
		}
	}

	lines, c, err := convert(t, batchConverter{}, "csv", "one\ntwo\n")
	if err != nil || len(lines) != 2 || lines[0].CustomID != "row-1" || c.columns != nil || lines[0].Columns != nil {
		t.Errorf("no header: %+v %v %v", lines, c.columns, err)
	}
}

// A comma in a text without quotes: the rest of it is kept, and the row named.
func TestConvertWideRows(t *testing.T) {
	lines, c, err := convert(t, batchConverter{prompt: 1, header: true}, "csv", "id,q\n1,ok\n\n3,你好,请问天气,谢谢\n4,ok,, \n5,,x\n")
	if err != nil || len(lines) != 3 || c.wide != 2 || !slices.Equal(c.wideRows, []int{4, 6}) || c.skipped != 1 {
		t.Fatalf("%d wide %v, %d skipped, %+v, %v", c.wide, c.wideRows, c.skipped, lines, err)
	}
	if !slices.Equal(c.columns, []string{"id", "column 3", "column 4"}) || !slices.Equal(lines[0].Columns, []string{"1"}) ||
		!slices.Equal(lines[1].Columns, []string{"3", "请问天气", "谢谢"}) || !slices.Equal(lines[2].Columns, []string{"4", "", ""}) {
		t.Errorf("columns %q, lines %+v", c.columns, lines)
	}

	lines, c, err = convert(t, batchConverter{}, "csv", "你好\n你好,天气\n"+strings.Repeat("a,b\n", 9))
	if err != nil || c.wide != 10 || !slices.Equal(c.wideRows, []int{2, 3, 4, 5, 6}) || !slices.Equal(c.columns, []string{"column 2"}) || !slices.Equal(lines[1].Columns, []string{"天气"}) {
		t.Errorf("one column: %d wide %v, columns %q, %v", c.wide, c.wideRows, c.columns, err)
	}

	lines, c, err = convert(t, batchConverter{}, "csv", "q,a\nq"+strings.Repeat(",x", maxBatchColumns+2)+"\n")
	if err != nil || len(c.columns) != maxBatchColumns || len(lines[1].Columns) != maxBatchColumns || lines[1].Columns[maxBatchColumns-1] != "x,x,x" {
		t.Errorf("more cells than columns allowed: %d columns, %v", len(c.columns), err)
	}
}

// All three kinds of line ends read alike, also when a read ends inside CRLF.
func TestConvertLineEnds(t *testing.T) {
	for _, format := range []string{"csv", "txt"} {
		content := "id\n\n你好\n\"再见\"\n"
		if format == "csv" {
			content += "\"a\nb\"\nc\n"
		}
		want, _, err := convert(t, batchConverter{}, format, content)
		if err != nil || len(want) < 3 || want[1].CustomID != "row-3" {
			t.Fatalf("%s: %+v %v", format, want, err)
		}
		for _, end := range []string{"\r", "\r\n"} {
			got, _, err := convert(t, batchConverter{}, format, strings.ReplaceAll(content, "\n", end))
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s with %q: %+v %v", format, end, got, err)
			}
		}
	}
	b, err := io.ReadAll(&lineEnds{r: iotest.OneByteReader(strings.NewReader("a\r\nb\rc\n\r\nd\r"))})
	if err != nil || string(b) != "a\nb\nc\n\nd\n" {
		t.Errorf("%q %v", b, err)
	}
}

func TestConvertTxt(t *testing.T) {
	lines, _, err := convert(t, batchConverter{}, "txt", "一,二\r\n\r\n  三� \"")
	if err != nil || len(lines) != 2 || lines[0].Body.Messages[0].Content != "一,二" ||
		lines[1].CustomID != "row-3" || lines[1].Body.Messages[0].Content != "  三� \"" {
		t.Errorf("%+v %v", lines, err)
	}
}

func TestConvertRejects(t *testing.T) {
	for _, c := range []struct {
		name, format, content string
		conv                  batchConverter
		code                  string
		line                  int
	}{
		{"unclosed quote", "csv", "q\na\n\"b\nc\n", batchConverter{header: true}, "invalid_csv", 3},
		// Would otherwise be collected in memory to the end of the file.
		{"runaway quote", "csv", "q\n\"" + strings.Repeat("x", maxBatchLineBytes+64<<10), batchConverter{header: true}, "line_too_long", 2},
		{"long text line", "txt", "a\n" + strings.Repeat("x", maxBatchLineBytes+100), batchConverter{}, "line_too_long", 2},
		{"UTF-16", "txt", "\xff\xfea\x00b\x00", batchConverter{}, "bad_encoding", 0},
		{"broken character", "csv", "q\n" + gbk(t, "你好你好") + "\n\xff\xff\n", batchConverter{header: true}, "bad_encoding", 3},
		{"no such column", "csv", "q,a\n1,2\n", batchConverter{prompt: 2, header: true}, "invalid_prompt_column", 0},
		{"negative column", "csv", "q,a\n1,2\n", batchConverter{prompt: -1}, "invalid_prompt_column", 0},
		{"too many columns", "csv", strings.Repeat("a,", maxBatchColumns) + "a\n", batchConverter{}, "too_many_columns", 0},
	} {
		_, _, err := convert(t, c.conv, c.format, c.content)
		var ue *uploadError
		if !errors.As(err, &ue) || ue.code != c.code || ue.line != c.line {
			t.Errorf("%s: %.200v, want %s at line %d", c.name, err, c.code, c.line)
		}
	}
}

func TestBatchLiveState(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)
	b := &batchLive{}
	for i := range 4 {
		b.done(now.Add(time.Duration(i) * time.Second))
	}
	if r, d := b.state(now.Add(4*time.Second), 100); r != "" || d != 0 {
		t.Errorf("too early to tell: %q %v", r, d)
	}
	b.done(now.Add(4 * time.Second))
	if _, d := b.state(now.Add(4*time.Second), 100); d != 100*time.Second {
		t.Errorf("one line a second: %v left for 100", d)
	}
	// A busy answer between two good ones is no reason to call it waiting.
	b.waiting(WaitModelBusy)
	if r, d := b.state(now.Add(6*time.Second), 100); r != "" || d == 0 {
		t.Errorf("just refused once: %q %v", r, d)
	}
	if r, d := b.state(now.Add(20*time.Second), 100); r != WaitModelBusy || d != 0 {
		t.Errorf("refused for long: %q %v", r, d)
	}
	b.done(now.Add(21 * time.Second))
	if r, _ := b.state(now.Add(60*time.Second), 100); r != "" {
		t.Errorf("going again: %q", r)
	}
	b.paused()
	if r, d := b.state(now.Add(9*time.Hour), 100); r != "" || d != 0 {
		t.Errorf("after the window was closed: %q %v", r, d)
	}
}

func TestBatchElapsed(t *testing.T) {
	night := BatchConfig{Enabled: true, WindowStart: "22:00", WindowEnd: "08:00"}
	at := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.Local) }
	for _, c := range []struct {
		cfg       BatchConfig
		now       time.Time
		run, want time.Duration
	}{
		{BatchConfig{Enabled: true}, at(12, 0), 30 * time.Hour, 30 * time.Hour},
		{night, at(23, 0), 9 * time.Hour, 9 * time.Hour},
		{night, at(7, 0), 2 * time.Hour, 16 * time.Hour},  // one hour now, 14 closed, one more
		{night, at(7, 0), 11 * time.Hour, 25 * time.Hour}, // exactly the next night
		{night, at(7, 0), 12 * time.Hour, 40 * time.Hour}, // and the one after
		{BatchConfig{Enabled: true, WindowStart: "09:00", WindowEnd: "10:30"}, at(10, 0), time.Hour, 23*time.Hour + 30*time.Minute},
	} {
		if got := c.cfg.elapsed(c.now, c.run); got != c.want {
			t.Errorf("%s-%s at %s: %v of work ends after %v, want %v", c.cfg.WindowStart, c.cfg.WindowEnd, c.now.Format("15:04"), c.run, got, c.want)
		}
	}
}
