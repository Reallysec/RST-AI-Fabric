// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	recordBatch = 500
	// recordMaxPending bounds the logs kept across ticks while the database
	// is unreachable, so an outage costs memory for a few batches, not all of it.
	recordMaxPending   = 5 * recordBatch
	recordBatchTimeout = 10 * time.Second
	recordRowTimeout   = 2 * time.Second
)

// Recorder batches request logs off the hot path.
type Recorder struct {
	ch     chan store.RequestLog
	insert func(context.Context, []store.RequestLog) error
}

func NewRecorder(s *store.Store) *Recorder {
	return &Recorder{ch: make(chan store.RequestLog, 10000), insert: s.InsertLogs}
}

// Record enqueues a log; drops it (with a warning) if the buffer is full rather
// than blocking client traffic.
func (r *Recorder) Record(l store.RequestLog) {
	select {
	case r.ch <- l:
	default:
		slog.Warn("usage buffer full, dropping log", "key", l.KeyID)
	}
}

// Run flushes every second or every 500 logs, and drains on shutdown. While
// the database is failing it only retries on the tick, keeping at most
// recordMaxPending logs.
func (r *Recorder) Run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	pending := make([]store.RequestLog, 0, recordBatch)
	failing := false
	dropped := 0
	for {
		select {
		case l := <-r.ch:
			pending = append(pending, l)
			if len(pending) >= recordMaxPending+recordBatch { // trim a batch at a time, not a copy per log
				n := len(pending) - recordMaxPending
				pending = append(pending[:0], pending[n:]...)
				dropped += n
			}
			if len(pending) >= recordBatch && !failing {
				pending, failing = r.flush(pending)
			}
		case <-t.C:
			if dropped > 0 {
				slog.Error("database unavailable, dropped oldest usage logs", "count", dropped)
				dropped = 0
			}
			pending, failing = r.flush(pending)
		case <-ctx.Done():
			for {
				select {
				case l := <-r.ch:
					pending = append(pending, l)
				default:
					if pending, _ = r.flush(pending); len(pending) > 0 {
						slog.Error("database unavailable at shutdown, dropping usage logs", "count", len(pending))
					}
					return
				}
			}
		}
	}
}

// flush writes logs and returns the ones to retry on the next tick, and
// whether the database looks unavailable. Each attempt gets its own timeout:
// the row-by-row retry must not inherit a deadline the batch already used up.
func (r *Recorder) flush(logs []store.RequestLog) (kept []store.RequestLog, failing bool) {
	if len(logs) == 0 {
		return logs, false
	}
	err := r.insertWithin(recordBatchTimeout, logs)
	if err == nil {
		return logs[:0], false
	}
	if !rowError(err) {
		// The database, not a row, is the problem: going row by row would
		// only make 500 doomed round trips.
		slog.Error("write usage logs, will retry", "err", err, "count", len(logs))
		return logs, true
	}
	// Never lose a whole batch to one bad row: retry one by one.
	slog.Error("write usage logs, retrying row by row", "err", err, "count", len(logs))
	for i, l := range logs {
		err := r.insertWithin(recordRowTimeout, []store.RequestLog{l})
		switch {
		case err == nil:
		case rowError(err):
			slog.Error("dropping unwritable usage log", "err", err, "key", l.KeyID, "model", l.Model)
		default:
			slog.Error("write usage logs, will retry", "err", err, "count", len(logs)-i)
			return append(logs[:0], logs[i:]...), true
		}
	}
	return logs[:0], false
}

func (r *Recorder) insertWithin(d time.Duration, logs []store.RequestLog) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return r.insert(ctx, logs)
}

// rowError reports whether err is the server rejecting the data (constraint,
// bad value) rather than the connection, a timeout or the server being busy;
// only such rows are dropped, everything else is retried.
func rowError(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || len(pgErr.Code) < 2 {
		return false
	}
	switch pgErr.Code[:2] {
	case "08", "25", "40", "53", "57", "58": // connection, read-only (a replica during a switchover), rollback, resources, operator intervention/statement timeout, system
		return false
	}
	return true
}
