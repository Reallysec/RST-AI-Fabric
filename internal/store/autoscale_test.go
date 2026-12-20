// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"testing"
	"time"
)

func TestAutoscaleWindows(t *testing.T) {
	old := time.Local
	defer func() { time.Local = old }()
	var err error
	if time.Local, err = time.LoadLocation("Europe/Berlin"); err != nil {
		t.Skip(err)
	}
	day := AutoscaleWindow{Days: []int{1, 2, 3, 4, 5}, From: "08:30", To: "18:00", MinReplicas: 3}
	night := AutoscaleWindow{Days: []int{5}, From: "22:00", To: "06:00", MinReplicas: 2}
	whole := AutoscaleWindow{Days: []int{7}, From: "00:00", To: "00:00", MinReplicas: 2}
	early := AutoscaleWindow{Days: []int{1}, From: "00:05", To: "04:00", MinReplicas: 2}
	for _, x := range []struct {
		w    AutoscaleWindow
		at   string // March 2026: the 2nd is a Monday, summer time begins on Sunday the 29th
		want int
	}{
		{day, "2026-03-02T08:19", 1},
		{day, "2026-03-02T08:20", 3}, // 10 minutes lead
		{day, "2026-03-02T17:59", 3},
		{day, "2026-03-02T18:00", 1},
		{day, "2026-03-07T12:00", 1}, // Saturday
		{night, "2026-03-06T21:50", 2},
		{night, "2026-03-07T05:59", 2}, // Saturday morning belongs to Friday's window
		{night, "2026-03-07T06:00", 1},
		{night, "2026-03-07T22:30", 1},
		{night, "2026-03-06T05:00", 1}, // Thursday night
		{whole, "2026-03-08T23:59", 2},
		{whole, "2026-03-09T00:00", 1},
		{whole, "2026-03-29T23:30", 2}, // a day of 23 hours
		{early, "2026-03-01T23:56", 2}, // the lead begins on the day before
		{early, "2026-03-01T23:54", 1},
		{AutoscaleWindow{Days: []int{1}, From: "08:00", To: "09:00", MinReplicas: 9}, "2026-03-02T08:30", 4}, // the maximum
	} {
		now, err := time.ParseInLocation("2006-01-02T15:04", x.at, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		c := AutoscaleConfig{MinReplicas: 1, MaxReplicas: 4, Schedule: []AutoscaleWindow{x.w}, ScheduleLeadMinutes: 10}
		if got := c.MinAt(now.UTC()); got != x.want {
			t.Errorf("%s-%s on %v at %s: %d, want %d", x.w.From, x.w.To, x.w.Days, x.at, got, x.want)
		}
	}
	c := AutoscaleConfig{MinReplicas: 3, MaxReplicas: 4, Schedule: []AutoscaleWindow{{Days: []int{1}, From: "08:00", To: "09:00", MinReplicas: 2}}}
	if got := c.MinAt(time.Date(2026, 3, 2, 8, 30, 0, 0, time.Local)); got != 3 {
		t.Errorf("a window lowered the minimum to %d", got)
	}
}
