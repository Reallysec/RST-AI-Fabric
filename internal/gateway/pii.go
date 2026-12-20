// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync/atomic"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/safety"
)

// PIIConfig is the personal-information section of the content-safety
// setting. A stored setting without it (or with enabled=false) masks nothing.
type PIIConfig struct {
	Enabled bool     `json:"enabled"`
	Types   []string `json:"types"`  // safety.PIIKind names
	Action  string   `json:"action"` // "mask" | "block"
	// MaskStyle is "placeholder" ([手机号]) or "partial" (138****5678).
	MaskStyle string `json:"mask_style"`
	// MaskOutput also masks what chat models return to the client.
	MaskOutput bool `json:"mask_output"`
}

// DefaultPIIConfig is what the console shows before PII masking is configured:
// off, with the three identifier types preselected.
func DefaultPIIConfig() PIIConfig {
	return PIIConfig{Types: []string{string(safety.PIIPhone), string(safety.PIIIDCard), string(safety.PIIBankCard)},
		Action: "mask", MaskStyle: string(safety.MaskPlaceholder)}
}

// piiPolicy is the compiled, immutable form of PIIConfig.
type piiPolicy struct {
	det    *safety.PIIDetector
	block  bool
	style  safety.MaskStyle
	output bool
}

func compilePII(c *PIIConfig) *piiPolicy {
	if c == nil || !c.Enabled {
		return nil
	}
	det := safety.NewPIIDetector(piiKinds(c.Types))
	if det.Empty() {
		return nil
	}
	return &piiPolicy{det: det, block: c.Action == "block", style: piiStyle(c.MaskStyle), output: c.MaskOutput}
}

func piiKinds(types []string) []safety.PIIKind {
	out := make([]safety.PIIKind, 0, len(types))
	for _, t := range types {
		out = append(out, safety.PIIKind(t))
	}
	return out
}

func piiStyle(s string) safety.MaskStyle {
	if s == string(safety.MaskPartial) {
		return safety.MaskPartial
	}
	return safety.MaskPlaceholder
}

// MaskPIIText runs the gateway's detectors on text, for the console tester.
func MaskPIIText(text string, types []string, style string) (string, map[string]int) {
	out, counts := safety.NewPIIDetector(piiKinds(types)).Mask(text, piiStyle(style))
	m := map[string]int{}
	for k, n := range counts {
		m[string(k)] = n
	}
	return out, m
}

// ---------- counters ----------

// piiCounters count masked values by kind since start-up, for metrics.
var piiCounters struct {
	input, output [4]atomic.Int64 // indexed like safety.PIIKinds
	blocked       atomic.Int64
}

func kindIndex(k safety.PIIKind) int {
	for i, x := range safety.PIIKinds {
		if x == k {
			return i
		}
	}
	return -1
}

func countPII(dst *[4]atomic.Int64, counts map[safety.PIIKind]int) int {
	total := 0
	for k, n := range counts {
		if i := kindIndex(k); i >= 0 {
			dst[i].Add(int64(n))
		}
		total += n
	}
	return total
}

// PIIStats is a snapshot of the PII counters.
type PIIStats struct {
	Input   map[string]int64 // values masked in requests, by kind
	Output  map[string]int64 // values masked in model output, by kind
	Blocked int64            // requests rejected with pii_blocked
}

// PIICounters returns cumulative PII counters (Prometheus counter friendly).
func PIICounters() PIIStats {
	s := PIIStats{Input: map[string]int64{}, Output: map[string]int64{}, Blocked: piiCounters.blocked.Load()}
	for i, k := range safety.PIIKinds {
		s.Input[string(k)] = piiCounters.input[i].Load()
		s.Output[string(k)] = piiCounters.output[i].Load()
	}
	return s
}

// ---------- requests ----------

// screenPII applies the PII policy to a request body. In block mode it
// returns the kinds found (never the values); in mask mode it rewrites the
// body in place and returns the number of masked values.
func (g *Gateway) screenPII(body map[string]any) ([]string, int) {
	cs := g.safety.Load()
	if cs == nil || cs.pii == nil {
		return nil, 0
	}
	p := cs.pii
	if p.block {
		seen := map[safety.PIIKind]int{}
		visitTexts(body, func(s string) string {
			p.maskText(s, seen) // counts only; the body is left as is
			return s
		})
		if len(seen) == 0 {
			return nil, 0
		}
		piiCounters.blocked.Add(1)
		var kinds []string
		for _, k := range safety.PIIKinds {
			if seen[k] > 0 {
				kinds = append(kinds, string(k))
			}
		}
		return kinds, 0
	}
	counts := map[safety.PIIKind]int{}
	maskTexts(body, func(s string) string { return p.maskText(s, counts) })
	return nil, countPII(&piiCounters.input, counts)
}

