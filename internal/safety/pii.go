// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package safety

import (
	"regexp"
	"strings"
	"time"
)

// PII detection for mainland-China identifiers that commonly leak into prompts:
// mobile numbers, resident ID numbers and bank card numbers, plus (opt-in)
// email addresses. Detection is context-free, so the rules lean towards
// precision: every candidate must be a whole digit run (never a slice of a
// longer number) and pass a structural check (prefix, date, checksum).
//
// Tokenising. Text is split into numeric clusters: digit groups (an optional
// leading "+" on the first group, an optional trailing X on a group) joined by
// a single space or dash. A candidate always starts and ends on a group
// boundary. A cluster glued to an ASCII letter, digit or "_" (or a decimal
// point followed by a digit) on either side cannot contribute its edge group:
// "abc13812345678", "v2.13812345678", hex hashes and decimals are skipped.
// CJK text around a number is not a word character, so "电话13812345678" counts.
//
// Grouping. A dash-joined neighbour group means the candidate is part of a
// longer identifier ("4532015112830366-01"), so it is rejected. A multi-group
// candidate (e.g. "4532 0151 1283 0366") is also rejected when another digit
// group follows or precedes it with the same separator ("... 0366 1234" is a
// 20-digit grouped number, not a card).
//
// Mobile (phone): 1[3-9] + 9 digits; ungrouped, or 3-4-4 with one consistent
// separator; optionally prefixed by "86" / "+86" (attached or separated).
//
// Resident ID (id_card): 18 chars = 6-digit region + YYYYMMDD + 3-digit
// sequence + MOD 11-2 check char (0-9 or X/x). The first two digits must be a
// real province code, the date must exist and lie between 1900 and today, and
// the checksum must match. Ungrouped or 6-8-4. Legacy 15-digit numbers
// (region + YYMMDD in the 1900s + sequence, no checksum) are accepted only
// ungrouped.
//
// Bank card (bank_card): 16-19 digits, Luhn-valid, ungrouped or in groups of 4
// (last group 1-4 digits). The issuer prefix must be a card network range
// (4 Visa, 51-55 / 2221-2720 Mastercard, 62 UnionPay, 60/65 Discover, 3[05689]
// JCB/Diners, 5x/6x Maestro, 9 legacy domestic debit). This alone rules out
// most machine numbers: 13-digit ms timestamps (wrong length), 16/19-digit
// micro/nanosecond timestamps and snowflake IDs (start with 1), date-prefixed
// order IDs (start with 20), phone numbers (11 digits). Runs of one repeated
// digit are rejected. An 18-digit run that is a valid ID number is reported as
// id_card, not bank_card. What remains is Luhn's 1-in-10 chance for an
// arbitrary 16-19 digit number with a card-like prefix; that is the residual
// false-positive rate for opaque order numbers.
//
// Email (email): local@domain.tld with a dotted domain and an alphabetic TLD;
// "git@host" (SSH remotes) is ignored.

// PIIKind names a detector.
type PIIKind string

const (
	PIIPhone    PIIKind = "phone"
	PIIIDCard   PIIKind = "id_card"
	PIIBankCard PIIKind = "bank_card"
	PIIEmail    PIIKind = "email"
)

// PIIKinds lists every detector in display order.
var PIIKinds = []PIIKind{PIIPhone, PIIIDCard, PIIBankCard, PIIEmail}

// Valid reports whether k names a detector.
func (k PIIKind) Valid() bool {
	switch k {
	case PIIPhone, PIIIDCard, PIIBankCard, PIIEmail:
		return true
	}
	return false
}

// Placeholder is the typed token that replaces a value in placeholder style.
func (k PIIKind) Placeholder() string {
	switch k {
	case PIIPhone:
		return "[手机号]"
	case PIIIDCard:
		return "[身份证号]"
	case PIIBankCard:
		return "[银行卡号]"
	case PIIEmail:
		return "[邮箱]"
	}
	return "[个人信息]"
}

