// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Checker error codes (Status.ErrorCode); the console localizes them.
const (
	ErrCodeNoKeys       = "no_keys"
	ErrCodeSignature    = "signature_invalid"
	ErrCodeManifest     = "manifest_invalid"
	ErrCodeFetch        = "fetch_failed"
	ErrCodeDevBuild     = "dev_build"
	ErrCodeBadUpdateURL = "bad_url"
)

// DefaultUpdateURL is this product's directory in the vendor's public
// release bucket (releases/<repository name>/).
const DefaultUpdateURL = "https://updates.reallysec.com/releases/rst-ai-fabric/latest.json"

// LegacyUpdateURL is the default of 1.2.0, which predates per-product
// directories. Releases keep publishing a manifest there (pointing into the
// product directory) for gateways that still use it, and the host updater
// moves .env files that hold it to DefaultUpdateURL during an upgrade.
const LegacyUpdateURL = "https://updates.reallysec.com/releases/latest.json"

// Status is the result of the latest update check.
type Status struct {
	Enabled         bool       `json:"enabled"`
	Current         string     `json:"current"`
	Latest          string     `json:"latest,omitempty"`
	UpdateAvailable bool       `json:"update_available"`
	PublishedAt     *time.Time `json:"published_at,omitempty"`
	DownloadURL     string     `json:"download_url,omitempty"`
	MinUpgradeFrom  string     `json:"min_upgrade_from,omitempty"`
	DirectUpgrade   bool       `json:"direct_upgrade"`
	CheckedAt       *time.Time `json:"checked_at,omitempty"`
	Error           string     `json:"error,omitempty"`
	ErrorCode       string     `json:"error_code,omitempty"`
	// Manifest is the last verified manifest (nil until one verified).
	Manifest *Manifest `json:"-"`
}

// Checker periodically fetches and verifies the release manifest. It never
// acts on an unverified manifest: failures are only recorded in Status.
type Checker struct {
	URL      string // manifest URL; "" disables every outbound request
	Current  string // running version
	OS, Arch string // platform whose server package is offered for download
	Client   *http.Client
	Verifier *Verifier
	// AllowDev checks even when Current is not a release ("dev").
	AllowDev bool
	// MinForceInterval rate-limits ForceCheck (default 30s).
	MinForceInterval time.Duration
	Now              func() time.Time

	checkMu   sync.Mutex // serializes checks
	mu        sync.Mutex // guards the fields below
	status    Status
	lastCheck time.Time
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Enabled reports whether online checks are configured.
func (c *Checker) Enabled() bool { return c != nil && c.URL != "" }

// Status returns the latest result without any network access.
func (c *Checker) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.status
	st.Enabled, st.Current = c.Enabled(), c.Current
	return st
}

// Check fetches the manifest now (unless disabled or a dev build).
func (c *Checker) Check(ctx context.Context) Status {
	c.checkMu.Lock()
	defer c.checkMu.Unlock()
	if !c.Enabled() {
		return c.Status()
	}
	now := c.now()
	c.mu.Lock()
	c.lastCheck = now
	c.mu.Unlock()
	if !IsRelease(c.Current) && !c.AllowDev {
		c.fail(now, ErrCodeDevBuild, "development build: update checks are skipped")
		return c.Status()
	}
	base, err := url.Parse(c.URL)
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
		c.fail(now, ErrCodeBadUpdateURL, "RST_FABRIC_UPDATE_URL must be an http(s) URL")
		return c.Status()
	}
	v := c.Verifier
	if v == nil {
		v = DefaultVerifier()
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	m, err := FetchManifest(ctx, c.Client, v, c.URL, UserAgent("server", c.Current))
	if err != nil {
		code := ErrCodeFetch
		switch {
		case errors.Is(err, ErrNoKeys):
			code = ErrCodeNoKeys
		case errors.Is(err, ErrBadSignature):
			code = ErrCodeSignature
		case errors.Is(err, ErrInvalidManifest):
			code = ErrCodeManifest
		}
		slog.Warn("update check failed", "url", redact(c.URL), "code", code, "err", err)
		c.fail(now, code, err.Error())
		return c.Status()
	}
	st := Status{
		Latest:          m.Version,
		UpdateAvailable: Newer(m.Version, c.Current),
		MinUpgradeFrom:  m.MinUpgradeFrom,
		DirectUpgrade:   m.DirectUpgrade(c.Current),
		CheckedAt:       &now,
		Manifest:        m,
	}
	if !m.PublishedAt.IsZero() {
		p := m.PublishedAt
		st.PublishedAt = &p
	}
	if a := m.Find(KindServer, c.OS, c.Arch); a != nil {
		st.DownloadURL, _ = ResolveURL(base, a.URL)
	}
	if st.UpdateAvailable {
		slog.Info("update available", "current", c.Current, "latest", m.Version)
	}
	c.mu.Lock()
	c.status = st
	c.mu.Unlock()
	return c.Status()
}

// fail records an error but keeps the last verified release information.
func (c *Checker) fail(now time.Time, code, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.CheckedAt = &now
	c.status.Error, c.status.ErrorCode = msg, code
}

// ForceCheck runs Check unless the previous check started less than
// MinForceInterval ago; ok is false when rate-limited.
func (c *Checker) ForceCheck(ctx context.Context) (st Status, ok bool) {
	min := c.MinForceInterval
	if min == 0 {
		min = 30 * time.Second
	}
	c.mu.Lock()
	last := c.lastCheck
	c.mu.Unlock()
	if !last.IsZero() && c.now().Sub(last) < min {
		return c.Status(), false
	}
	return c.Check(ctx), true
}

// Run checks after delay and then every interval until ctx ends. It returns
// immediately when checks are disabled.
func (c *Checker) Run(ctx context.Context, delay, interval time.Duration) {
	if !c.Enabled() {
		return
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		c.Check(ctx)
		t.Reset(interval)
	}
}
