// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package alerts

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// TestFireRetriesFailedDelivery runs against a disposable PostgreSQL database:
// RST_FABRIC_TEST_DATABASE_URL=postgres://... go test ./internal/alerts -run FireRetries
func TestFireRetriesFailedDelivery(t *testing.T) {
	url := os.Getenv("RST_FABRIC_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RST_FABRIC_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, _ = st.DB.Exec(ctx, `DELETE FROM alert_events; DELETE FROM alert_channels`)

	var calls atomic.Int32
	var down atomic.Bool
	down.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	if err := st.CreateChannel(ctx, &store.AlertChannel{ID: "ch_test", Name: "hook", Type: "webhook", Target: srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: st, SMTP: func() SMTP { return SMTP{} }}
	fire := func() { e.Fire(ctx, "test_kind", "test_kind:dedupe", "t", "b", time.Now()) }

	fire()
	fire()
	if n := calls.Load(); n != 2 {
		t.Fatalf("failed delivery not retried: %d sends", n)
	}
	down.Store(false)
	fire()
	fire()
	if n := calls.Load(); n != 3 {
		t.Fatalf("delivered alert sent again: %d sends", n)
	}
}
