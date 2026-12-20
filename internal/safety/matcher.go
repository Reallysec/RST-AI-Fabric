// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package safety implements keyword screening for prompts (Aho-Corasick over
// runes, case-insensitive), so thousands of words cost one pass over the text.
package safety

import (
	"strings"
	"unicode"
)

type node struct {
	next  map[rune]int
	fail  int
	depth int   // runes from the root
	out   []int // indexes of words ending here
}

// Matcher finds configured words in text.
type Matcher struct {
	nodes []node
	words []string
	lens  []int // rune length of each word
}

// New builds a matcher; empty words are ignored, duplicates collapse.
func New(words []string) *Matcher {
	m := &Matcher{nodes: []node{{next: map[rune]int{}}}}
	seen := map[string]bool{}
	for _, w := range words {
		w = strings.TrimSpace(w)
		key := lower(w)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		cur := 0
		n := 0
		for _, r := range key {
			nx, ok := m.nodes[cur].next[r]
			if !ok {
				nx = len(m.nodes)
				m.nodes = append(m.nodes, node{next: map[rune]int{}, depth: n + 1})
				m.nodes[cur].next[r] = nx
			}
			cur = nx
			n++
		}
		m.nodes[cur].out = append(m.nodes[cur].out, len(m.words))
		m.words = append(m.words, w)
		m.lens = append(m.lens, n)
	}
	// BFS to set failure links.
	queue := []int{}
	for _, nx := range m.nodes[0].next {
		queue = append(queue, nx)
	}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for r, v := range m.nodes[u].next {
			f := m.nodes[u].fail
			for f != 0 {
				if _, ok := m.nodes[f].next[r]; ok {
					break
				}
				f = m.nodes[f].fail
			}
			if nx, ok := m.nodes[f].next[r]; ok && nx != v {
				m.nodes[v].fail = nx
			}
			m.nodes[v].out = append(m.nodes[v].out, m.nodes[m.nodes[v].fail].out...)
			queue = append(queue, v)
		}
	}
	return m
}

func lower(s string) string { return strings.Map(unicode.ToLower, s) }

// Empty reports whether no words are configured.
func (m *Matcher) Empty() bool { return m == nil || len(m.words) == 0 }

type hit struct{ start, end, word int } // rune offsets, end exclusive

// scan returns every hit, and how many trailing runes are the beginning of a
// word that further text could complete (see Stream).
func (m *Matcher) scan(runes []rune) ([]hit, int) {
	var hits []hit
	cur := 0
	for i, r := range runes {
		r = unicode.ToLower(r)
		for cur != 0 {
			if _, ok := m.nodes[cur].next[r]; ok {
				break
			}
			cur = m.nodes[cur].fail
		}
		if nx, ok := m.nodes[cur].next[r]; ok {
			cur = nx
		}
		for _, w := range m.nodes[cur].out {
			hits = append(hits, hit{i + 1 - m.lens[w], i + 1, w})
		}
	}
	for cur != 0 && len(m.nodes[cur].next) == 0 { // a finished word: only its suffixes can grow
		cur = m.nodes[cur].fail
	}
	return hits, m.nodes[cur].depth
}

// Find returns the distinct configured words present in text.
func (m *Matcher) Find(text string) []string {
	if m.Empty() || text == "" {
		return nil
	}
	seen := map[int]bool{}
	var out []string
	hits, _ := m.scan([]rune(text))
	for _, h := range hits {
		if !seen[h.word] {
			seen[h.word] = true
			out = append(out, m.words[h.word])
		}
	}
	return out
}

// Mask replaces every occurrence with "***" and reports whether anything changed.
func (m *Matcher) Mask(text string) (string, bool) {
	if m.Empty() || text == "" {
		return text, false
	}
	runes := []rune(text)
	hits, _ := m.scan(runes)
	if len(hits) == 0 {
		return text, false
	}
	masked := make([]bool, len(runes))
	for _, h := range hits {
		for i := h.start; i < h.end; i++ {
			masked[i] = true
		}
	}
	var b strings.Builder
	for i := 0; i < len(runes); {
		if masked[i] {
			b.WriteString("***")
			for i < len(runes) && masked[i] {
				i++
			}
			continue
		}
		b.WriteRune(runes[i])
		i++
	}
	return b.String(), true
}
