// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package safety

import (
	"strings"
	"testing"
	"time"
)

// All numbers below are synthetic: IDs get their check char from IDChecksum
// and cards their check digit from luhnDigit, so no real person's data is used.

func mkID(first17 string) string { return first17 + string(IDChecksum(first17)) }

// wrongID returns first17 with a check char that is guaranteed to be invalid.
func wrongID(first17 string) string {
	c := IDChecksum(first17)
	if c == '0' {
		return first17 + "1"
	}
	return first17 + "0"
}

func luhnDigit(prefix string) string {
	for d := byte('0'); d <= '9'; d++ {
		if luhn(prefix + string(d)) {
			return string(d)
		}
	}
	panic("unreachable")
}

func mkCard(prefix string) string { return prefix + luhnDigit(prefix) }

func badCard(prefix string) string {
	d := luhnDigit(prefix)[0]
	return prefix + string('0'+(d-'0'+1)%10)
}

func group4(s, sep string) string {
	var parts []string
	for len(s) > 4 {
		parts = append(parts, s[:4])
		s = s[4:]
	}
	return strings.Join(append(parts, s), sep)
}

var (
	id18   = mkID("11010519900307123") // Beijing, 1990-03-07
	id18X  = findIDWithX()
	card16 = mkCard("622202000012345")    // UnionPay, 16 digits
	card19 = mkCard("621700001234567890") // UnionPay, 19 digits
	visa   = mkCard("411111111111111")
)

// findIDWithX builds a synthetic ID whose check char is X.
func findIDWithX() string {
	for seq := 100; seq < 1000; seq++ {
		p := "44030619851231" + itoa3(seq)
		if IDChecksum(p) == 'X' {
			return p + "X"
		}
	}
	panic("no X id")
}

func itoa3(n int) string {
	return string([]byte{byte('0' + n/100), byte('0' + n/10%10), byte('0' + n%10)})
}

func allKinds() *PIIDetector {
	d := NewPIIDetector(PIIKinds)
	d.now = func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }
	return d
}

type found struct {
	kind PIIKind
	text string
}

func detect(d *PIIDetector, s string) []found {
	var out []found
	for _, m := range d.Find(s) {
		out = append(out, found{m.Kind, s[m.Start:m.End]})
	}
	return out
}

