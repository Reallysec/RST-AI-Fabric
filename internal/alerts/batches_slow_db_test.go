// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package alerts

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// With a mail server that hangs, one evaluation stops after the first message;
// the others follow later, and no channel gets one twice.
func TestBatchAlertsSlowChannelDB(t *testing.T) {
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
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := st.DB.Exec(ctx, q, args...); err != nil {
			t.Fatal(q, err)
		}
	}
	clean := func() {
		exec(`DELETE FROM alert_events`)
		exec(`DELETE FROM alert_channels`)
		exec(`DELETE FROM batches`)
		exec(`DELETE FROM projects WHERE id='prj_slow'`)
	}
	clean()
	defer clean()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close() // hold the connection open, never write
		}
	}()
	var mu sync.Mutex
	var got []string
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var m struct{ Message string }
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		got = append(got, m.Message)
		mu.Unlock()
	}))
	defer hook.Close()
	for id, c := range map[string][2]string{"mail": {"email", "x@y.z"}, "hook": {"webhook", hook.URL}} {
		if err := st.CreateChannel(ctx, &store.AlertChannel{ID: id, Name: id, Type: c[0], Target: c[1], Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.CreateProject(ctx, &store.Project{ID: "prj_slow", Name: "p", BillingMode: "none"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"batch_a", "batch_b", "batch_c"} {
		exec(`INSERT INTO batches (id, project_id, key_id, endpoint, completion_window, input_file_id, output_ttl, created_at, expires_at, status, total, completed, failed, completed_at)
			VALUES ($1, 'prj_slow', 'key', '/v1/chat/completions', '24h', 'file', 60, now(), now(), 'completed', 1, 1, 0, now())`, id)
	}

	defer func(a, b time.Duration) { mailTimeout, batchAlertTime = a, b }(mailTimeout, batchAlertTime)
	mailTimeout, batchAlertTime = 300*time.Millisecond, 100*time.Millisecond
	e := NewEngine(st, nil, nil, func() SMTP {
		return SMTP{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, From: "a@b.c"}
	})
	rules := DefaultRules()
	rules.BatchEnded = true
	for i, want := range []int{1, 2, 3, 3} {
		e.checkBatches(ctx, rules, time.Now())
		if len(got) != want {
			t.Fatalf("%d messages after evaluation %d, want %d", len(got), i+1, want)
		}
	}
	all := strings.Join(got, "\n")
	for _, id := range []string{"batch_a", "batch_b", "batch_c"} {
		if strings.Count(all, id) != 1 {
			t.Errorf("%s announced %d times", id, strings.Count(all, id))
		}
	}
}
