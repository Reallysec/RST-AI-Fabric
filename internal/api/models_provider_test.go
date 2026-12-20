// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestUpstreamProviderInput(t *testing.T) {
	str := func(s string) *string { return &s }
	name := str("m")

	// Default is openai; an existing row keeps its provider when the field is omitted.
	m := &store.Model{Upstreams: []store.Upstream{{ID: "ups_1", Provider: "gemini", URL: "https://g", UpstreamModel: "x", Weight: 1}}}
	in := modelInput{Name: name, Upstreams: []upstreamInput{
		{ID: "ups_1", URL: "https://generativelanguage.googleapis.com/v1beta", UpstreamModel: "gemini-2.5-flash"},
		{URL: "http://10.0.0.5:8000/v1", UpstreamModel: "qwen"},
		{URL: "https://r.openai.azure.com/openai/deployments/d", UpstreamModel: "gpt-4o", Provider: str(" azure ")},
	}}
	if msg := in.apply(m); msg != "" {
		t.Fatal(msg)
	}
	if got := []string{m.Upstreams[0].Provider, m.Upstreams[1].Provider, m.Upstreams[2].Provider}; strings.Join(got, ",") != "gemini,openai,azure" {
		t.Fatalf("providers = %v", got)
	}

	bad := modelInput{Name: name, Upstreams: []upstreamInput{{URL: "https://x", UpstreamModel: "x", Provider: str("vertex")}}}
	msg := bad.apply(&store.Model{})
	if !strings.Contains(msg, "接入类型无效") {
		t.Fatalf("invalid provider accepted: %q", msg)
	}
	if en := translate(msg); en != "Upstream #1 has an invalid provider; valid values: openai、azure、anthropic、gemini、bedrock" {
		t.Fatalf("translation = %q", en)
	}
}
