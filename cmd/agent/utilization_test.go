// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"testing"
	"time"
)

func TestUtilSamplerAverage(t *testing.T) {
	s := &utilSampler{samples: map[int][]utilSample{}}
	t0 := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	if _, ok := s.avg(0, t0); ok {
		t.Fatal("average without samples")
	}
	// Bursty load: 100, 0, 100, 0 ... on GPU 0; GPU 1 idle.
	for i := 0; i < 30; i++ {
		v := "0, 100"
		if i%2 == 1 {
			v = "0, 0"
		}
		s.add(v, t0.Add(time.Duration(i)*2*time.Second))
		s.add("1, 0", t0.Add(time.Duration(i)*2*time.Second))
	}
	s.add("0, [N/A]", t0)
	s.add("garbage", t0)
	now := t0.Add(58 * time.Second)
	if a, ok := s.avg(0, now); !ok || a != 50 {
		t.Errorf("gpu0 avg = %v %v, want 50", a, ok)
	}
	if a, ok := s.avg(1, now); !ok || a != 0 {
		t.Errorf("gpu1 avg = %v %v, want 0", a, ok)
	}
	// Samples older than a minute drop out.
	if _, ok := s.avg(0, now.Add(2*time.Minute)); ok {
		t.Error("stale samples kept")
	}
}
