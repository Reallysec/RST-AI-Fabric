// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package edition is what the product asks about its license. Only enterprise
// features depend on it: without a valid license the product works like the
// community edition. The community
// edition has none and answers with Community; the enterprise edition
// (ee/license) answers from the installed license.
package edition

import "context"

// Status is what the console shows (docs/api.md LicenseStatus).
type Status struct {
	State             string   `json:"state"`
	Mode              *string  `json:"mode"`
	LicenseID         *string  `json:"license_id"`
	LicenseType       *string  `json:"license_type"`
	Email             *string  `json:"email"`
	ExpiresAt         *string  `json:"expires_at"`
	DaysRemaining     *int     `json:"days_remaining"`
	MaxInferenceNodes *int     `json:"max_inference_nodes"` // nil = no limit
	Features          []string `json:"features"`
	LastContactAt     *string  `json:"last_contact_at"`
	Message           *string  `json:"message"`
	Fingerprint       string   `json:"fingerprint"`
}

// StateCommunity is the state of the community edition, which needs no license.
const StateCommunity = "community"

// Allowed reports whether enterprise features may be used under this status.
func (s Status) Allowed() bool {
	return s.State == StateCommunity || s.State == "active" || s.State == "grace"
}

// Lapsed reports whether a license was installed and no longer works, as
// opposed to an installation that never had one.
func (s Status) Lapsed() bool {
	return s.State == "expired" || s.State == "revoked" || s.State == "invalid"
}

// License is the license of this installation.
type License interface {
	Allowed() bool
	Status() Status
	// HostStatus is the status another host sharing the database would start
	// with (active/standby: whether enterprise features survive a switch-over to it).
	HostStatus(ctx context.Context, fingerprint string) (Status, error)
}

// Community is the License of the community edition: everything it contains is
// allowed, without limits.
type Community struct{}

func (Community) Allowed() bool { return true }

func (Community) Status() Status { return Status{State: StateCommunity, Features: []string{}} }

func (c Community) HostStatus(context.Context, string) (Status, error) { return c.Status(), nil }
