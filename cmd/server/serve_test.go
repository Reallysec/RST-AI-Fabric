// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestPairWanted(t *testing.T) {
	old := startPair
	defer func() { startPair = old }()
	type want struct{ on, err bool }
	check := func(edition string, values map[string]want) {
		t.Helper()
		for v, w := range values {
			t.Setenv("RST_FABRIC_HA", v)
			if on, err := pairWanted(); on != w.on || (err != nil) != w.err {
				t.Errorf("%s, RST_FABRIC_HA=%q: %v, %v", edition, v, on, err)
			}
		}
	}
	startPair = func(context.Context, string, *http.Server) (pair, error) { return nil, nil }
	check("enterprise", map[string]want{"": {}, "0": {}, "1": {on: true}, "true": {on: true}, "single": {on: true}, "yes please": {err: true}})
	// Two community gateways must not serve side by side.
	startPair = nil
	check("community", map[string]want{"": {}, "0": {}, "single": {}, "1": {err: true}, "yes please": {err: true}})
}

// Requests and batch lines end side by side, and a request that outlasts its
// time is cut and has ended before usage is flushed.
func TestEndServing(t *testing.T) {
	var inflight atomic.Int64
	started, ended := make(chan struct{}), make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inflight.Add(1)
		defer inflight.Add(-1)
		close(started)
		<-r.Context().Done()
		time.Sleep(100 * time.Millisecond) // e.g. metering
		close(ended)
	}))
	defer ts.Close()
	go func() {
		if resp, err := http.Get(ts.URL); err == nil {
			resp.Body.Close()
		}
	}()
	<-started
	const drain = 500 * time.Millisecond
	begin := time.Now()
	var batchesAt time.Duration
	batchesDone := false
	endServing(ts.Config, &inflight, drain, func() {
		batchesAt = time.Since(begin)
		time.Sleep(2 * drain)
		batchesDone = true
	})
	if batchesAt >= drain || !batchesDone {
		t.Errorf("batch worker stopped after %s, done %v; want it to stop next to the requests", batchesAt, batchesDone)
	}
	select {
	case <-ended:
	default:
		t.Error("returned while a request was still running")
	}
	if d := time.Since(begin); d > 3*drain {
		t.Errorf("took %s", d)
	}
}
