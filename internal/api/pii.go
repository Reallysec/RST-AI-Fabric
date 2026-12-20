// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"net/http"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/safety"
)

const maxPIITestText = 64 << 10

// withPIIDefaults fills the PII section for settings saved before it existed.
func withPIIDefaults(c *gateway.SafetyConfig) {
	if c.PII == nil {
		d := gateway.DefaultPIIConfig()
		c.PII = &d
	}
}

// normalizePII validates the PII section of a PUT. A body without "pii"
// (older clients) keeps the stored section. It returns a message on error.
func (s *Server) normalizePII(ctx context.Context, in *gateway.SafetyConfig) (string, error) {
	if in.PII == nil {
		var cur gateway.SafetyConfig
		if err := s.Store.GetSetting(ctx, settingSafety, &cur); err != nil {
			return "", err
		}
		in.PII = cur.PII
		return "", nil
	}
	p := in.PII
	if p.Action == "" {
		p.Action = "mask"
	}
	if p.Action != "mask" && p.Action != "block" {
		return "个人信息处理方式只能是 mask 或 block", nil
	}
	if p.MaskStyle == "" {
		p.MaskStyle = string(safety.MaskPlaceholder)
	}
	if p.MaskStyle != string(safety.MaskPlaceholder) && p.MaskStyle != string(safety.MaskPartial) {
		return "个人信息打码方式只能是 placeholder 或 partial", nil
	}
	types, msg := piiTypes(p.Types)
	if msg != "" {
		return msg, nil
	}
	p.Types = types
	return "", nil
}

// piiTypes de-duplicates kinds and returns them in display order.
func piiTypes(in []string) ([]string, string) {
	want := map[string]bool{}
	for _, t := range in {
		if !safety.PIIKind(t).Valid() {
			return nil, "未知的个人信息类型"
		}
		want[t] = true
	}
	out := []string{}
	for _, k := range safety.PIIKinds {
		if want[string(k)] {
			out = append(out, string(k))
		}
	}
	return out, ""
}

// piiAudit describes the PII section for the audit log: switches and kinds, never values.
func piiAudit(p *gateway.PIIConfig) map[string]any {
	if p == nil {
		return map[string]any{"enabled": false}
	}
	return map[string]any{"enabled": p.Enabled, "types": p.Types, "action": p.Action, "mask_style": p.MaskStyle, "mask_output": p.MaskOutput}
}

// testPII masks sample text with the gateway's detectors so admins can try
// unsaved settings. Nothing is stored or logged.
func (s *Server) testPII(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text      string   `json:"text"`
		Types     []string `json:"types"`
		MaskStyle string   `json:"mask_style"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.Text) > maxPIITestText {
		writeError(w, http.StatusBadRequest, "invalid", "测试文本不能超过 64KB")
		return
	}
	if in.Types == nil {
		in.Types = gateway.DefaultPIIConfig().Types
	}
	types, msg := piiTypes(in.Types)
	if msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	if in.MaskStyle != "" && in.MaskStyle != string(safety.MaskPlaceholder) && in.MaskStyle != string(safety.MaskPartial) {
		writeError(w, http.StatusBadRequest, "invalid", "个人信息打码方式只能是 placeholder 或 partial")
		return
	}
	masked, counts := gateway.MaskPIIText(in.Text, types, in.MaskStyle)
	writeJSON(w, http.StatusOK, map[string]any{"masked": masked, "counts": counts})
}
