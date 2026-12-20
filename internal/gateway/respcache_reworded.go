// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Reworded mode: a question that differs from a stored one only in a fixed set
// of harmless ways gets its answer. It is a comparison of texts, no model is
// asked.
//
// Only the last user message may differ. It must be plain text and short;
// everything before it must match exactly. What questionCore leaves of the
// question takes its place in the key, so the lookup is the same single map
// access as in exact mode.
//
// Nothing else checks a match, so the rule is strict and hits are few: a wrong
// answer costs more than a missed one. What can still go wrong is an
// application whose task is the wording itself (count the characters, rate the
// tone). The usual ones are recognised (wordingTask), but not all can be; the
// console and docs say so.

// maxQuestionRunes keeps long messages out: they are usually material to work
// on, not questions.
const maxQuestionRunes = 500

// rewordable returns what identifies req in reworded mode: its body with the
// last user message blanked, and the core of that message. question is the
// message itself. ok is false when the request can only be matched exactly.
func rewordable(req *request, m *store.Model) (contextBody map[string]any, question, core string, ok bool) {
	msgs, _ := req.body["messages"].([]any)
	if m.CacheMode != CacheReworded || !req.ep.chat || len(msgs) == 0 {
		return nil, "", "", false
	}
	for _, v := range msgs {
		msg, _ := v.(map[string]any)
		if msg == nil || msg["tool_calls"] != nil || msg["function_call"] != nil || msg["role"] == "tool" || msg["role"] == "function" {
			return nil, "", "", false
		}
		switch c := msg["content"].(type) {
		case string:
		case []any:
			for _, p := range c {
				if part, _ := p.(map[string]any); part == nil || part["type"] != "text" {
					return nil, "", "", false
				}
			}
		default:
			return nil, "", "", false
		}
	}
	last := maps.Clone(msgs[len(msgs)-1].(map[string]any))
	if last["role"] != "user" {
		return nil, "", "", false
	}
	switch c := last["content"].(type) {
	case string:
		question, last["content"] = c, ""
	case []any:
		if len(c) != 1 {
			return nil, "", "", false
		}
		part := maps.Clone(c[0].(map[string]any))
		question, _ = part["text"].(string)
		part["text"] = ""
		last["content"] = []any{part}
	}
	if strings.TrimSpace(question) == "" || utf8.RuneCountInString(question) > maxQuestionRunes {
		return nil, "", "", false
	}
	if core, ok = questionCore(question); !ok {
		return nil, "", "", false
	}
	contextBody = maps.Clone(req.body)
	contextBody["messages"] = append(slices.Clone(msgs[:len(msgs)-1]), any(last))
	if wordingTask(contextBody["system"]) || wordingTask(contextBody["messages"]) {
		return nil, "", "", false
	}
	return contextBody, question, core, true
}

// ---------- what two questions must have in common ----------

var (
	// Questions that are, or may be, about their own wording: in "请问怎么翻译"
	// or "what does please mean" the polite words are the subject. These are
	// only ever matched exactly.
	wordingMarks = []string{"\"", "“", "”", "„", "«", "»", "‘", "’", "「", "」", "『", "』", "《", "》", "`", ":", "：", "\n", "\r",
		"译", "譯", "词", "詞", "字", "句", "语", "語", "说", "說", "读", "讀", "念", "写", "寫", "意思", "英文", "中文", "标点", "標點", "润色", "潤色"}
	wordingWords = wordSet(`translate translated translation say says said saying mean means meaning spell spelled spelling word words
		phrase sentence grammar pronounce punctuation text write rewrite rephrase paraphrase proofread call called capitalize`)
	// Instructions that make the user's message the material.
	wordingTaskRe = regexp.MustCompile(`(?i)译|譯|润色|潤色|改写|改寫|纠错|糾錯|校对|校對|语法|語法|标点|標點|字数|字數|错别字|錯別字|` +
		`translat|rewrit|rephras|paraphras|proofread|grammar|punctuation|spelling|wording`)

	sameHow     = strings.NewReplacer("如何", "怎么", "怎样", "怎么")
	thanks      = []string{"谢谢", "多谢", "thanks", "Thanks", "thank you", "Thank you"}
	politeOpens = []string{"please ", "can you please ", "could you please "}
	// How an English question starts: an auxiliary, or a question word and one.
	asksRe = regexp.MustCompile(`^((how|what|when|where|why|who|which) )?(is|are|does|did|do|can|could|should) |^how to `)
	// 怎么 and the like ask, unless they follow one of these: 我知道怎么退款.
	tellRe = regexp.MustCompile(`知道|明白|了解|清楚|记得|記得|懂|会|會|告诉|告訴`)
)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// wordingTask reports whether the instructions or the conversation in v (the
// strings anywhere in it) are about the wording of texts.
func wordingTask(v any) bool {
	switch v := v.(type) {
	case string:
		return wordingTaskRe.MatchString(v)
	case []any:
		return slices.ContainsFunc(v, wordingTask)
	case map[string]any:
		for _, x := range v {
			if wordingTask(x) {
				return true
			}
		}
	}
	return false
}

