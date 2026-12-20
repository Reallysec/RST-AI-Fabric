// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package safety

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestFindAndMask(t *testing.T) {
	m := New([]string{"机密", "Secret", "he", "she", "hers", " ", "机密"})
	got := m.Find("这是公司机密，SECRET 文件，ushers")
	sort.Strings(got)
	want := []string{"Secret", "he", "hers", "she", "机密"}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Find = %v, want %v", got, want)
	}
	out, changed := m.Mask("公司机密和 secret!")
	if !changed || out != "公司***和 ***!" {
		t.Fatalf("Mask = %q %v", out, changed)
	}
	if _, changed := m.Mask("无关内容"); changed {
		t.Fatal("masked clean text")
	}
	if New(nil).Find("abc") != nil || !New([]string{""}).Empty() {
		t.Fatal("empty matcher")
	}
}

func BenchmarkFind10kWords(b *testing.B) {
	words := make([]string, 10000)
	for i := range words {
		words[i] = fmt.Sprintf("敏感词%05d", i)
	}
	m := New(words)
	text := strings.Repeat("这是一段普通的用户提示词，包含一些上下文信息。", 400) // ~10KB
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Find(text)
	}
}
