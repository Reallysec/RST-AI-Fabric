// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const ejectFor = 30 * time.Second

// Balancer picks an upstream for each request: least in-flight per unit of
// weight among healthy upstreams. Connection failures eject an upstream for
// 30s; a background prober brings it back as soon as it answers.
type Balancer struct {
	mu    sync.Mutex
	state map[string]*upstreamState // by upstream id
	rr    uint64
}

type upstreamState struct {
	inflight   int
	downUntil  time.Time
	stats      EngineStats
	probeFails int
	parked     bool // kept out of rotation by autoscaling (autoscale.go)
}

func NewBalancer() *Balancer { return &Balancer{state: map[string]*upstreamState{}} }

func (b *Balancer) st(id string) *upstreamState {
	s := b.state[id]
	if s == nil {
		s = &upstreamState{}
		b.state[id] = s
	}
	return s
}

// Pick chooses an enabled upstream not in tried and marks it in flight.
// Returns false when no candidate is left. If every candidate is ejected it
// still tries the one whose ejection ends soonest.
func (b *Balancer) Pick(ups []store.Upstream, tried map[string]bool, now time.Time) (store.Upstream, func(), bool) {
	return b.PickAffine(ups, tried, now, 0)
}

// affinitySlack is how much busier (in load units per weight) the prefix-affine
// upstream may be than the least-loaded one before affinity is abandoned.
const affinitySlack = 2.0

// PickAffine is Pick with prefix affinity: when key != 0 the upstream chosen by
// rendezvous hashing wins unless it is clearly busier than the best one, so
// requests sharing a prompt prefix reuse the same vLLM prefix cache.
func (b *Balancer) PickAffine(ups []store.Upstream, tried map[string]bool, now time.Time, key uint64) (store.Upstream, func(), bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rr++
	best, fallback, affine := -1, -1, -1
	var bestScore, affineScore float64
	var affineHash uint64
	var soonest time.Time
	n := len(ups)
	for k := 0; k < n; k++ {
		i := (k + int(b.rr)) % n // rotate start to spread ties
		u := ups[i]
		if !u.Routable() || tried[u.ID] {
			continue
		}
		s := b.st(u.ID)
		if s.parked {
			continue
		}
		if now.Before(s.downUntil) {
			if fallback < 0 || s.downUntil.Before(soonest) {
				fallback, soonest = i, s.downUntil
			}
			continue
		}
		w := u.Weight
		if w < 1 {
			w = 1
		}
		score := (s.load(now) + 1) / float64(w)
		if best < 0 || score < bestScore {
			best, bestScore = i, score
		}
		if key != 0 {
			if h := rendezvous(key, u.ID); affine < 0 || h > affineHash {
				affine, affineHash, affineScore = i, h, score
			}
		}
	}
	if affine >= 0 && affineScore <= bestScore+affinitySlack {
		best = affine
	}
	if best < 0 {
		best = fallback
	}
	if best < 0 {
		return store.Upstream{}, nil, false
	}
	u := ups[best]
	b.st(u.ID).inflight++
	var once sync.Once
	return u, func() {
		once.Do(func() {
			b.mu.Lock()
			b.st(u.ID).inflight--
			b.mu.Unlock()
		})
	}, true
}

func (b *Balancer) MarkFailed(id string, now time.Time) {
	b.mu.Lock()
	b.st(id).downUntil = now.Add(ejectFor)
	b.mu.Unlock()
}

func (b *Balancer) MarkOK(id string) {
	b.mu.Lock()
	b.st(id).downUntil = time.Time{}
	b.mu.Unlock()
}

// Status reports runtime health and in-flight count for the console.
func (b *Balancer) Status(id string, now time.Time) (healthy bool, inflight int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.st(id)
	return !now.Before(s.downUntil), s.inflight
}

// Probe checks every enabled upstream every 10s. Ejected upstreams that
// answer are restored; healthy ones that are unreachable on two consecutive
// probes are ejected, so an idle dead server shows as down (and alerts)
// without waiting for a client request to fail. Only transport errors count:
// a server without /models (404) is not ejected by the probe.
func (b *Balancer) Probe(ctx context.Context, c *Catalog, hc *http.Client) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		models, err := c.Models(ctx)
		if err != nil {
			continue
		}
		now := time.Now()
		seen := map[string]bool{}
		for _, m := range models {
			for _, u := range m.Upstreams {
				if !u.Routable() || seen[u.ID] {
					continue
				}
				seen[u.ID] = true
				healthy, _ := b.Status(u.ID, now)
				b.observeProbe(u.ID, healthy, probeUpstream(ctx, hc, u), now)
			}
		}
	}
}

type probeResult int

const (
	probeUnreachable probeResult = iota // transport error or timeout
	probeBadStatus                      // reachable but /models was not 200
	probeOK
)

const probeFailsToEject = 2

func (b *Balancer) observeProbe(id string, healthy bool, r probeResult, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.st(id)
	switch {
	case r == probeUnreachable:
		s.probeFails++
		// Eject a healthy upstream after consecutive failures, and keep an
		// ejected one down while probes still fail: otherwise it would read
		// healthy (and take traffic) between the ejection expiring and the
		// next probe.
		if !healthy || s.probeFails >= probeFailsToEject {
			s.downUntil = now.Add(ejectFor)
		}
	case r == probeOK:
		s.probeFails = 0
		s.downUntil = time.Time{}
	default:
		s.probeFails = 0
	}
}

func probeUpstream(ctx context.Context, hc *http.Client, u store.Upstream) probeResult {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// Provider-aware: models list (OpenAI-compatible, Azure) or model metadata
	// (Anthropic, Gemini), with that provider's auth header.
	req, err := adapter.ProbeRequest(ctx, adapter.Upstream{Provider: u.Provider, URL: u.URL, APIKey: u.APIKey, Model: u.UpstreamModel})
	if err != nil {
		return probeUnreachable
	}
	resp, err := hc.Do(req)
	if err != nil {
		return probeUnreachable
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return probeOK
	}
	return probeBadStatus
}

// UpstreamHost returns host:port for logs and node counting.
func UpstreamHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host
}

// rendezvous scores (key, upstream) for highest-random-weight hashing: adding or
// removing an upstream only remaps the keys that pointed at it.
func rendezvous(key uint64, id string) uint64 {
	h := key ^ 0xcbf29ce484222325
	for i := 0; i < len(id); i++ {
		h ^= uint64(id[i])
		h *= 0x100000001b3
	}
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	return h
}
