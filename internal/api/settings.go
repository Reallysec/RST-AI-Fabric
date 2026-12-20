// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"log/slog"

	"github.com/reallysec/rst-ai-fabric/internal/alerts"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const (
	settingSystem = "system"
)

// SMTPConfig is the outgoing mail configuration.
type SMTPConfig = alerts.SMTP

type Settings struct {
	RequireMFAForAdmins bool       `json:"require_mfa_for_admins"`
	SMTP                SMTPConfig `json:"smtp"`
	// LogRetentionDays overrides RST_FABRIC_LOG_RETENTION_DAYS when set
	// from the console; nil keeps the environment value. 0 = keep forever.
	LogRetentionDays *int `json:"log_retention_days,omitempty"`
	// Cost is the local operating cost used by the value report.
	Cost CostAccounting `json:"cost"`
	// DisableKeyReveal: API keys are shown once only; new keys keep no
	// encrypted copy and turning it on clears the stored copies.
	DisableKeyReveal bool `json:"disable_key_reveal"`
}

// CostAccounting: the fixed monthly cost of running the platform locally
// (hardware depreciation, hosting, maintenance), prorated per day.
type CostAccounting struct {
	MonthlyFixedCost float64 `json:"monthly_fixed_cost"`
}

const maxRetentionDays = 3650

// RetentionDays is the effective request-log retention in days.
func (s *Server) RetentionDays() int {
	if d := s.SystemSettings().LogRetentionDays; d != nil {
		return *d
	}
	return s.System.LogRetentionDays
}

type Branding struct {
	ProductName string `json:"product_name"`
	LogoDataURL string `json:"logo_data_url"`
	// LogoInverseDataURL is the logo for dark backgrounds (brand-colored
	// sidebar, dark theme); "" falls back to LogoDataURL.
	LogoInverseDataURL string `json:"logo_inverse_data_url"`
	PrimaryColor       string `json:"primary_color"`
	// AccentColor marks the active navigation item; "" = none.
	AccentColor string `json:"accent_color"`
	// SidebarStyle is "" (light) or "brand" (filled with the primary color).
	SidebarStyle string `json:"sidebar_style"`
	// LoginLogoDataURL / LoginLogoInverseDataURL (dark theme) replace the logo
	// at the top of the login page, e.g. a wide logo with the company name;
	// "" falls back to the logos above.
	LoginLogoDataURL        string `json:"login_logo_data_url"`
	LoginLogoInverseDataURL string `json:"login_logo_inverse_data_url"`
}

// DefaultBranding is the branding of the community edition.
func DefaultBranding() Branding { return Branding{ProductName: "RST AI Fabric"} }

// settingsCache keeps hot settings in memory; writes go through the API.
type settingsCache struct {
	mu     sync.RWMutex
	system Settings
}

// LoadSettings reads settings into memory; call once at startup.
func (s *Server) LoadSettings(ctx context.Context) error {
	sys := Settings{SMTP: SMTPConfig{Port: 465, TLS: true}}
	if err := s.Store.GetSetting(ctx, settingSystem, &sys); err != nil {
		return err
	}
	s.settings.mu.Lock()
	s.settings.system = sys
	s.settings.mu.Unlock()
	return nil
}

// SystemSettings returns the current system settings (used by the alert engine).
func (s *Server) SystemSettings() Settings {
	s.settings.mu.RLock()
	defer s.settings.mu.RUnlock()
	return s.settings.system
}

