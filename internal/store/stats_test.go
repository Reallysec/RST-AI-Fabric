// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"slices"
	"testing"
)

func TestModelLogNames(t *testing.T) {
	cases := []struct {
		m    Model
		want []string
	}{
		{Model{Name: "qwen3"}, []string{"qwen3"}},
		{Model{Name: "qwen3", Aliases: []string{"gpt-4o", "qwen"}}, []string{"qwen3", "gpt-4o", "qwen"}},
		{Model{Name: "qwen3", Aliases: []string{"qwen3", "", "qwen", "qwen"}}, []string{"qwen3", "qwen"}},
	}
	for _, c := range cases {
		if got := c.m.LogNames(); !slices.Equal(got, c.want) {
			t.Errorf("LogNames(%+v) = %v, want %v", c.m, got, c.want)
		}
	}
}

func TestLogWhereModels(t *testing.T) {
	names := []string{"qwen3", "gpt-4o"}
	where, args := logWhere(LogFilter{Model: "x", Models: names})
	if want := "WHERE l.model = $1 AND l.model = ANY($2)"; where != want {
		t.Errorf("where = %q, want %q", where, want)
	}
	if len(args) != 2 || args[0] != "x" || !slices.Equal(args[1].([]string), names) {
		t.Errorf("args = %v", args)
	}
	if where, _ := logWhere(LogFilter{}); where != "" {
		t.Errorf("empty filter where = %q", where)
	}
}
