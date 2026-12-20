// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"math"
	"net/http"
	"net/url"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/alerts"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

type channelInput struct {
	Name    *string `json:"name"`
	Type    *string `json:"type"`
	Target  *string `json:"target"`
	Secret  *string `json:"secret"`
	Enabled *bool   `json:"enabled"`
}

func (in *channelInput) apply(c *store.AlertChannel) string {
	if in.Name != nil {
		c.Name = strings.TrimSpace(*in.Name)
	}
	if in.Type != nil {
		c.Type = *in.Type
	}
	if in.Target != nil {
		c.Target = strings.TrimSpace(*in.Target)
	}
	if in.Secret != nil && *in.Secret != maskedSecret {
		c.Secret = strings.TrimSpace(*in.Secret)
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	switch {
	case c.Name == "" || charsExceeds(c.Name, 100):
		return "名称不能为空且不超过 100 字符"
	case c.Type != "webhook" && c.Type != "feishu" && c.Type != "wecom" && c.Type != "dingtalk" && c.Type != "email":
		return "类型只能是 webhook、feishu、wecom、dingtalk 或 email"
	case c.Target == "":
		return "请填写目标地址"
	case c.Type == "email":
		for _, a := range strings.FieldsFunc(c.Target, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
			if !strings.Contains(a, "@") {
				return "邮箱地址格式不正确: " + a
			}
		}
	default:
		u, err := url.Parse(c.Target)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return "目标地址必须是 http(s) URL"
		}
	}
	return ""
}

func maskChannel(c *store.AlertChannel) *store.AlertChannel {
	m := *c
	if m.Secret != "" {
		m.Secret = maskedSecret
	}
	return &m
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListChannels(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	for i, c := range list {
		list[i] = maskChannel(c)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request) {
	var in channelInput
	if !decode(w, r, &in) {
		return
	}
	c := &store.AlertChannel{ID: newID("chn_"), Enabled: true}
	if msg := in.apply(c); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	if err := s.Store.CreateChannel(r.Context(), c); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "alert_channel.create", "alert_channel", c.ID, map[string]string{"name": c.Name, "type": c.Type})
	writeJSON(w, http.StatusCreated, map[string]any{"channel": maskChannel(c)})
}

func (s *Server) updateChannel(w http.ResponseWriter, r *http.Request) {
	var in channelInput
	if !decode(w, r, &in) {
		return
	}
	c, err := s.Store.GetChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	if msg := in.apply(c); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	if err := s.Store.UpdateChannel(r.Context(), c); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "alert_channel.update", "alert_channel", c.ID, map[string]any{"name": c.Name, "type": c.Type, "enabled": c.Enabled})
	writeJSON(w, http.StatusOK, map[string]any{"channel": maskChannel(c)})
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteChannel(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "alert_channel.delete", "alert_channel", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testChannel(w http.ResponseWriter, r *http.Request) {
	c, err := s.Store.GetChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	if err := s.Alerts.Test(r.Context(), c); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) getRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.Alerts.Rules(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (s *Server) putRules(w http.ResponseWriter, r *http.Request) {
	in := alerts.Rules{StandbyOffline: true} // clients from before this rule do not send it
	if !decode(w, r, &in) {
		return
	}
	if in.BudgetWarnPercent < 0 || in.BudgetWarnPercent > 99 || in.LicenseExpiringDays < 0 || in.LicenseExpiringDays > 365 || in.GPUTempCelsius < 0 || in.GPUTempCelsius > 120 || in.BalanceLowCNY < 0 || math.IsNaN(in.BalanceLowCNY) {
		writeError(w, http.StatusBadRequest, "invalid", "预警百分比需在 0–99 之间，GPU 温度阈值需在 0–120 之间，License 提醒天数需在 0–365 之间，余额预警不能为负数")
		return
	}
	if err := s.Alerts.SaveRules(r.Context(), in); err != nil {
		internalError(w, err)
		return
	}
	s.audit(r, "alert_rules.update", "settings", "alert_rules", in)
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) alertHistory(w http.ResponseWriter, r *http.Request) {
	page, size := pageParams(r)
	items, total, err := s.Store.ListAlertEvents(r.Context(), page, size)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) playground(w http.ResponseWriter, r *http.Request) {
	s.Gateway.ServePlayground(w, r)
}
