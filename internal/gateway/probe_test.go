// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"testing"
	"time"
)

func TestObserveProbe(t *testing.T) {
	b := NewBalancer()
	now := time.Now()
	healthy := func() bool { h, _ := b.Status("u", now); return h }

	b.observeProbe("u", true, probeUnreachable, now)
	if !healthy() {
		t.Fatal("one unreachable probe must not eject")
	}
	b.observeProbe("u", true, probeUnreachable, now)
	if healthy() {
		t.Fatal("two consecutive unreachable probes must eject")
	}
	b.observeProbe("u", false, probeOK, now)
	if !healthy() {
		t.Fatal("a successful probe must restore")
	}

	// A reachable server without /models is never ejected by probing,
	// and it resets the failure streak.
	b.observeProbe("u", true, probeUnreachable, now)
	b.observeProbe("u", true, probeBadStatus, now)
	b.observeProbe("u", true, probeUnreachable, now)
	if !healthy() {
		t.Fatal("non-consecutive failures must not eject")
	}
	b.observeProbe("u", true, probeBadStatus, now)
	b.observeProbe("u", true, probeBadStatus, now)
	if !healthy() {
		t.Fatal("bad status must not eject")
	}
}

func TestProbeKeepsEjectedUpstreamDown(t *testing.T) {
	b := NewBalancer()
	t0 := time.Now()
	b.observeProbe("u", true, probeUnreachable, t0)
	b.observeProbe("u", true, probeUnreachable, t0) // ejected until t0+30s
	// Probes every 10s keep failing: the ejection must never lapse.
	for i := 1; i <= 12; i++ {
		now := t0.Add(time.Duration(i) * 10 * time.Second)
		if h, _ := b.Status("u", now); h {
			t.Fatalf("dead upstream read healthy at +%ds", i*10)
		}
		h, _ := b.Status("u", now)
		b.observeProbe("u", h, probeUnreachable, now)
	}
	// An upstream ejected by a failed request stays down on the first failed probe.
	b2 := NewBalancer()
	b2.MarkFailed("v", t0)
	b2.observeProbe("v", false, probeUnreachable, t0.Add(25*time.Second))
	if h, _ := b2.Status("v", t0.Add(40*time.Second)); h {
		t.Fatal("request-ejected upstream lapsed back to healthy while probes fail")
	}
}