// MaskStyle selects how a detected value is rewritten.
type MaskStyle string

const (
	// MaskPlaceholder replaces the whole value with a typed token such as [手机号].
	MaskPlaceholder MaskStyle = "placeholder"
	// MaskPartial keeps a few leading/trailing characters: 138****5678.
	MaskPartial MaskStyle = "partial"
)

// PIIMatch is one detected value; Start/End are byte offsets (End exclusive).
type PIIMatch struct {
	Kind       PIIKind
	Start, End int
	skip       int // leading significant chars that are a country prefix (86)
}

// PIIDetector finds the configured kinds of personal information.
type PIIDetector struct {
	phone, id, bank, email bool
	now                    func() time.Time
}

// NewPIIDetector enables the given kinds; unknown names are ignored.
func NewPIIDetector(kinds []PIIKind) *PIIDetector {
	d := &PIIDetector{now: time.Now}
	for _, k := range kinds {
		switch k {
		case PIIPhone:
			d.phone = true
		case PIIIDCard:
			d.id = true
		case PIIBankCard:
			d.bank = true
		case PIIEmail:
			d.email = true
		}
	}
	return d
}

// Empty reports whether no detector is enabled.
func (d *PIIDetector) Empty() bool {
	return d == nil || !(d.phone || d.id || d.bank || d.email)
}

// Find returns the matches in text, ordered and non-overlapping.
func (d *PIIDetector) Find(text string) []PIIMatch {
	if d.Empty() || text == "" {
		return nil
	}
	var emails []PIIMatch
	if d.email && strings.IndexByte(text, '@') >= 0 {
		emails = findEmails(text)
	}
	var nums []PIIMatch
	if d.phone || d.id || d.bank {
		nums = d.findNumbers(text)
	}
	if len(emails) == 0 {
		return nums
	}
	// Merge; an email wins over a number inside it ("13812345678@qq.com").
	out := make([]PIIMatch, 0, len(emails)+len(nums))
	i := 0
	for _, e := range emails {
		for i < len(nums) && nums[i].End <= e.Start {
			out = append(out, nums[i])
			i++
		}
		for i < len(nums) && nums[i].Start < e.End {
			i++
		}
		out = append(out, e)
	}
	return append(out, nums[i:]...)
}

// Mask rewrites every match and returns the new text with a count per kind
// (nil when nothing matched).
func (d *PIIDetector) Mask(text string, style MaskStyle) (string, map[PIIKind]int) {
	ms := d.Find(text)
	if len(ms) == 0 {
		return text, nil
	}
	return ApplyPII(text, ms, style), CountPII(ms)
}

// CountPII tallies matches by kind.
func CountPII(ms []PIIMatch) map[PIIKind]int {
	if len(ms) == 0 {
		return nil
	}
	n := map[PIIKind]int{}
	for _, m := range ms {
		n[m.Kind]++
	}
	return n
}

// ApplyPII rewrites the given (ordered, non-overlapping) matches of text.
func ApplyPII(text string, ms []PIIMatch, style MaskStyle) string {
	var b strings.Builder
	b.Grow(len(text))
	last := 0
	for _, m := range ms {
		b.WriteString(text[last:m.Start])
		if style == MaskPartial {
			b.WriteString(partial(text[m.Start:m.End], m))
		} else {
			b.WriteString(m.Kind.Placeholder())
		}
		last = m.End
	}
	b.WriteString(text[last:])
	return b.String()
}

// partial keeps the head and tail of the significant characters (digits, or
// the email's first character and domain); separators and the +86 prefix stay.
func partial(s string, m PIIMatch) string {
	if m.Kind == PIIEmail {
		at := strings.LastIndexByte(s, '@')
		return s[:1] + "***" + s[at:]
	}
	head, tail := 3, 4
	if m.Kind == PIIBankCard {
		head = 4
	}
	total := 0
	for i := 0; i < len(s); i++ {
		if isSignificant(s[i]) {
			total++
		}
	}
	b := []byte(s)
	n := 0
	for i := range b {
		if !isSignificant(b[i]) {
			continue
		}
		if n >= m.skip+head && n < total-tail {
			b[i] = '*'
		}
		n++
	}
	return string(b)
}

