// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/api"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"github.com/reallysec/rst-ai-fabric/internal/upgrade"
)

// pair is this gateway's part in an active/standby pair (ee/ha). Only the
// active one gets past startPair.
type pair interface {
	// Register adds the pair to the console API and its alerts.
	Register(ctx context.Context, srv *api.Server, mux *http.ServeMux)
	// Serve starts answering requests; the server listens already.
	Serve(http.Handler)
	Failed() <-chan error // the server stopped by itself
	// Serving is done once the active role is lost, by which requests are cut.
	Serving() context.Context
	Handover() <-chan struct{} // closed to switch over to the standby
	// AwaitDatabase keeps usage in memory until the database takes it.
	AwaitDatabase(stop context.Context, st *store.Store)
	// Release lets the standby take over at once. Nothing may be serving or
	// writing any more. Calling it again does nothing.
	Release()
	LimitExit() // what is left of stopping must not hang
}

// errHandedOver ends the process after a switch-over from the console. It exits
// with an error code, so that any restart policy brings it back as the standby.
var errHandedOver = errors.New("switched over to the standby, restarting as the new standby")

// pairDrain is how long in-flight requests may finish on a clean shutdown of the
// active instance: nobody serves new ones meanwhile, so it is shorter than
// without a standby.
const pairDrain = 10 * time.Second

// pairWanted reads RST_FABRIC_HA. "single" is for a lone gateway whose
// replacement may start before it has ended (the Helm chart): it goes through
// the same election where this edition has it and needs nothing otherwise.
func pairWanted() (bool, error) {
	v := strings.TrimSpace(os.Getenv("RST_FABRIC_HA"))
	if v == "" {
		return false, nil
	}
	if v == "single" {
		return startPair != nil, nil
	}
	on, err := strconv.ParseBool(v)
	if err != nil {
		return false, errors.New("RST_FABRIC_HA must be 1, 0 or single")
	}
	if on && startPair == nil {
		return false, errors.New("RST_FABRIC_HA=1 needs the enterprise edition; with this one run a single gateway without it")
	}
	return on, nil
}

// drained waits until no request handler is running, at most d.
func drained(inflight *atomic.Int64, d time.Duration) {
	for end := time.Now().Add(d); inflight.Load() > 0 && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
}

// endServing stops the HTTP server and the batch worker side by side, so that
// together they stay within the container's stop_grace_period. Requests that
// outlast drain are cut; when it returns, what they used has been handed to the
// usage recorder.
func endServing(srv *http.Server, inflight *atomic.Int64, drain time.Duration, stopBatches func()) {
	batches := make(chan struct{})
	go func() { defer close(batches); stopBatches() }()
	ctx, cancel := context.WithTimeout(context.Background(), drain)
	defer cancel()
	if srv.Shutdown(ctx) != nil {
		_ = srv.Close()
		drained(inflight, 2*time.Second)
	}
	<-batches
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	// The host updater tells the new version from the old one by this header.
	w.Header().Set(upgrade.VersionHeader, Version)
	_, _ = w.Write([]byte("ok"))
}

// readyz is for load balancers and keepalived: 200 only on the instance that
// serves traffic.
func readyz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok"))
}
