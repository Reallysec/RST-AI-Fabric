// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"sync"
	"time"
)

// Limiter enforces per-key RPM, TPM and concurrency in process memory.
// Single gateway instance for P0; moves to Redis when the gateway is clustered.
type Limiter struct {
	mu   sync.Mutex
	keys map[string]*keyWindow
}

type keyWindow struct {
	minute   int64 // unix minute of the current window
	requests int
	tokens   int
	inflight int
}

func NewLimiter() *Limiter { return &Limiter{keys: map[string]*keyWindow{}} }

// Denial is why a request was rejected.
type Denial string

const (
	DenyNone        Denial = ""
	DenyRPM         Denial = "rpm"
	DenyTPM         Denial = "tpm"
	DenyConcurrency Denial = "concurrency"
)

func (l *Limiter) window(id string, now time.Time) *keyWindow {
	w := l.keys[id]
	if w == nil {
		w = &keyWindow{}
		l.keys[id] = w
	}
	if m := now.Unix() / 60; m != w.minute {
		w.minute, w.requests, w.tokens = m, 0, 0
	}
	return w
}

// Acquire admits a request or returns the limit it hit. On success the caller
// must call Release exactly once.
func (l *Limiter) Acquire(id string, rpm, tpm, concurrency int, now time.Time) Denial {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.window(id, now)
	switch {
	case concurrency > 0 && w.inflight >= concurrency:
		return DenyConcurrency
	case rpm > 0 && w.requests >= rpm:
		return DenyRPM
	case tpm > 0 && w.tokens >= tpm:
		return DenyTPM
	}
	w.requests++
	w.inflight++
	return DenyNone
}

// Release frees the concurrency slot and charges tokens to the TPM window.
func (l *Limiter) Release(id string, tokens int, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.window(id, now)
	if w.inflight > 0 {
		w.inflight--
	}
	w.tokens += tokens
}

// Sweep drops idle windows; call periodically.
func (l *Limiter) Sweep(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur := now.Unix() / 60
	for id, w := range l.keys {
		if w.inflight == 0 && w.minute < cur-1 {
			delete(l.keys, id)
		}
	}
}
