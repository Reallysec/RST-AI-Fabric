// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package edition

import (
	"context"
	"testing"
)

func TestCommunityAllowsEverything(t *testing.T) {
	var l License = Community{}
	other, err := l.HostStatus(context.Background(), "")
	if err != nil || !l.Allowed() || !l.Status().Allowed() || !other.Allowed() || l.Status().MaxInferenceNodes != nil {
		t.Fatalf("community edition limited: %+v %+v %v", l.Status(), other, err)
	}
	for _, s := range []string{"", "unlicensed", "expired", "revoked", "invalid"} {
		if (Status{State: s}).Allowed() {
			t.Errorf("%q allowed", s)
		}
	}
	for s, want := range map[string]bool{"community": false, "unlicensed": false, "active": false, "grace": false, "expired": true, "revoked": true, "invalid": true} {
		if got := (Status{State: s}).Lapsed(); got != want {
			t.Errorf("%q lapsed = %v, want %v", s, got, want)
		}
	}
}
