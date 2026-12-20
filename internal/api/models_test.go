// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"slices"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestModelInputRouting(t *testing.T) {
	base := func() *store.Model {
		return &store.Model{Name: "a", Aliases: []string{"alias-a"}, FallbackModels: []string{},
			Upstreams: []store.Upstream{{ID: "u", URL: "http://h:8000/v1", UpstreamModel: "a", Weight: 1, Enabled: true}}}
	}
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }

	// The legacy single fallback maps to a one-element chain; "" clears it.
	m := base()
	if msg := (&modelInput{FallbackModel: str(" b ")}).apply(m); msg != "" || !slices.Equal(m.FallbackModels, []string{"b"}) {
		t.Fatalf("legacy: %q %v", msg, m.FallbackModels)
	}
	if msg := (&modelInput{FallbackModel: str("")}).apply(m); msg != "" || len(m.FallbackModels) != 0 {
		t.Fatalf("legacy clear: %q %v", msg, m.FallbackModels)
	}
	// The list wins over the legacy field, trimmed and de-duplicated in order.
	m = base()
	in := &modelInput{FallbackModels: []string{"c", " b", "", "c"}, FallbackModel: str("x"), ContextWindow: num(32768), LongContextModel: str("big")}
	if msg := in.apply(m); msg != "" || !slices.Equal(m.FallbackModels, []string{"c", "b"}) || m.ContextWindow != 32768 || m.LongContextModel != "big" {
		t.Fatalf("list: %q %+v", msg, m)
	}

	for name, in := range map[string]*modelInput{
		"self":         {FallbackModels: []string{"b", "a"}},
		"self alias":   {FallbackModels: []string{"alias-a"}},
		"too many":     {FallbackModels: []string{"b", "c", "d", "e", "f", "g"}},
		"negative ctx": {ContextWindow: num(-1)},
		"long self":    {LongContextModel: str("alias-a")},
	} {
		if msg := in.apply(base()); msg == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestModelInputRequestOptions(t *testing.T) {
	m := &store.Model{Name: "a", Aliases: []string{}, FallbackModels: []string{},
		Upstreams: []store.Upstream{{ID: "u", URL: "http://h:8000/v1", UpstreamModel: "a", Weight: 1, Enabled: true}}}
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	yes := true

	in := &modelInput{Thinking: str(" off "), MaxTokensCap: num(2048), BlockImage: &yes}
	if msg := in.apply(m); msg != "" || m.Thinking != "off" || m.MaxTokensCap != 2048 || !m.BlockImage || m.BlockAudio {
		t.Fatalf("options: %q %+v", msg, m)
	}
	// Omitted fields keep their values; "" goes back to following the request.
	if msg := (&modelInput{Thinking: str("")}).apply(m); msg != "" || m.Thinking != "" || m.MaxTokensCap != 2048 || !m.BlockImage {
		t.Fatalf("partial update: %q %+v", msg, m)
	}
	price, negative := 0.2, -0.2
	if msg := (&modelInput{RequestPrice: &price}).apply(m); msg != "" || m.RequestPrice != 0.2 {
		t.Fatalf("request price: %q %+v", msg, m)
	}
	for name, in := range map[string]*modelInput{
		"price":        {RequestPrice: &negative},
		"thinking":     {Thinking: str("auto")},
		"negative cap": {MaxTokensCap: num(-1)},
	} {
		if msg := in.apply(m); msg == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMaxModelLen(t *testing.T) {
	body := []byte(`{"object":"list","data":[{"id":"other","max_model_len":4096},{"id":"qwen","max_model_len":32768}]}`)
	if got := maxModelLen(body, "qwen"); got != 32768 {
		t.Fatalf("got %d", got)
	}
	if maxModelLen(body, "none") != 0 || maxModelLen([]byte(`not json`), "qwen") != 0 {
		t.Fatal("missing model must give 0")
	}
}
