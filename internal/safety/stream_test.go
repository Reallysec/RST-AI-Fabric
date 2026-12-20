// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package safety

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// feed pushes pieces and returns what came out after each, then the rest.
func feed(s *Stream, pieces ...string) []string {
	out := make([]string, 0, len(pieces)+1)
	for _, p := range pieces {
		out = append(out, s.Push(p, false))
	}
	return append(out, s.Push("", true))
}

func TestStreamMask(t *testing.T) {
	m := New([]string{"机密项目", "secret", "sec", "项目组"})
	for _, c := range []struct {
		in, want []string
	}{
		// Held from the first rune of a possible word, released when it is none.
		{[]string{"这是机", "密", "项", "目。"}, []string{"这是", "", "", "***。", ""}},
		{[]string{"机", "会"}, []string{"", "机会", ""}},
		{[]string{"see SEC", "RET now"}, []string{"see ", "*** now", ""}},
		{[]string{"a sec", "ond"}, []string{"a ", "***ond", ""}},
		// Ends while a word is only begun.
		{[]string{"机密"}, []string{"", "机密"}},
		// Two overlapping words: the second one's start is already masked.
		{[]string{"机密项目", "组长"}, []string{"***", "长", ""}},
	} {
		if got := feed(m.NewStream(false), c.in...); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q -> %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStreamBlock(t *testing.T) {
	m := New([]string{"机密项目", "secret"})
	s := m.NewStream(true)
	got := s.Push("前文机", false) + "|" + s.Push("密项", false)
	if got != "前文|" || s.Hits() != nil || !s.Held() {
		t.Fatalf("before the word is complete: %q %v", got, s.Hits())
	}
	if out := s.Push("目和Secret后文", false); out != "" || !reflect.DeepEqual(s.Hits(), []string{"机密项目", "secret"}) {
		t.Fatalf("word complete: %q %v", out, s.Hits())
	}
	if out := s.Push("更多", true); out != "" || s.Held() {
		t.Fatalf("after the end: %q", out)
	}
	s = m.NewStream(true)
	if out := s.Push("安全的前文secret", false); out != "安全的前文" {
		t.Fatalf("text before the word = %q", out)
	}
}

// However a text is cut, the stream gives what Mask gives for the whole, and
// block mode stops exactly at the first word and never shows a part of it.
func TestStreamEqualsWholeText(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	alphabet := []rune("aAbBc密机")
	word := func(n int) string {
		r := make([]rune, n)
		for i := range r {
			r[i] = alphabet[rng.Intn(len(alphabet))]
		}
		return string(r)
	}
	for i := 0; i < 20000; i++ {
		words := make([]string, 1+rng.Intn(4))
		for j := range words {
			words[j] = word(1 + rng.Intn(5))
		}
		m := New(words)
		text := []rune(word(rng.Intn(24)))
		var pieces []string
		for rest := text; len(rest) > 0; {
			n := 1 + rng.Intn(min(4, len(rest)))
			pieces = append(pieces, string(rest[:n]))
			rest = rest[n:]
		}
		want, _ := m.Mask(string(text))
		if got := strings.Join(feed(m.NewStream(false), pieces...), ""); got != want {
			t.Fatalf("words %q pieces %q: mask %q, want %q", words, pieces, got, want)
		}

		s := m.NewStream(true)
		got := strings.Join(feed(s, pieces...), "")
		if len(m.Find(string(text))) == 0 {
			if got != string(text) || s.Hits() != nil {
				t.Fatalf("words %q pieces %q: clean text became %q", words, pieces, got)
			}
			continue
		}
		if s.Hits() == nil || !strings.HasPrefix(string(text), got) || m.Find(got) != nil {
			t.Fatalf("words %q pieces %q: block gave %q, hits %q", words, pieces, got, s.Hits())
		}
		// Nothing of the word that ended the text was passed on.
		hits, _ := m.scan(text)
		first := hits[0] // the word completed first; only words completed in the same piece may start earlier
		if n := len([]rune(got)); n > first.start {
			t.Fatalf("words %q pieces %q: %q shows part of %q", words, pieces, got, string(text[first.start:first.end]))
		}
	}
}
