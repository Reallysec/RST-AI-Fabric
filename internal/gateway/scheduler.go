// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"container/heap"
	"context"
	"errors"
	"sync"
	"time"
)

// ErrQueueTimeout is returned when a request waited too long for a model slot.
var ErrQueueTimeout = errors.New("model is at capacity")

// Scheduler caps in-flight requests per model across all its upstreams.
// When full, requests wait in a priority queue (higher priority first, then FIFO).
// Batch requests get only part of the slots, see free.
type Scheduler struct {
	mu     sync.Mutex
	models map[string]*modelSlots
	seq    uint64
}

type modelSlots struct {
	inflight int
	cap      int
	waiters  waiterHeap
}

// free reports whether a request of rank prio may take a slot now. Batch lines
// (rank below 0) never fill a model: a quarter of its slots, at least one,
// stays free for interactive requests, which would otherwise wait until a
// long line ends. A model with a single slot takes a line only when idle.
func (m *modelSlots) free(prio int) bool {
	if prio >= 0 || m.cap == 1 {
		return m.inflight < m.cap
	}
	return m.inflight < m.cap-max(1, m.cap/4)
}

type waiter struct {
	prio    int
	seq     uint64
	ready   chan struct{}
	granted bool
	gone    bool
	index   int
}

type waiterHeap []*waiter

func (h waiterHeap) Len() int { return len(h) }
func (h waiterHeap) Less(i, j int) bool {
	if h[i].prio != h[j].prio {
		return h[i].prio > h[j].prio
	}
	return h[i].seq < h[j].seq
}
func (h waiterHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i]; h[i].index = i; h[j].index = j }
func (h *waiterHeap) Push(x any)   { w := x.(*waiter); w.index = len(*h); *h = append(*h, w) }
func (h *waiterHeap) Pop() any {
	old := *h
	w := old[len(old)-1]
	*h = old[:len(old)-1]
	return w
}

func NewScheduler() *Scheduler { return &Scheduler{models: map[string]*modelSlots{}} }

// PriorityValue maps a key priority to a scheduler rank.
func PriorityValue(p string) int {
	switch p {
	case "high":
		return 2
	case "low":
		return 0
	case priorityBatch:
		return -1
	}
	return 1
}

// Acquire takes a slot for modelID (cap 0 = unlimited). It returns the release
// func and how long the request queued.
func (s *Scheduler) Acquire(ctx context.Context, modelID string, cap, prio int, timeout time.Duration) (func(), time.Duration, error) {
	if cap <= 0 {
		return func() {}, 0, nil
	}
	start := time.Now()
	s.mu.Lock()
	m := s.models[modelID]
	if m == nil {
		m = &modelSlots{}
		s.models[modelID] = m
	}
	m.cap = cap
	// Waiting batch lines don't hold up interactive requests.
	if m.free(prio) && (m.waiters.Len() == 0 || prio >= 0 && m.waiters[0].prio < 0) {
		m.inflight++
		s.mu.Unlock()
		return s.releaser(modelID), 0, nil
	}
	s.seq++
	w := &waiter{prio: prio, seq: s.seq, ready: make(chan struct{})}
	heap.Push(&m.waiters, w)
	s.mu.Unlock()

	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-w.ready:
		return s.releaser(modelID), time.Since(start), nil
	case <-t.C:
	case <-ctx.Done():
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.granted { // granted while timing out: keep it
		return s.releaser(modelID), time.Since(start), nil
	}
	w.gone = true
	heap.Remove(&m.waiters, w.index)
	if ctx.Err() != nil {
		return nil, time.Since(start), ctx.Err()
	}
	return nil, time.Since(start), ErrQueueTimeout
}

func (s *Scheduler) releaser(modelID string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			m := s.models[modelID]
			m.inflight--
			for m.waiters.Len() > 0 && m.free(m.waiters[0].prio) {
				w := heap.Pop(&m.waiters).(*waiter)
				if w.gone {
					continue
				}
				w.granted = true
				m.inflight++
				close(w.ready)
			}
		})
	}
}

// Queued reports how many requests are waiting for modelID.
func (s *Scheduler) Queued(modelID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.models[modelID]; m != nil {
		return m.waiters.Len()
	}
	return 0
}
