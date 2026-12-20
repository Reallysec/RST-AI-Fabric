// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
)

// Reply screening, prompt-injection rules and the external moderation service:
// the later sections of the content-safety setting. Like "pii", a section left
// out of a PUT keeps its stored value.

// moderationTokenAAD binds the sealed bearer token to its purpose.
const moderationTokenAAD = "content_safety.moderation"

const maxModerationToken = 4096

// safetyInput is the PUT body: the setting, with the token in clear text.
type safetyInput struct {
	gateway.SafetyConfig
	Moderation *moderationInput `json:"moderation"` // shadows SafetyConfig.Moderation
}

type moderationInput struct {
	gateway.ModerationConfig
	// Token is write-only: nil keeps the stored one, "" removes it.
	Token       *string `json:"token"`
	TokenSealed string  `json:"token_sealed"` // shadows the stored field: clients cannot set it
}

// safetyView is the GET and PUT response: every section, never the token.
type safetyView struct {
	gateway.SafetyConfig
	Moderation moderationView `json:"moderation"`
}

type moderationView struct {
	gateway.ModerationConfig
	TokenSealed string `json:"token_sealed,omitempty"` // shadows the stored field, always empty
	TokenSet    bool   `json:"token_set"`
}

func viewSafety(c gateway.SafetyConfig) safetyView {
	withPIIDefaults(&c)
	if c.Output == nil {
		c.Output = &gateway.OutputConfig{Action: "mask"}
	}
	if c.Injection == nil {
		c.Injection = &gateway.InjectionConfig{Action: "log"}
	}
	m := gateway.ModerationConfig{Input: true, TimeoutMS: gateway.DefaultModerationTimeoutMS, OnError: "allow"}
	if c.Moderation != nil {
		m = *c.Moderation
	}
	return safetyView{SafetyConfig: c, Moderation: moderationView{ModerationConfig: m, TokenSet: m.TokenSealed != ""}}
}

// applySafety hands the stored setting to the gateway, with the token decrypted.
func (s *Server) applySafety(c gateway.SafetyConfig) {
	if c.Moderation != nil && c.Moderation.TokenSealed != "" {
		m := *c.Moderation
		if s.Secrets == nil {
			slog.Warn("content moderation token unavailable: no encryption key")
		} else if tok, err := s.Secrets.Open(m.TokenSealed, moderationTokenAAD); err != nil {
			slog.Warn("content moderation token unreadable; enter it again in the console", "err", err)
		} else {
			m.Token = tok
		}
		c.Moderation = &m
	}
	s.Gateway.SetSafety(c)
}