func (s *Server) currentBranding() Branding {
	if s.Branding == nil {
		return DefaultBranding()
	}
	return s.Branding()
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	st := s.SystemSettings()
	if st.SMTP.Password != "" {
		st.SMTP.Password = maskedSecret
	}
	days := s.RetentionDays()
	writeJSON(w, http.StatusOK, map[string]any{"require_mfa_for_admins": st.RequireMFAForAdmins, "smtp": st.SMTP,
		"log_retention_days": days, "log_retention_from_env": st.LogRetentionDays == nil, "cost": st.Cost,
		"key_reveal": map[string]any{"enabled": !st.DisableKeyReveal, "available": s.Secrets != nil}})
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RequireMFAForAdmins *bool           `json:"require_mfa_for_admins"`
		SMTP                *SMTPConfig     `json:"smtp"`
		LogRetentionDays    *int            `json:"log_retention_days"`
		Cost                *CostAccounting `json:"cost"`
		KeyReveal           *bool           `json:"key_reveal_enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	st := s.SystemSettings()
	detail := map[string]any{}
	if in.RequireMFAForAdmins != nil {
		st.RequireMFAForAdmins = *in.RequireMFAForAdmins
		detail["require_mfa_for_admins"] = st.RequireMFAForAdmins
	}
	if in.SMTP != nil {
		pw, oldHost, oldPort := st.SMTP.Password, st.SMTP.Host, st.SMTP.Port
		st.SMTP = *in.SMTP
		st.SMTP.Host = strings.TrimSpace(st.SMTP.Host)
		if st.SMTP.Password == maskedSecret {
			if !keepSecretFor(pw, net.JoinHostPort(oldHost, strconv.Itoa(oldPort)), net.JoinHostPort(st.SMTP.Host, strconv.Itoa(st.SMTP.Port))) {
				writeError(w, http.StatusBadRequest, "secret_required", "SMTP 服务器已更改，请重新输入密码")
				return
			}
			st.SMTP.Password = pw
		}
		if st.SMTP.Host != "" && (st.SMTP.Port <= 0 || st.SMTP.Port > 65535 || !strings.Contains(st.SMTP.From, "@")) {
			writeError(w, http.StatusBadRequest, "invalid", "SMTP 端口或发件人地址不正确")
			return
		}
		detail["smtp_host"] = st.SMTP.Host
	}
	if in.LogRetentionDays != nil {
		if *in.LogRetentionDays < 0 || *in.LogRetentionDays > maxRetentionDays {
			writeError(w, http.StatusBadRequest, "invalid", "日志保留天数需在 0–3650 之间（0 表示永久保留）")
			return
		}
		v := *in.LogRetentionDays
		st.LogRetentionDays = &v
		detail["log_retention_days"] = v
	}
	if in.Cost != nil {
		c := *in.Cost
		if c.MonthlyFixedCost < 0 || c.MonthlyFixedCost > 1e9 {
			writeError(w, http.StatusBadRequest, "invalid", "每月固定成本超出范围")
			return
		}
		st.Cost = c
		detail["cost"] = c
	}
	turnedOff := false
	if in.KeyReveal != nil {
		turnedOff = !*in.KeyReveal && !st.DisableKeyReveal
		st.DisableKeyReveal = !*in.KeyReveal
		detail["key_reveal_enabled"] = *in.KeyReveal
	}
	if turnedOff {
		// Clear the copies before the setting is saved: a failure leaves
		// viewing on rather than "off" with secrets still stored.
		n, err := s.Store.ClearKeySecrets(r.Context())
		if err != nil {
			internalError(w, err)
			return
		}
		detail["key_secrets_cleared"] = n
	}
	if err := s.Store.PutSetting(r.Context(), settingSystem, st); err != nil {
		internalError(w, err)
		return
	}
	s.settings.mu.Lock()
	s.settings.system = st
	s.settings.mu.Unlock()
	if turnedOff { // keys created while the setting was being saved
		if _, err := s.Store.ClearKeySecrets(r.Context()); err != nil {
			slog.Error("clear key secrets", "err", err)
		}
	}
	if in.LogRetentionDays != nil && s.RetentionChanged != nil {
		s.RetentionChanged()
	}
	s.audit(r, "settings.update", "settings", settingSystem, detail)
	s.getSettings(w, r)
}

func (s *Server) getBranding(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.currentBranding())
}
