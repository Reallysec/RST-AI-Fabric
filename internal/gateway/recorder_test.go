// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func logs(keys ...string) []store.RequestLog {
	out := make([]store.RequestLog, len(keys))
	for i, k := range keys {
		out[i] = store.RequestLog{KeyID: k}
	}
	return out
}

func TestRecorderFlushDropsOnlyBadRows(t *testing.T) {
	var written []string
	r := &Recorder{insert: func(ctx context.Context, ls []store.RequestLog) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("insert without a deadline")
		}
		for _, l := range ls {
			if l.KeyID == "bad" {
				return &pgconn.PgError{Code: "23502"}
			}
		}
		for _, l := range ls {
			written = append(written, l.KeyID)
		}
		return nil
	}}
	kept, failing := r.flush(logs("a", "bad", "b"))
	if len(kept) != 0 || failing || len(written) != 2 || written[0] != "a" || written[1] != "b" {
		t.Fatalf("kept=%v failing=%v written=%v", kept, failing, written)
	}
}

func TestRecorderFlushRetriesWithFreshTimeout(t *testing.T) {
	// The batch used up its whole deadline; each row must still get its own.
	calls := 0
	r := &Recorder{insert: func(ctx context.Context, ls []store.RequestLog) error {
		calls++
		if len(ls) > 1 {
			return &pgconn.PgError{Code: "22P02"}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return nil
	}}
	kept, failing := r.flush(logs("a", "b", "c"))
	if len(kept) != 0 || failing || calls != 4 {
		t.Fatalf("kept=%v failing=%v calls=%d", kept, failing, calls)
	}
}

func TestRecorderFlushKeepsBatchWhenDatabaseDown(t *testing.T) {
	calls := 0
	down := errors.New("dial tcp: connection refused")
	r := &Recorder{insert: func(context.Context, []store.RequestLog) error { calls++; return down }}
	kept, failing := r.flush(logs("a", "b", "c"))
	if len(kept) != 3 || !failing || calls != 1 {
		t.Fatalf("kept=%d failing=%v calls=%d, want 3 true 1", len(kept), failing, calls)
	}

	// The database goes away during the row-by-row retry: stop and keep the rest.
	calls = 0
	r.insert = func(_ context.Context, ls []store.RequestLog) error {
		calls++
		switch {
		case len(ls) > 1:
			return &pgconn.PgError{Code: "23505"}
		case ls[0].KeyID == "a":
			return nil
		}
		return &pgconn.PgError{Code: "57014"} // statement timeout
	}
	kept, failing = r.flush(logs("a", "b", "c"))
	if len(kept) != 2 || kept[0].KeyID != "b" || !failing || calls != 3 {
		t.Fatalf("kept=%v failing=%v calls=%d", kept, failing, calls)
	}
}

func TestRecorderRunDrainsOnShutdown(t *testing.T) {
	var mu sync.Mutex
	n := 0
	r := &Recorder{ch: make(chan store.RequestLog, 100), insert: func(_ context.Context, ls []store.RequestLog) error {
		mu.Lock()
		n += len(ls)
		mu.Unlock()
		return nil
	}}
	for range 42 {
		r.Record(store.RequestLog{KeyID: "k"})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after shutdown")
	}
	if n != 42 {
		t.Fatalf("flushed %d logs at shutdown, want 42", n)
	}
}

// A replica reached during a PostgreSQL switchover refuses every write: keep
// the records, whether the batch or a single row hits it.
func TestRecordersKeepRowsWhenDatabaseIsReadOnly(t *testing.T) {
	readOnly := &pgconn.PgError{Code: "25006"}
	r := &Recorder{insert: func(context.Context, []store.RequestLog) error { return readOnly }}
	if kept, failing := r.flush(logs("a", "b")); len(kept) != 2 || !failing {
		t.Errorf("usage: kept=%d failing=%v", len(kept), failing)
	}
	m := &MCP{insert: func(_ context.Context, c []store.MCPCall) error {
		if len(c) > 1 {
			return &pgconn.PgError{Code: "23505"}
		}
		return readOnly
	}}
	if kept := m.flush(make([]store.MCPCall, 2)); len(kept) != 2 {
		t.Errorf("mcp calls: kept=%d", len(kept))
	}
}
