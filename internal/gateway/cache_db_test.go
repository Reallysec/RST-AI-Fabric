// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// afterQuery runs a function once, when the next query has been read in full
// and before its result is used.
type afterQuery struct {
	mu sync.Mutex
	fn func()
}

func (a *afterQuery) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (a *afterQuery) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {
	a.mu.Lock()
	fn := a.fn
	a.fn = nil
	a.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// A key disabled, or a model changed, while the old row is being read must not
// come back into the cache.
func TestCatalogInvalidateDuringLoadDB(t *testing.T) {
	h := newBatchHarness(t)
	ctx := context.Background()
	cfg := h.st.DB.Config()
	trace := &afterQuery{}
	cfg.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	c := NewCatalog(&store.Store{DB: pool})

	trace.fn = func() {
		h.exec(`UPDATE api_keys SET status = 'disabled' WHERE id = 'key_a'`)
		c.Invalidate()
	}
	for range 2 {
		k, err := c.KeyByHash(ctx, HashKey("sk-a"))
		if err != nil || k == nil || k.Status != "disabled" {
			t.Fatalf("key after it was disabled: %+v, %v", k, err)
		}
	}

	trace.fn = func() {
		h.exec(`UPDATE models SET enabled = false WHERE id = 'mdl_cloud'`)
		c.Invalidate()
	}
	for range 2 {
		if m, err := c.Model(ctx, "cloud"); err != nil || m != nil {
			t.Fatalf("model after it was disabled: %+v, %v", m, err)
		}
		if m, err := c.Model(ctx, "m"); err != nil || m == nil {
			t.Fatalf("an unrelated model must stay available: %+v, %v", m, err)
		}
	}
}