var piiLabels = map[string]string{"phone": "mobile number", "id_card": "resident ID number", "bank_card": "bank card number", "email": "email address"}

// piiBlockMessage names the kinds found; values are never echoed.
func piiBlockMessage(kinds []string) string {
	labels := make([]string, len(kinds))
	for i, k := range kinds {
		labels[i] = piiLabels[k]
	}
	return "request contains personal information (" + strings.Join(labels, ", ") + "); remove it and retry"
}

// maskText masks one string. A string holding a JSON document (tool call
// arguments, tool results) is masked value by value, so the JSON stays valid
// even when a number such as {"phone":13812345678} is replaced.
func (p *piiPolicy) maskText(s string, counts map[safety.PIIKind]int) string {
	// Decoding also resolves escapes ("话13812345678") that would glue a
	// number to a word in the raw text.
	if t := strings.TrimSpace(s); len(t) > 1 && (t[0] == '{' || t[0] == '[') {
		found := map[safety.PIIKind]int{}
		if out, ok := p.maskJSON(t, found); ok {
			if len(found) == 0 {
				return s
			}
			for k, n := range found {
				counts[k] += n
			}
			return out
		}
	}
	ms := p.det.Find(s)
	if len(ms) == 0 {
		return s
	}
	for k, n := range safety.CountPII(ms) {
		counts[k] += n
	}
	return safety.ApplyPII(s, ms, p.style)
}

func (p *piiPolicy) maskJSON(s string, counts map[safety.PIIKind]int) (string, bool) {
	if adapter.JSONSize([]byte(s)) > maxNestedJSON {
		return "", false // masked as plain text
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || dec.More() {
		return "", false
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch tv := v.(type) {
		case string:
			return p.maskText(tv, counts)
		case json.Number:
			if ms := p.det.Find(tv.String()); len(ms) > 0 {
				for k, n := range safety.CountPII(ms) {
					counts[k] += n
				}
				return safety.ApplyPII(tv.String(), ms, p.style)
			}
		case []any:
			for i, x := range tv {
				tv[i] = walk(x)
			}
		case map[string]any:
			for k, x := range tv {
				tv[k] = walk(x)
			}
		}
		return v
	}
	out, err := marshalNoEscape(walk(v))
	if err != nil {
		return "", false
	}
	return string(out), true
}

func marshalNoEscape(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// ---------- responses ----------

// outputPII returns the policy when this request's model output is masked.
func (g *Gateway) outputPII(req *request) *piiPolicy {
	cs := g.safety.Load()
	if cs == nil || cs.pii == nil || !cs.pii.output || !req.ep.chat {
		return nil
	}
	return cs.pii
}

// piiOutput masks a non-streaming chat response body. Bodies without
// findings are returned unchanged, byte for byte.
func (g *Gateway) piiOutput(req *request, b []byte) []byte {
	p := g.outputPII(req)
	if p == nil {
		return b
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var body map[string]any
	if dec.Decode(&body) != nil || body == nil {
		return b
	}
	counts := map[safety.PIIKind]int{}
	maskTexts(body, func(s string) string { return p.maskText(s, counts) })
	if countPII(&piiCounters.output, counts) == 0 {
		return b
	}
	out, err := marshalNoEscape(body)
	if err != nil {
		return b
	}
	return out
}

// piiLog masks a captured response before it is stored, whenever PII
// detection is on, so retained conversations never hold raw values even when
// output masking towards the client is off.
func (g *Gateway) piiLog(s string) string {
	cs := g.safety.Load()
	if cs == nil || cs.pii == nil || s == "" {
		return s
	}
	// A JSON body is masked value by value: escapes such as "电话" or
	// "\n" before a number would otherwise glue it to a word and hide it.
	if t := strings.TrimSpace(s); strings.HasPrefix(t, "{") {
		counts := map[safety.PIIKind]int{}
		if out, ok := cs.pii.maskJSON(t, counts); ok {
			if len(counts) == 0 {
				return s
			}
			return out
		}
	}
	out, _ := cs.pii.det.Mask(s, cs.pii.style)
	return out
}
