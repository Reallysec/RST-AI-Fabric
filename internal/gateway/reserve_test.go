// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// fakeWallet admits a request while the balance is not held by others.
type fakeWallet struct {
	mu            sync.Mutex
	balance, held float64
	off           bool
}

func (f *fakeWallet) Active() bool { return !f.off }

func (f *fakeWallet) Left(context.Context, string, time.Time) (float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.balance, nil
}

func (f *fakeWallet) Reserve(_ string, estimate float64) (func(), bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.balance-f.held <= 0 {
		return nil, false
	}
	f.held += estimate
	return func() {
		f.mu.Lock()
		f.held -= estimate
		f.mu.Unlock()
	}, true
}

func (f *fakeWallet) Spend(_ string, cost float64) {
	f.mu.Lock()
	f.balance -= cost
	f.mu.Unlock()
}

// A prepaid project is refused only by an active wallet.
func TestPrepaidNeedsWallet(t *testing.T) {
	srv, _ := bodyUpstream(t)
	m := testModel("a", srv.URL)
	m.InputPrice, m.OutputPrice = 1, 1
	for name, c := range map[string]struct {
		w    Wallet
		want int
	}{
		"none": {nil, 200}, "not active": {&fakeWallet{off: true}, 200}, "used up": {&fakeWallet{}, 402}, "has money": {&fakeWallet{balance: 1}, 200},
	} {
		g := newRoutingGateway(m)
		g.Catalog.budgets["p"] = store.ProjectBudget{Prepaid: true}
		g.Wallet = c.w
		w, _ := call(t, g, nil, chatBody)
		if w.Code != c.want {
			t.Errorf("%s: %d, want %d", name, w.Code, c.want)
		}
		if f, ok := c.w.(*fakeWallet); ok && f.held != 0 {
			t.Errorf("%s: %v still held", name, f.held)
		} else if name == "not active" && f.balance >= 0 {
			t.Errorf("usage not taken off the balance: %v", f.balance)
		}
	}
}

func TestEstimateCost(t *testing.T) {
	m := &store.Model{InputPrice: 2, OutputPrice: 8} // 元 per million tokens
	if got := estimateCost(m, 3000, 500, 1); math.Abs(got-(1000*2+500*8)/1e6) > 1e-12 {
		t.Fatalf("estimate = %v", got)
	}
	if got := estimateCost(m, 0, 0, 1); math.Abs(got-defaultOutputEstimate*8/1e6) > 1e-12 {
		t.Fatalf("default output estimate = %v", got)
	}
	for _, c := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"max_tokens": json.Number("300")}, 300},
		{map[string]any{"max_completion_tokens": json.Number("70")}, 70},
		{map[string]any{"max_tokens": 128}, 128},
		{map[string]any{}, 0},
	} {
		if got := outputLimit(c.body); got != c.want {
			t.Errorf("outputLimit(%v) = %d, want %d", c.body, got, c.want)
		}
	}
}
