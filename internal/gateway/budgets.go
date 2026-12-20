// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const budgetRefresh = 60 * time.Second

// Budgets tracks today's and this month's tokens per key and per project.
// Counters load lazily from usage_daily, then add local usage, and re-sync
// every minute (logs reach the DB within ~1s, so drift is negligible).
type Budgets struct {
	store *store.Store
	mu    sync.Mutex
	c     map[string]*budgetCounter // "key:<id>" | "project:<id>"
}

type budgetCounter struct {
	period       store.Period
	loadedAt     time.Time
	today, month int64
}

func NewBudgets(s *store.Store) *Budgets {
	return &Budgets{store: s, c: map[string]*budgetCounter{}}
}

func (b *Budgets) get(ctx context.Context, column, id string, now time.Time) (today, month int64, err error) {
	name := column + ":" + id
	per := store.PeriodAt(now)
	b.mu.Lock()
	c := b.c[name]
	fresh := c != nil && c.period == per && now.Sub(c.loadedAt) < budgetRefresh
	if fresh {
		today, month = c.today, c.month
	}
	b.mu.Unlock()
	if fresh {
		return today, month, nil
	}
	today, month, err = b.store.TokenSums(ctx, column, id, per)
	if err != nil {
		return 0, 0, err
	}
	b.mu.Lock()
	b.c[name] = &budgetCounter{period: per, loadedAt: now, today: today, month: month}
	b.mu.Unlock()
	return today, month, nil
}

// Exceeded returns a reason when a non-zero daily/monthly limit is reached.
func (b *Budgets) Exceeded(ctx context.Context, column, id string, daily, monthly int64, now time.Time) (string, error) {
	if daily <= 0 && monthly <= 0 {
		return "", nil
	}
	today, month, err := b.get(ctx, column, id, now)
	if err != nil {
		return "", err
	}
	who := map[string]string{"key_id": "key", "project_id": "project"}[column]
	switch {
	case daily > 0 && today >= daily:
		return who + " daily token budget exhausted", nil
	case monthly > 0 && month >= monthly:
		return who + " monthly token budget exhausted", nil
	}
	return "", nil
}

// Add charges tokens to already-loaded counters (unloaded ones read the DB later).
func (b *Budgets) Add(keyID, projectID string, tokens int, now time.Time) {
	if tokens <= 0 {
		return
	}
	per := store.PeriodAt(now)
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, name := range []string{"key_id:" + keyID, "project_id:" + projectID} {
		if c := b.c[name]; c != nil && c.period == per {
			c.today += int64(tokens)
			c.month += int64(tokens)
		}
	}
}

// Sweep drops counters not refreshed recently.
func (b *Budgets) Sweep(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for name, c := range b.c {
		if now.Sub(c.loadedAt) > 10*budgetRefresh {
			delete(b.c, name)
		}
	}
}

// Wallet holds prepaid projects to their balance (ee/wallet). Usage is taken
// off the balance in the database either way (store.InsertLogs).
type Wallet interface {
	// Active reports whether calls are refused when a balance is used up.
	Active() bool
	// Left returns a project's balance, including what was spent just now.
	Left(ctx context.Context, projectID string, now time.Time) (float64, error)
	// Reserve holds the estimated cost of a request, after Left; not ok when
	// the balance is used up or held by others. release is called once the
	// actual cost has been passed to Spend.
	Reserve(projectID string, estimate float64) (release func(), ok bool)
	Spend(projectID string, cost float64)
}

// Prepaid reports whether prepaid projects are held to their balance.
func (g *Gateway) Prepaid() bool { return g.Wallet != nil && g.Wallet.Active() }

// defaultOutputEstimate is the output size assumed for a prepaid reservation
// when the request sets no max_tokens.
const defaultOutputEstimate = 1024

// outputLimit returns the request's max_tokens / max_completion_tokens (the
// larger: servers differ in which one they prefer), or 0.
// Bodies are decoded with UseNumber; capMaxTokens may have stored an int.
func outputLimit(body map[string]any) int {
	limit := 0
	for _, f := range []string{"max_tokens", "max_completion_tokens"} {
		switch v := body[f].(type) {
		case json.Number:
			if i, err := v.Int64(); err == nil {
				limit = max(limit, int(i))
			}
		case int:
			limit = max(limit, v)
		case float64:
			limit = max(limit, int(v))
		}
	}
	return limit
}

// estimateCost is the reservation for a request: prompt tokens estimated from
// the body size (~3 bytes per token) plus its output limit for each of its
// completions, at model prices.
func estimateCost(m *store.Model, promptBytes, maxOutput, completions int) float64 {
	if maxOutput <= 0 {
		maxOutput = defaultOutputEstimate
	}
	return (float64(promptBytes/3)*m.InputPrice + float64(maxOutput)*float64(max(completions, 1))*m.OutputPrice) / 1e6
}

// maxCompletionsParam bounds n / best_of as read here, so the product with
// the prompt count cannot overflow; the upstream rejects such values anyway.
const maxCompletionsParam = 1 << 20

// completions is how many outputs of up to max_tokens a request generates:
// max_tokens is per completion, and n, best_of and a list of prompts on
// /v1/completions each multiply it.
func completions(body map[string]any, path string) int {
	n := 1
	for _, f := range []string{"n", "best_of"} {
		var v float64
		switch x := body[f].(type) {
		case json.Number:
			v, _ = x.Float64() // also 1e3-style numbers
		case float64:
			v = x
		}
		if v > float64(n) {
			n = int(min(v, maxCompletionsParam))
		}
	}
	if p, ok := body["prompt"].([]any); ok && path == "/v1/completions" && len(p) > 0 {
		switch p[0].(type) {
		case string, []any: // a list of prompts; a list of numbers is one tokenized prompt
			n *= len(p)
		}
	}
	return n
}
