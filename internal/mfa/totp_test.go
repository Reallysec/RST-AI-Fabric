// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package mfa

import (
	"strings"
	"testing"
	"time"
)

// RFC 6238 Appendix B test vector (SHA-1, secret "12345678901234567890").
func TestRFC6238(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	for ts, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"} {
		got, err := Code(secret, time.Unix(ts, 0))
		if err != nil || got != want {
			t.Errorf("t=%d: got %s want %s (%v)", ts, got, want, err)
		}
	}
}

func TestVerifyWindowAndReplay(t *testing.T) {
	s := NewSecret()
	v := NewVerifier()
	now := time.Unix(1_800_000_000, 0)
	prev, _ := Code(s, now.Add(-30*time.Second))
	if !v.Verify("u", s, prev, now) {
		t.Fatal("previous step should be accepted")
	}
	if v.Verify("u", s, prev, now) {
		t.Fatal("replay accepted")
	}
	cur, _ := Code(s, now)
	if !v.Verify("u", s, cur, now) {
		t.Fatal("current step rejected")
	}
	old, _ := Code(s, now.Add(-90*time.Second))
	if v.Verify("x", s, old, now) {
		t.Fatal("code outside window accepted")
	}
	if v.Verify("y", s, "12345", now) || v.Verify("y", "", cur, now) {
		t.Fatal("malformed input accepted")
	}
	if u := URL("RST AI Fabric", "admin", s); !strings.HasPrefix(u, "otpauth://totp/RST%20AI%20Fabric:admin?") {
		t.Fatalf("url = %s", u)
	}
}
