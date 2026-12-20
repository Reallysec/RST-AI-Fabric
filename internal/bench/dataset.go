// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package bench

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const (
	// MaxDatasetPrompts is how many prompts a dataset keeps: the first ones in
	// the file, so the same file always gives the same prompts.
	MaxDatasetPrompts = 1000
	// maxPromptBytes leaves out prompts longer than this (about 16k tokens).
	maxPromptBytes = 64 << 10
)

var (
	// ErrNotShareGPT: the file is not a JSON array of {conversations: [...]}.
	ErrNotShareGPT = errors.New("not a ShareGPT file")
	// ErrNoPrompts: the file is ShareGPT but holds no usable question.
	ErrNoPrompts = errors.New("no prompts in the file")
)

// ParseShareGPT reads a ShareGPT file, a JSON array of
// {"conversations": [{"from": "human", "value": "..."}, ...]}, and returns the
// first question of each conversation, at most MaxDatasetPrompts. It reads the
// array one item at a time, so a large file does not need to fit in memory
// twice. Other fields are ignored; conversations without a question from
// "human" or "user" are skipped.
func ParseShareGPT(r io.Reader) ([]string, error) {
	dec := json.NewDecoder(r)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil, notShareGPT(err)
	}
	var prompts []string
	for dec.More() && len(prompts) < MaxDatasetPrompts {
		var item struct {
			Conversations []struct {
				From  string `json:"from"`
				Value string `json:"value"`
			} `json:"conversations"`
		}
		if err := dec.Decode(&item); err != nil {
			return nil, notShareGPT(err)
		}
		if item.Conversations == nil {
			return nil, ErrNotShareGPT
		}
		for _, c := range item.Conversations {
			from := strings.ToLower(c.From)
			if from != "human" && from != "user" {
				continue
			}
			// PostgreSQL cannot store NUL in JSONB.
			if v := strings.TrimSpace(strings.ReplaceAll(c.Value, "\x00", "")); v != "" && len(v) <= maxPromptBytes {
				prompts = append(prompts, v)
			}
			break // only the first question: later turns need the answers before them
		}
	}
	if len(prompts) < MaxDatasetPrompts { // read to the end: a cut-off file is not used
		if tok, err := dec.Token(); err != nil || tok != json.Delim(']') {
			return nil, notShareGPT(err)
		}
	}
	if len(prompts) == 0 {
		return nil, ErrNoPrompts
	}
	return prompts, nil
}

// notShareGPT keeps a read error (such as a body over the size limit) and
// turns a syntax error into ErrNotShareGPT.
func notShareGPT(err error) error {
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	if err == nil || err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &syntax) || errors.As(err, &typ) {
		return ErrNotShareGPT
	}
	return err
}