func isSignificant(c byte) bool { return isDigit(c) || c == 'X' || c == 'x' }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isWord(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// attachedBefore reports whether position i continues a word or decimal on its
// left. Multi-byte UTF-8 (CJK, full-width punctuation) never attaches.
func attachedBefore(s string, i int) bool {
	if i == 0 {
		return false
	}
	c := s[i-1]
	return isWord(c) || c == '.' && i >= 2 && isDigit(s[i-2])
}

func attachedAfter(s string, j int) bool {
	if j >= len(s) {
		return false
	}
	c := s[j]
	return isWord(c) || c == '.' && j+1 < len(s) && isDigit(s[j+1])
}

type group struct {
	start, end int    // byte span in the text, including "+" and a trailing X
	digits     string // digits (and a trailing X), without "+"
	plus       bool
	join       byte // separator to the previous group; 0 for the first
}

func (g group) hasX() bool {
	c := g.digits[len(g.digits)-1]
	return c == 'X' || c == 'x'
}

func (d *PIIDetector) findNumbers(s string) []PIIMatch {
	var out []PIIMatch
	for i := 0; i < len(s); {
		c := s[i]
		if !isDigit(c) && !(c == '+' && i+1 < len(s) && isDigit(s[i+1])) {
			i++
			continue
		}
		atStart := attachedBefore(s, i)
		var gs []group
		j := i
		for {
			g := group{start: j}
			if s[j] == '+' {
				if len(gs) > 0 {
					break
				}
				g.plus = true
				j++
			}
			k := j
			for k < len(s) && isDigit(s[k]) {
				k++
			}
			// A trailing X belongs to the group (ID check char) unless a word follows.
			if k < len(s) && (s[k] == 'X' || s[k] == 'x') && !attachedAfter(s, k+1) {
				k++
			}
			g.digits, g.end = s[j:k], k
			if len(gs) > 0 {
				g.join = s[g.start-1]
			}
			gs = append(gs, g)
			j = k
			if j+1 < len(s) && (s[j] == ' ' || s[j] == '-') && isDigit(s[j+1]) && !gs[len(gs)-1].hasX() {
				j++
				continue
			}
			break
		}
		out = d.matchCluster(s, gs, atStart, attachedAfter(s, j), out)
		i = j
	}
	return out
}

func (d *PIIDetector) matchCluster(s string, gs []group, atStart, atEnd bool, out []PIIMatch) []PIIMatch {
	n := len(gs)
	for a := 0; a < n; {
		if a == 0 && atStart {
			a++
			continue
		}
		found := false
		for b := min(n, a+5); b > a; b-- {
			if b == n && atEnd {
				continue
			}
			kind, skip, sep, ok := d.classify(gs[a:b])
			if !ok {
				continue
			}
			// Neighbouring groups: a dash always continues the identifier; the
			// candidate's own separator continues a grouped number.
			if a > 0 && (gs[a].join == '-' || gs[a].join == sep) {
				continue
			}
			if b < n && (gs[b].join == '-' || gs[b].join == sep) {
				continue
			}
			out = append(out, PIIMatch{Kind: kind, Start: gs[a].start, End: gs[b-1].end, skip: skip})
			a, found = b, true
			break
		}
		if !found {
			a++
		}
	}
	return out
}

// classify checks a run of groups; sep is the separator used inside the
// candidate (0 when it is a single group).
func (d *PIIDetector) classify(gs []group) (kind PIIKind, skip int, sep byte, ok bool) {
	for i, g := range gs {
		if i > 0 && g.plus {
			return "", 0, 0, false
		}
	}
	lens := make([]int, len(gs))
	var all strings.Builder
	for i, g := range gs {
		lens[i] = len(g.digits)
		all.WriteString(g.digits)
	}
	digits := all.String()
	anyX := false
	for _, g := range gs {
		if g.hasX() {
			anyX = true
		}
	}
	// consistent reports whether groups[from:] are joined by one separator.
	consistent := func(from int) (byte, bool) {
		if from >= len(gs) {
			return 0, true
		}
		c := gs[from].join
		for _, g := range gs[from+1:] {
			if g.join != c {
				return 0, false
			}
		}
		return c, true
	}
	isPrefix := func(g group) bool { return g.digits == "86" }

	switch len(gs) {
	case 1:
		g := gs[0]
		if g.plus {
			if d.phone && !anyX && len(digits) == 13 && digits[:2] == "86" && isMobile(digits[2:]) {
				return PIIPhone, 2, 0, true
			}
			return "", 0, 0, false
		}
		if anyX {
			if d.id && len(digits) == 18 && d.isID18(digits) {
				return PIIIDCard, 0, 0, true
			}
			return "", 0, 0, false
		}
		switch len(digits) {
		case 11:
			if d.phone && isMobile(digits) {
				return PIIPhone, 0, 0, true
			}
		case 13:
			if d.phone && digits[:2] == "86" && isMobile(digits[2:]) {
				return PIIPhone, 2, 0, true
			}
		case 15:
			if d.id && d.isID15(digits) {
				return PIIIDCard, 0, 0, true
			}
		}
		if len(digits) == 18 && d.id && d.isID18(digits) {
			return PIIIDCard, 0, 0, true
		}
		if len(digits) >= 16 && len(digits) <= 19 && d.bank && isBankCard(digits) {
			return PIIBankCard, 0, 0, true
		}
	case 2:
		if d.phone && !anyX && isPrefix(gs[0]) && lens[1] == 11 && isMobile(gs[1].digits) {
			return PIIPhone, 2, gs[1].join, true
		}
	case 3:
		if gs[0].plus {
			return "", 0, 0, false
		}
		c, same := consistent(1)
		if !same {
			return "", 0, 0, false
		}
		if d.phone && !anyX && lens[0] == 3 && lens[1] == 4 && lens[2] == 4 && isMobile(digits) {
			return PIIPhone, 0, c, true
		}
		if d.id && lens[0] == 6 && lens[1] == 8 && lens[2] == 4 && !gs[0].hasX() && !gs[1].hasX() && d.isID18(digits) {
			return PIIIDCard, 0, c, true
		}
	case 4:
		if anyX {
			return "", 0, 0, false
		}
		if d.phone && isPrefix(gs[0]) {
			if c, same := consistent(2); same && lens[1] == 3 && lens[2] == 4 && lens[3] == 4 && isMobile(digits[2:]) {
				return PIIPhone, 2, c, true
			}
			return "", 0, 0, false
		}
		if c, same := consistent(1); same && !gs[0].plus && d.bank && lens[0] == 4 && lens[1] == 4 && lens[2] == 4 && lens[3] == 4 && isBankCard(digits) {
			return PIIBankCard, 0, c, true
		}
	case 5:
		if anyX || gs[0].plus {
			return "", 0, 0, false
		}
		if c, same := consistent(1); same && d.bank && lens[0] == 4 && lens[1] == 4 && lens[2] == 4 && lens[3] == 4 && lens[4] <= 3 && isBankCard(digits) {
			return PIIBankCard, 0, c, true
		}
	}
	return "", 0, 0, false
}

func isMobile(s string) bool {
	return len(s) == 11 && s[0] == '1' && s[1] >= '3' && s[1] <= '9' && allDigits(s)
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return s != ""
}

// provinces are the first two digits of GB/T 2260 region codes (plus 71/81/82
// for Taiwan/Hong Kong/Macao and 83 for residence permits).
var provinces = map[string]bool{
	"11": true, "12": true, "13": true, "14": true, "15": true,
	"21": true, "22": true, "23": true,
	"31": true, "32": true, "33": true, "34": true, "35": true, "36": true, "37": true,
	"41": true, "42": true, "43": true, "44": true, "45": true, "46": true,
	"50": true, "51": true, "52": true, "53": true, "54": true,
	"61": true, "62": true, "63": true, "64": true, "65": true,
	"71": true, "81": true, "82": true, "83": true,
}

var idWeights = [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}

const idCheck = "10X98765432"

// IDChecksum returns the MOD 11-2 check character for the first 17 digits.
func IDChecksum(first17 string) byte {
	sum := 0
	for i := 0; i < 17; i++ {
		sum += int(first17[i]-'0') * idWeights[i]
	}
	return idCheck[sum%11]
}

func (d *PIIDetector) isID18(s string) bool {
	if len(s) != 18 || !allDigits(s[:17]) || !provinces[s[:2]] {
		return false
	}
	last := s[17]
	if last == 'x' {
		last = 'X'
	}
	if !isDigit(last) && last != 'X' {
		return false
	}
	return d.validDate(s[6:14]) && IDChecksum(s) == last
}

func (d *PIIDetector) isID15(s string) bool {
	return len(s) == 15 && allDigits(s) && provinces[s[:2]] && d.validDate("19"+s[6:12])
}

// validDate checks YYYYMMDD: a real calendar day from 1900-01-01 to today.
func (d *PIIDetector) validDate(s string) bool {
	t, err := time.Parse("20060102", s)
	if err != nil || t.Year() < 1900 {
		return false
	}
	return !t.After(d.now())
}

func isBankCard(s string) bool {
	if len(s) < 16 || len(s) > 19 || !allDigits(s) || !cardPrefix(s) {
		return false
	}
	if strings.Count(s, s[:1]) == len(s) {
		return false
	}
	return luhn(s)
}

// cardPrefix accepts issuer ranges of the card networks used in China.
func cardPrefix(s string) bool {
	switch s[0] {
	case '4', '5', '6', '9':
		return true
	case '3':
		switch s[1] {
		case '0', '5', '6', '8', '9':
			return true
		}
	case '2':
		p := (int(s[0]-'0')*1000 + int(s[1]-'0')*100 + int(s[2]-'0')*10 + int(s[3]-'0'))
		return p >= 2221 && p <= 2720
	}
	return false
}

func luhn(s string) bool {
	sum := 0
	double := false
	for i := len(s) - 1; i >= 0; i-- {
		n := int(s[i] - '0')
		if double {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		double = !double
	}
	return sum%10 == 0
}

var emailRE = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9](?:[A-Za-z0-9\-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9\-]*[A-Za-z0-9])?)*\.[A-Za-z]{2,24}`)

func findEmails(s string) []PIIMatch {
	var out []PIIMatch
	for _, loc := range emailRE.FindAllStringIndex(s, -1) {
		start, end := loc[0], loc[1]
		for start < end && (s[start] == '.' || s[start] == '-' || s[start] == '+') {
			start++
		}
		at := strings.IndexByte(s[start:end], '@')
		if at <= 0 || strings.EqualFold(s[start:start+at], "git") {
			continue
		}
		if end < len(s) && isWord(s[end]) { // TLD runs into more text
			continue
		}
		out = append(out, PIIMatch{Kind: PIIEmail, Start: start, End: end})
	}
	return out
}

// Enabled reports whether kind k is detected.
func (d *PIIDetector) Enabled(k PIIKind) bool {
	if d == nil {
		return false
	}
	switch k {
	case PIIPhone:
		return d.phone
	case PIIIDCard:
		return d.id
	case PIIBankCard:
		return d.bank
	case PIIEmail:
		return d.email
	}
	return false
}
