// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"strings"
	"testing"
)

// JSON tool results become objects for Gemini up to a limit for the whole
// request, so that many of them cannot take more memory than one.
func TestGeminiToolResultsAreBounded(t *testing.T) {
	small := `{"ok":true}`
	large := `{"a":[` + strings.Repeat("{},", 40<<10) + `{}]}` // just under 6 MiB decoded
	var msgs []any
	for _, c := range []string{small, large, large, large, small} {
		msgs = append(msgs, obj{"role": "tool", "tool_call_id": "f", "content": c})
	}
	out := openAIToGeminiRequest(obj{"messages": msgs})
	var got []bool
	for _, p := range out["contents"].([]obj)[0]["parts"].([]any) {
		r := p.(obj)["functionResponse"].(obj)["response"].(obj)
		_, text := r["content"]
		got = append(got, !text)
	}
	if want := []bool{true, true, false, false, true}; len(got) != 5 || got[0] != want[0] || got[1] != want[1] || got[2] || got[3] || !got[4] {
		t.Fatalf("decoded %v, want %v", got, want)
	}
}