func TestPIIDetect(t *testing.T) {
	lowerX := id18X[:17] + "x"
	cases := []struct {
		name string
		in   string
		want []found
	}{
		// Mobile numbers.
		{"phone plain", "13812345678", []found{{PIIPhone, "13812345678"}}},
		{"phone in CJK", "我的手机13812345678，谢谢", []found{{PIIPhone, "13812345678"}}},
		{"phone after colon", "电话:19912345678", []found{{PIIPhone, "19912345678"}}},
		{"phone 3-4-4 space", "call 138 1234 5678 now", []found{{PIIPhone, "138 1234 5678"}}},
		{"phone 3-4-4 dash", "138-1234-5678", []found{{PIIPhone, "138-1234-5678"}}},
		{"phone +86 attached", "+8613812345678", []found{{PIIPhone, "+8613812345678"}}},
		{"phone 86 attached", "8613812345678", []found{{PIIPhone, "8613812345678"}}},
		{"phone +86 space", "+86 13812345678", []found{{PIIPhone, "+86 13812345678"}}},
		{"phone +86 dash grouped", "+86-138-1234-5678", []found{{PIIPhone, "+86-138-1234-5678"}}},
		{"phone +86 space grouped", "+86 138 1234 5678", []found{{PIIPhone, "+86 138 1234 5678"}}},
		{"two phones", "13812345678,13987654321", []found{{PIIPhone, "13812345678"}, {PIIPhone, "13987654321"}}},
		{"two phones space", "13812345678 13987654321", []found{{PIIPhone, "13812345678"}, {PIIPhone, "13987654321"}}},
		{"phone after date", "2024-01-15 13812345678", []found{{PIIPhone, "13812345678"}}},
		{"phone bad second digit", "12812345678", nil},
		{"phone 12 digits", "138123456789", nil},
		{"phone 10 digits", "1381234567", nil},
		{"phone inside longer run", "9913812345678", nil},
		{"phone glued to letters", "abc13812345678", nil},
		{"phone glued to trailing letters", "13812345678abc", nil},
		{"phone in hex hash", "e3b0c44298fc1c149a13812345678fb", nil},
		{"phone as decimal fraction", "0.13812345678", nil},
		{"phone dash continued", "13812345678-01", nil},
		{"phone bad grouping", "1381 234 5678", nil},
		{"phone mixed separators", "138 1234-5678", nil},
		{"ms timestamp", "1717171717171", nil},
		{"seconds timestamp", "1717171717", nil},
		{"phone then email when email off", "13812345678@x", []found{{PIIPhone, "13812345678"}}},

		// Resident ID numbers.
		{"id18", "身份证号" + id18 + "。", []found{{PIIIDCard, id18}}},
		{"id18 X", id18X, []found{{PIIIDCard, id18X}}},
		{"id18 lower x", lowerX, []found{{PIIIDCard, lowerX}}},
		{"id18 grouped", id18[:6] + " " + id18[6:14] + " " + id18[14:], []found{{PIIIDCard, id18[:6] + " " + id18[6:14] + " " + id18[14:]}}},
		{"id18 bad checksum", wrongID(id18[:17]), nil},
		{"id18 bad province", mkID("99010519900307123"), nil},
		{"id18 bad date", mkID("11010519900230123"), nil},
		{"id18 future date", mkID("11010520300101123"), nil},
		{"id18 too old", mkID("11010518991231123"), nil},
		{"id18 glued", "ID" + id18, nil},
		{"id18 in longer run", "1" + id18, nil},
		{"id18 X followed by word", id18X + "Y", nil},
		{"id15", "110105900307123", []found{{PIIIDCard, "110105900307123"}}},
		{"id15 bad date", "110105901307123", nil},
		{"id15 bad province", "990105900307123", nil},

		// Bank cards.
		{"card16", "卡号" + card16 + "。", []found{{PIIBankCard, card16}}},
		{"card19", card19, []found{{PIIBankCard, card19}}},
		{"visa", visa, []found{{PIIBankCard, visa}}},
		{"card grouped space", group4(card16, " "), []found{{PIIBankCard, group4(card16, " ")}}},
		{"card grouped dash", group4(card16, "-"), []found{{PIIBankCard, group4(card16, "-")}}},
		{"card19 grouped", group4(card19, " "), []found{{PIIBankCard, group4(card19, " ")}}},
		{"card bad luhn", badCard("622202000012345"), nil},
		{"card 15 digits", mkCard("62220200001234"), nil},
		{"card 20 digits", mkCard("6222020000123456789"), nil},
		{"card grouped continues", group4(card16, " ") + " 1234", nil},
		{"card grouped preceded", "1234 " + group4(card16, " "), nil},
		{"card bad group sizes", card16[:5] + " " + card16[5:], nil},
		{"card in longer run", "7" + card16, nil},
		{"card glued", "order" + card16, nil},
		{"card decimal", "0." + card16, nil},
		{"micro timestamp", mkCard("171717171717171"), nil},
		{"nano timestamp", mkCard("171717171717171717"), nil},
		{"snowflake id", mkCard("181234567890123456"), nil},
		{"date order id", mkCard("202406011234567"), nil},
		{"repeated digit", "4444444444444444", nil},
		{"zeros", "0000000000000000", nil},
		{"mastercard 2-series", mkCard("222100000000000"), []found{{PIIBankCard, mkCard("222100000000000")}}},
		{"2-series out of range", mkCard("272100000000000"), nil},

		// Email.
		{"email", "邮箱zhang.san@example.com。", []found{{PIIEmail, "zhang.san@example.com"}}},
		{"email wins over phone", "13812345678@qq.com", []found{{PIIEmail, "13812345678@qq.com"}}},
		{"email no tld", "user@localhost", nil},
		{"git remote", "git@github.com:org/repo.git", nil},
		{"decorator", "@Override", nil},
		{"scoped package", "@types/node", nil},

		// Mixed.
		{"mixed", "张三 13812345678 " + id18 + " " + card16, []found{{PIIPhone, "13812345678"}, {PIIIDCard, id18}, {PIIBankCard, card16}}},
		{"plain numbers", "共 12345 元，订单 20240601001", nil},
		{"ip and version", "10.0.0.1 v1.2.3", nil},
	}
	d := allKinds()
	for _, c := range cases {
		got := detect(d, c.in)
		if len(got) != len(c.want) {
			t.Errorf("%s: Find(%q) = %v, want %v", c.name, c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: Find(%q) = %v, want %v", c.name, c.in, got, c.want)
				break
			}
		}
	}
}

