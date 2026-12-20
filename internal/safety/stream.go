// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package safety

import "strings"

// Stream screens one text that arrives in pieces, such as the deltas of a
// streamed reply. A word may be split across pieces, so the trailing runes
// that could still become a configured word are held back until the next piece
// decides; that is always less than the longest word.
//
// In mask mode the pieces returned by Push add up to exactly what Mask returns
// for the whole text. In block mode the first word found ends the text: Push
// returns what came before it and Hits names the words.
type Stream struct {
	m     *Matcher
	block bool

	carry   []rune // held runes, not returned yet
	covered int    // leading runes of carry that belong to a word already found
	open    bool   // the last rune returned was masked: a word going on adds no second ***
	hits    []string
}

// NewStream starts screening one text.
func (m *Matcher) NewStream(block bool) *Stream { return &Stream{m: m, block: block} }

// Hits returns the words that ended the text (block mode), nil if none did.
func (s *Stream) Hits() []string { return s.hits }

// Held reports whether text is held back.
func (s *Stream) Held() bool { return len(s.carry) > 0 }

// Push adds a piece and returns the text that is safe to pass on. final
// releases everything: no more text follows.
func (s *Stream) Push(delta string, final bool) string {
	if s.hits != nil {
		return ""
	}
	runes := append(s.carry, []rune(delta)...)
	hits, hold := s.m.scan(runes)
	if s.block && len(hits) > 0 {
		first := len(runes)
		seen := map[int]bool{}
		for _, h := range hits {
			first = min(first, h.start)
			if !seen[h.word] {
				seen[h.word] = true
				s.hits = append(s.hits, s.m.words[h.word])
			}
		}
		s.carry = nil
		return string(runes[:first])
	}
	masked := make([]bool, len(runes))
	for i := 0; i < s.covered; i++ {
		masked[i] = true
	}
	for _, h := range hits {
		for i := h.start; i < h.end; i++ {
			masked[i] = true
		}
	}
	cut := len(runes)
	if !final {
		cut -= hold
	}
	var b strings.Builder
	for i, r := range runes[:cut] {
		switch {
		case !masked[i]:
			b.WriteRune(r)
		case !s.open:
			b.WriteString("***")
		}
		s.open = masked[i]
	}
	s.carry = append([]rune(nil), runes[cut:]...)
	s.covered = 0
	for s.covered < len(s.carry) && masked[cut+s.covered] {
		s.covered++
	}
	return b.String()
}