// asks reports whether s is a question without its question mark. If it is
// not, the mark matters: "可以退款" and "可以退款？" are different messages.
func asks(s string) bool {
	if asksRe.MatchString(s) || strings.HasSuffix(s, "吗") {
		return true
	}
	return (strings.Contains(s, "怎么") || strings.Contains(s, "为什么") || strings.HasSuffix(s, "是什么")) && !tellRe.MatchString(s)
}

// questionCore reduces a question to what must be identical, character for
// character and in the same order, for an answer to be shared. It is an
// allow-list: only the differences removed here are tolerated, so a word
// nobody thought of counts as a difference, not as a synonym. Removed are
//
//   - full-width letters, digits and punctuation, repeated spaces, and spaces
//     between Chinese and a Latin letter or digit;
//   - the capital at the start of an English question or of "please";
//   - a final full stop, and a final question mark if the wording asks anyway;
//   - 请问 / "please" at the start, and 谢谢 / "thanks" after a question mark;
//   - the choice between 怎么, 如何 and 怎样, and between "how can I" and
//     "how to" at the start.
//
// Differences that look harmless and are not: "how do I look" is not "how to
// look", "怎么回复他，谢谢" may ask how to say thanks, "3。5" is not "3.5".
//
// ok is false for questions that can only be matched exactly.
func questionCore(s string) (core string, ok bool) {
	in := []rune(strings.TrimSpace(s))
	for i, r := range in { // letters and digits first: punctuation looks at its neighbours
		if narrow := r - 0xFEE0; r >= 0xFF01 && r <= 0xFF5E && (unicode.IsLetter(narrow) || unicode.IsDigit(narrow)) {
			in[i] = narrow
		}
	}
	between := func(i int, is func(rune) bool) bool { return i > 0 && i < len(in)-1 && is(in[i-1]) && is(in[i+1]) }
	for i, r := range in {
		switch {
		case r >= 0xFF01 && r <= 0xFF5E && !between(i, unicode.IsDigit):
			in[i] = r - 0xFEE0
		case r == '\t' || r == '\u3000' || r == '\u00a0':
			in[i] = ' '
		}
		if r := in[i]; r == '\'' || r == '’' {
			if !between(i, unicode.IsLetter) {
				return "", false // a quotation mark, not an apostrophe
			}
			in[i] = '\''
		}
	}
	s = string(in)
	for _, m := range wordingMarks {
		if strings.Contains(s, m) {
			return "", false
		}
	}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if wordingWords[w] {
			return "", false
		}
	}

	s = joinSpaces(s)
	// "How is" and "how is" are the same; "WHO is" and "who is", "Apple" and "apple" are not.
	if first, rest, _ := strings.Cut(s, " "); len(first) > 1 && first[1:] == strings.ToLower(first[1:]) {
		if lower := strings.ToLower(first) + " " + rest; asksRe.MatchString(lower) || strings.HasPrefix(lower, "please ") {
			s = lower
		}
	}
	if rest, found := strings.CutPrefix(s, "请问"); found {
		s = strings.TrimLeft(rest, ", ")
	}
	for _, p := range politeOpens {
		if rest, found := strings.CutPrefix(s, p); found {
			s = rest
			break
		}
	}
	for _, t := range thanks {
		rest, found := strings.CutSuffix(strings.TrimRight(s, ".。! "), t)
		if rest = strings.TrimRight(rest, " "); found && strings.HasSuffix(rest, "?") {
			s = rest
			break
		}
	}
	s = sameHow.Replace(s)
	if rest, found := strings.CutPrefix(s, "how can I "); found {
		s = "how to " + rest
	}
	if rest, found := strings.CutSuffix(s, "?"); found {
		if asks(rest) {
			s = rest
		}
	} else if rest, found := strings.CutSuffix(s, "。"); found {
		s = rest
	} else {
		s = strings.TrimSuffix(s, ".")
	}
	return s, s != ""
}

// joinSpaces collapses runs of spaces and drops those between a Chinese
// character and a Latin letter or digit, which are a matter of style.
func joinSpaces(s string) string {
	in := []rune(strings.Join(strings.Fields(s), " "))
	han := func(r rune) bool { return unicode.Is(unicode.Han, r) }
	latin := func(r rune) bool { return r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) }
	out := make([]rune, 0, len(in))
	for i, r := range in {
		if r == ' ' && (han(in[i-1]) && latin(in[i+1]) || latin(in[i-1]) && han(in[i+1])) {
			continue
		}
		out = append(out, r)
	}
	return string(out)
}