func TestPIIKindsSelectable(t *testing.T) {
	text := "13812345678 " + id18 + " " + card16 + " a@b.cn"
	for _, k := range PIIKinds {
		d := NewPIIDetector([]PIIKind{k})
		got := detect(d, text)
		if len(got) != 1 || got[0].kind != k {
			t.Errorf("only %s: got %v", k, got)
		}
	}
	if !NewPIIDetector(nil).Empty() || NewPIIDetector([]PIIKind{"nope"}).Find(text) != nil {
		t.Error("no kinds must find nothing")
	}
	// An 18-digit run that is a valid ID is reported as an ID, never a card.
	both := ""
	for seq := 100; seq < 1000 && both == ""; seq++ {
		if s := mkID("44030619851231" + itoa3(seq)); allDigits(s) && isBankCard(s) {
			both = s
		}
	}
	if got := detect(NewPIIDetector([]PIIKind{PIIIDCard, PIIBankCard}), both); len(got) != 1 || got[0].kind != PIIIDCard {
		t.Errorf("Luhn-valid id18 %s with cards on: %v", both, got)
	}
	if got := detect(NewPIIDetector([]PIIKind{PIIBankCard}), both); len(got) != 1 || got[0].kind != PIIBankCard {
		t.Errorf("Luhn-valid id18 %s with only cards on: %v", both, got)
	}
}

func TestPIIMask(t *testing.T) {
	d := allKinds()
	cases := []struct {
		in    string
		style MaskStyle
		want  string
	}{
		{"手机13812345678。", MaskPlaceholder, "手机[手机号]。"},
		{"手机13812345678。", MaskPartial, "手机138****5678。"},
		{"+86 138 1234 5678", MaskPartial, "+86 138 **** 5678"},
		{"8613812345678", MaskPartial, "86138****5678"},
		{id18, MaskPlaceholder, "[身份证号]"},
		{id18, MaskPartial, id18[:3] + "***********" + id18[14:]},
		{card16, MaskPlaceholder, "[银行卡号]"},
		{group4(card16, " "), MaskPartial, card16[:4] + " **** **** " + card16[12:]},
		{"zhang.san@example.com", MaskPartial, "z***@example.com"},
		{"zhang.san@example.com", MaskPlaceholder, "[邮箱]"},
		{"nothing here", MaskPartial, "nothing here"},
	}
	for _, c := range cases {
		got, _ := d.Mask(c.in, c.style)
		if got != c.want {
			t.Errorf("Mask(%q, %s) = %q, want %q", c.in, c.style, got, c.want)
		}
		// Masking is idempotent: masked output contains no detectable value.
		if again, n := d.Mask(got, c.style); again != got || n != nil {
			t.Errorf("Mask not idempotent for %q: %q", got, again)
		}
	}
	_, counts := d.Mask("13812345678 13987654321 "+card16, MaskPlaceholder)
	if counts[PIIPhone] != 2 || counts[PIIBankCard] != 1 || len(counts) != 2 {
		t.Errorf("counts = %v", counts)
	}
}

func TestIDChecksumKnownVector(t *testing.T) {
	// Worked example from GB 11643-1999 Annex: 11010519491231002X.
	if c := IDChecksum("11010519491231002"); c != 'X' {
		t.Fatalf("checksum = %c, want X", c)
	}
}

func FuzzPIIMask(f *testing.F) {
	f.Add("手机13812345678 卡 " + card16)
	f.Add("+86 138 1234 5678")
	f.Fuzz(func(t *testing.T, s string) {
		d := allKinds()
		ms := d.Find(s)
		last := 0
		for _, m := range ms {
			if m.Start < last || m.End <= m.Start || m.End > len(s) {
				t.Fatalf("bad match %+v in %q", m, s)
			}
			last = m.End
		}
		_, _ = d.Mask(s, MaskPartial)
	})
}
