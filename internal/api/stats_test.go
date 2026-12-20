// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestStatsWindow(t *testing.T) {
	now := time.Date(2026, 11, 8, 15, 30, 0, 0, time.UTC)
	hour, today := now.Add(-30*time.Minute), time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		rng          string
		since        time.Time
		bucket, step string
	}{
		{"", hour.Add(-23 * time.Hour), "hour", "1 hour"},
		{"24h", hour.Add(-23 * time.Hour), "hour", "1 hour"},
		{"7d", today.AddDate(0, 0, -6), "day", "1 day"},
		{"30d", today.AddDate(0, 0, -29), "day", "1 day"},
	}
	for _, c := range cases {
		w, ok := statsWindow(c.rng, now)
		if !ok || !w.Since.Equal(c.since) || w.Bucket != c.bucket || w.Step != c.step {
			t.Errorf("statsWindow(%q) = %+v, %v", c.rng, w, ok)
		}
	}
	w, _ := statsWindow("7d", now)
	if p := w.Previous(); !p.Since.Equal(today.AddDate(0, 0, -13)) || !p.Until.Equal(now.AddDate(0, 0, -7).Add(time.Minute)) || p.Bucket != "day" {
		t.Errorf("previous week = %+v", p)
	}
	for _, bad := range []string{"1h", "90d", "24H", " 7d"} {
		if _, ok := statsWindow(bad, now); ok {
			t.Errorf("statsWindow(%q) accepted", bad)
		}
	}
}

// The key stats endpoint must show a key exactly when GET /api/keys lists it.
func TestKeyStatsVisibility(t *testing.T) {
	admin := scope{user: &store.User{ID: "u1", Role: "admin"}, all: true}
	viewer := scope{user: &store.User{ID: "u2", Role: "viewer"}, all: true}
	member := scope{user: &store.User{ID: "u3", Role: "member"}, projects: map[string]string{"prj_a": "member", "prj_b": "owner"}}
	token := scope{user: &store.User{ID: "token:x", Role: "member"}, projects: map[string]string{}}
	cases := []struct {
		sc      scope
		project string
		want    bool
	}{
		{admin, "prj_z", true},
		{viewer, "prj_z", true},
		{member, "prj_a", true},
		{member, "prj_b", true},
		{member, "prj_z", false},
		{token, "prj_a", false},
	}
	for _, c := range cases {
		if got := c.sc.sees(c.project); got != c.want {
			t.Errorf("%s sees %s = %v, want %v", c.sc.user.Role, c.project, got, c.want)
		}
		// The list endpoint filters by sc.ids(); both checks must agree.
		ids := c.sc.ids()
		listed := ids == nil
		for _, id := range ids {
			listed = listed || id == c.project
		}
		if listed != c.want {
			t.Errorf("%s list visibility of %s = %v, want %v", c.sc.user.Role, c.project, listed, c.want)
		}
	}
}

func TestHidesInfrastructure(t *testing.T) {
	for role, want := range map[string]bool{"admin": false, "viewer": false, "member": true} {
		if got := hidesInfrastructure(&store.User{Role: role}); got != want {
			t.Errorf("hidesInfrastructure(%s) = %v", role, got)
		}
	}
}

// An overview reaching past the log-retention cutoff starts at the first whole
// bucket after it; ranges inside retention, and retention 0, are left alone.
func TestRetentionStart(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skip(err)
	}
	prev := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = prev })
	now := time.Date(2026, 11, 18, 15, 30, 0, 0, loc)
	today := time.Date(2026, 11, 18, 0, 0, 0, 0, loc)
	cases := []struct {
		since   time.Time
		bucket  string
		days    int
		want    time.Time
		clamped bool
	}{
		{today.AddDate(0, 0, -29), "day", 0, today.AddDate(0, 0, -29), false},
		{today.AddDate(0, 0, -29), "day", 30, today.AddDate(0, 0, -29), false},
		{today.AddDate(0, 0, -29), "day", 7, today.AddDate(0, 0, -6), true},
		{today.AddDate(0, 0, -6), "day", 7, today.AddDate(0, 0, -6), false},
		{now.Add(-23 * time.Hour), "hour", 1, now.Add(-23 * time.Hour), false},
		{today.AddDate(0, 0, -3), "hour", 1, today.AddDate(0, 0, -1).Add(16 * time.Hour), true},
	}
	for i, c := range cases {
		got, clamped := retentionStart(now, c.since, c.bucket, c.days)
		if !got.Equal(c.want) || clamped != c.clamped {
			t.Errorf("case %d: got %v %v, want %v %v", i, got, clamped, c.want, c.clamped)
		}
	}
}

func TestHistogramStep(t *testing.T) {
	for span, want := range map[time.Duration]time.Duration{
		time.Hour:             time.Minute,
		24 * time.Hour:        30 * time.Minute,
		7 * 24 * time.Hour:    3 * time.Hour,
		30 * 24 * time.Hour:   12 * time.Hour,
		5000 * 24 * time.Hour: 7 * 24 * time.Hour,
	} {
		if got := histogramStep(span); got != want {
			t.Errorf("histogramStep(%v) = %v, want %v", span, got, want)
		}
	}
}
