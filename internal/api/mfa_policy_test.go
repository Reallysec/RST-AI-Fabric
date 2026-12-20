// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// require_mfa_for_admins covers every admin who signs in with a password on
// the console (local and LDAP), not those whose identity provider does MFA.
func TestMFASetupRequiredBySource(t *testing.T) {
	s := &Server{}
	s.settings.system.RequireMFAForAdmins = true
	for src, want := range map[string]bool{"local": true, "ldap": true, "oidc": false, "feishu": false} {
		u := &store.User{Role: "admin", AuthSource: src}
		if got := s.mfaSetupRequired(u); got != want {
			t.Errorf("%s admin: setup required = %v, want %v", src, got, want)
		}
	}
	if s.mfaSetupRequired(&store.User{Role: "admin", AuthSource: "ldap", MFAEnabled: true}) {
		t.Error("admin with MFA enabled")
	}
	if s.mfaSetupRequired(&store.User{Role: "member", AuthSource: "ldap"}) {
		t.Error("member")
	}
}
