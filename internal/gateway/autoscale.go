// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Hooks for internal/autoscale. store.Upstream.AutoState (from the database)
// keeps a stopped, loading or draining replica out of rotation across
// restarts; the parked flag below does the same under the balancer's lock, so
// a request that queued with an older model snapshot cannot pick a replica
// after its in-flight count was seen at zero.

// SetParked takes an upstream out of rotation or puts it back. Going back
// clears the ejection state left from before it was stopped.
func (b *Balancer) SetParked(id string, parked bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.st(id)
	if s.parked == parked {
		return
	}
	s.parked = parked
	if !parked {
		s.downUntil, s.probeFails = time.Time{}, 0
	}
}

// observeFirstToken records the time to first token for the model that serves
// the stream: from the moment this model got the request, so waiting for
// another one that failed or was full does not count against it.
func (g *Gateway) observeFirstToken(req *request) {
	if req.served == nil || isBatch(req.key) {
		return
	}
	now := time.Now()
	g.Signals.ObserveTTFT(req.served.ID, now.Sub(req.modelStart), now)
}

// Answers reports whether the upstream serves its model list to the gateway.
func (g *Gateway) Answers(ctx context.Context, u store.Upstream) bool {
	return probeUpstream(ctx, g.HTTP, u) == probeOK
}
