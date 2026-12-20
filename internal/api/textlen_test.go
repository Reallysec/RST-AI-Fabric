// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestNameLimitsCountCharacters(t *testing.T) {
	// 40 Han characters are 120 bytes. The old len() check rejected them as
	// "超过 100 字符" while the form allows 100 characters.
	name := strings.Repeat("测", 40)
	if charsExceeds(name, 100) {
		t.Fatal("40 characters must fit a 100-character limit")
	}
	if !charsExceeds(strings.Repeat("测", 101), 100) {
		t.Fatal("101 characters must exceed a 100-character limit")
	}

	p := &store.Project{BillingMode: "none"}
	if msg := (&projectInput{Name: &name}).apply(p); msg != "" || p.Name != name {
		t.Fatalf("project name: %q %+v", msg, p)
	}
	tooLong := strings.Repeat("项", 101)
	if msg := (&projectInput{Name: &tooLong}).apply(p); msg == "" {
		t.Fatal("101-character project name accepted")
	}
	desc := strings.Repeat("说", 200) // 600 bytes, 200 characters
	if msg := (&projectInput{Name: &name, Description: &desc}).apply(p); msg != "" {
		t.Fatalf("description: %s", msg)
	}
	longDesc := strings.Repeat("说", 501)
	if msg := (&projectInput{Description: &longDesc}).apply(p); msg == "" {
		t.Fatal("501-character description accepted")
	}

	k := &store.APIKey{Status: "active", Priority: "normal", ProjectID: store.DefaultProjectID}
	if msg := (&keyInput{Name: &name}).apply(k); msg != "" || k.Name != name {
		t.Fatalf("key name: %q %+v", msg, k)
	}
	keyToo := strings.Repeat("钥", 101)
	if msg := (&keyInput{Name: &keyToo}).apply(k); msg == "" {
		t.Fatal("101-character key name accepted")
	}

	m := &store.Model{Upstreams: []store.Upstream{{
		URL: "http://10.0.0.5:8000/v1", UpstreamModel: "qwen", Weight: 1, Enabled: true,
	}}}
	modelName := strings.Repeat("模", 150) // 450 bytes, under the 200-character limit
	if msg := (&modelInput{Name: &modelName}).apply(m); msg != "" || m.Name != modelName {
		t.Fatalf("model name: %q %+v", msg, m)
	}
	modelToo := strings.Repeat("模", 201)
	if msg := (&modelInput{Name: &modelToo}).apply(m); msg == "" {
		t.Fatal("201-character model name accepted")
	}
}