// mergeGuard validates the new sections of a PUT and fills the omitted ones
// from the stored setting. It returns the setting to store, or an error code
// and message for the client.
func (s *Server) mergeGuard(ctx context.Context, in safetyInput) (c gateway.SafetyConfig, code, msg string, err error) {
	var cur gateway.SafetyConfig
	if in.Output == nil || in.Injection == nil || in.Moderation == nil || in.Moderation.Token == nil {
		if err := s.Store.GetSetting(ctx, settingSafety, &cur); err != nil {
			return c, "", "", err
		}
	}
	c = in.SafetyConfig
	if c.Output == nil {
		c.Output = cur.Output
	} else if !oneOf(&c.Output.Action, "mask", "block") {
		return c, "invalid", "模型回复的处理方式只能是 mask 或 block", nil
	}
	if c.Injection == nil {
		c.Injection = cur.Injection
	} else if !oneOf(&c.Injection.Action, "log", "block") {
		return c, "invalid", "提示词注入的处理方式只能是 log 或 block", nil
	}
	if in.Moderation == nil {
		c.Moderation = cur.Moderation
		return c, "", "", nil
	}

	m := in.Moderation.ModerationConfig
	m.URL = strings.TrimSpace(m.URL)
	if m.URL != "" || m.Enabled {
		u, err := url.Parse(m.URL)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil {
			return c, "invalid", "审核服务地址必须是 http(s) URL，且不能包含用户名密码", nil
		}
	}
	if m.Enabled && !m.Input && !m.Output {
		return c, "invalid", "外部审核至少选择请求或回复中的一项", nil
	}
	if m.TimeoutMS == 0 {
		m.TimeoutMS = gateway.DefaultModerationTimeoutMS
	}
	if m.TimeoutMS < gateway.MinModerationTimeoutMS || m.TimeoutMS > gateway.MaxModerationTimeoutMS {
		return c, "invalid", "审核超时需在 200–10000 毫秒之间", nil
	}
	if !oneOf(&m.OnError, "allow", "block") {
		return c, "invalid", "审核服务不可用时的处理只能是 allow 或 block", nil
	}
	switch tok := in.Moderation.Token; {
	case tok == nil:
		if cur.Moderation != nil {
			if !keepSecretFor(cur.Moderation.TokenSealed, cur.Moderation.URL, m.URL) {
				return c, "secret_required", "审核服务地址已更改，请重新输入或清除令牌", nil
			}
			m.TokenSealed = cur.Moderation.TokenSealed
		}
	case strings.TrimSpace(*tok) != "":
		t := strings.TrimSpace(*tok)
		if len(t) > maxModerationToken || strings.ContainsFunc(t, func(r rune) bool { return r <= ' ' || r >= 0x7f }) {
			return c, "invalid", "审核服务令牌格式不正确", nil
		}
		if s.Secrets == nil {
			return c, "encryption_unavailable", "加密密钥不可用，无法保存审核服务令牌", nil
		}
		m.TokenSealed = s.Secrets.Seal(t, moderationTokenAAD)
	}
	c.Moderation = &m
	return c, "", "", nil
}

// keepAdvanced applies the limits of an installation without the enterprise
// features: the prompt-injection and moderation sections stay as they are
// stored and can only be turned off, so that a moderation service that fails
// closed can never lock an installation up. false = c asks for more.
func (s *Server) keepAdvanced(ctx context.Context, c *gateway.SafetyConfig) (bool, error) {
	if s.AdvancedSafety != nil && s.AdvancedSafety() {
		return true, nil
	}
	var cur gateway.SafetyConfig
	if err := s.Store.GetSetting(ctx, settingSafety, &cur); err != nil {
		return false, err
	}
	if in := c.Injection; in != nil && in.Enabled && (cur.Injection == nil || *cur.Injection != *in) {
		return false, nil
	} else if in != nil && !in.Enabled && cur.Injection != nil {
		cur.Injection.Enabled = false
	}
	if in := c.Moderation; in != nil && in.Enabled && (cur.Moderation == nil || *cur.Moderation != *in) {
		return false, nil
	} else if in != nil && !in.Enabled && cur.Moderation != nil {
		cur.Moderation.Enabled = false
	}
	c.Injection, c.Moderation = cur.Injection, cur.Moderation
	return true, nil
}

// oneOf defaults an empty value to the first choice and reports whether it is
// one of the choices.
func oneOf(v *string, choices ...string) bool {
	if *v == "" {
		*v = choices[0]
	}
	for _, c := range choices {
		if *v == c {
			return true
		}
	}
	return false
}

// guardAudit describes the new sections for the audit log, without the token
// or the address (its query may carry a key).
func guardAudit(detail map[string]any, c gateway.SafetyConfig) map[string]any {
	if o := c.Output; o != nil {
		detail["output"] = onOff(o.Enabled, o.Action)
	}
	if i := c.Injection; i != nil {
		detail["injection"] = onOff(i.Enabled, i.Action)
	}
	if m := c.Moderation; m != nil {
		host := ""
		if u, err := url.Parse(m.URL); err == nil {
			host = u.Host
		}
		detail["moderation"] = map[string]any{"enabled": m.Enabled, "host": host, "input": m.Input, "output": m.Output,
			"timeout": strconv.Itoa(m.TimeoutMS) + "ms", "on_error": m.OnError, "token_set": m.TokenSealed != ""}
	}
	return detail
}

func onOff(enabled bool, action string) map[string]any {
	return map[string]any{"enabled": enabled, "action": action}
}
