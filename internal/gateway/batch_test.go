// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBatchWindowOpen(t *testing.T) {
	at := func(clock string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", "2026-12-10 "+clock, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		start, end, clock string
		open              bool
	}{
		{"", "", "12:00", true},
		{"22:00", "08:00", "21:59", false},
		{"22:00", "08:00", "22:00", true},
		{"22:00", "08:00", "03:00", true},
		{"22:00", "08:00", "08:00", false},
		{"01:00", "05:30", "05:29", true},
		{"01:00", "05:30", "00:30", false},
	} {
		cfg := BatchConfig{Enabled: true, WindowStart: c.start, WindowEnd: c.end}
		if got := cfg.open(at(c.clock)); got != c.open {
			t.Errorf("%s-%s at %s: open = %v", c.start, c.end, c.clock, got)
		}
		cfg.Enabled = false
		if cfg.open(at(c.clock)) {
			t.Error("open while disabled")
		}
	}
	for _, w := range [][2]string{{"22:00", ""}, {"8:00", "09:00"}, {"24:00", "08:00"}, {"08:00", "08:00"}} {
		if (BatchConfig{WindowStart: w[0], WindowEnd: w[1]}).ValidWindow() {
			t.Errorf("window %v accepted", w)
		}
	}
}

// Batch lines get a model slot only after every waiting request of a key,
// low priority included.
func TestBatchPriorityIsLowest(t *testing.T) {
	s := NewScheduler()
	release, _, err := s.Acquire(context.Background(), "m", 1, PriorityValue("normal"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 2)
	for i, p := range []string{priorityBatch, "low"} {
		go func() {
			rel, _, err := s.Acquire(context.Background(), "m", 1, PriorityValue(p), 5*time.Second)
			if err != nil {
				t.Error(err)
				return
			}
			order <- p
			rel()
		}()
		for s.Queued("m") != i+1 {
			time.Sleep(time.Millisecond)
		}
	}
	release()
	if first := <-order; first != "low" {
		t.Errorf("%s ran first", first)
	}
}

func TestBatchLineState(t *testing.T) {
	for _, c := range []struct {
		status int
		code   string
		want   lineState
	}{
		{429, "model_busy", lineWait}, {429, "rate_limit_rpm", lineWait}, {429, "rate_limit_exceeded", lineWait}, {500, "internal", lineWait},
		{503, "moderation_unavailable", lineWait},
		{502, "upstream_unavailable", lineFailed}, {503, "", lineFailed}, {504, "", lineFailed}, {499, "client_closed", lineFailed},
		{429, "insufficient_quota", lineDone}, {429, "budget_exceeded", lineDone}, {402, "insufficient_balance", lineDone},
		{401, "key_disabled", lineDone}, {400, "content_blocked", lineDone}, {500, "upstream_error", lineDone}, {200, "", lineDone},
	} {
		r := &batchRecorder{header: http.Header{}, req: &request{reached: true}}
		writeError(r, false, c.status, "t", c.code, "m")
		if got := r.state(); got != c.want {
			t.Errorf("%d %s: state %v, want %v", c.status, c.code, got, c.want)
		}
	}
	r := &batchRecorder{header: http.Header{}, req: &request{}}
	writeError(r, false, 502, "t", "upstream_unavailable", "m")
	if got := r.state(); got != lineWait {
		t.Errorf("no upstream could be connected to: state %v, want %v", got, lineWait)
	}
}

// Batch lines leave a quarter of a model's slots, at least one, to
// interactive requests, on arrival and when a slot is handed over.
func TestBatchLeavesSlots(t *testing.T) {
	ctx, batch, normal := context.Background(), PriorityValue(priorityBatch), PriorityValue("normal")
	for _, c := range []struct{ cap, batch int }{{1, 1}, {2, 1}, {3, 2}, {4, 3}, {8, 6}} {
		s := NewScheduler()
		n := 0
		for ; ; n++ {
			if _, _, err := s.Acquire(ctx, "m", c.cap, batch, time.Millisecond); err != nil {
				break
			}
		}
		if n != c.batch {
			t.Errorf("cap %d: %d batch lines at once, want %d", c.cap, n, c.batch)
		}
	}

	// Two interactive requests hold a model with two slots; a line waits.
	s := NewScheduler()
	rel1, _, _ := s.Acquire(ctx, "m", 2, normal, time.Second)
	rel2, _, _ := s.Acquire(ctx, "m", 2, normal, time.Second)
	got := make(chan func(), 1)
	go func() {
		rel, _, err := s.Acquire(ctx, "m", 2, batch, 5*time.Second)
		if err != nil {
			t.Error(err)
		}
		got <- rel
	}()
	for s.Queued("m") != 1 {
		time.Sleep(time.Millisecond)
	}
	rel1()
	select {
	case <-got:
		t.Fatal("the line took the slot kept free")
	case <-time.After(50 * time.Millisecond):
	}
	// The waiting line does not hold up an interactive request.
	rel3, queued, err := s.Acquire(ctx, "m", 2, normal, 50*time.Millisecond)
	if err != nil || queued != 0 {
		t.Fatalf("interactive request behind a waiting line: queued %s, %v", queued, err)
	}
	rel3()
	rel2()
	select {
	case rel := <-got: // idle: the line runs
		rel()
	case <-time.After(time.Second):
		t.Fatal("the line never ran")
	}

	// A single slot goes to a waiting interactive request first, then to the line.
	rel1, _, _ = s.Acquire(ctx, "one", 1, normal, time.Second)
	go func() {
		rel, _, _ := s.Acquire(ctx, "one", 1, batch, 5*time.Second)
		got <- rel
	}()
	for s.Queued("one") != 1 {
		time.Sleep(time.Millisecond)
	}
	rel1()
	select {
	case rel := <-got:
		rel()
	case <-time.After(time.Second):
		t.Fatal("the line never got the single slot")
	}
}

func TestBatchMethodNotAllowed(t *testing.T) {
	mux := http.NewServeMux()
	(&Gateway{}).Register(mux)
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{"PUT", "/v1/files", 405}, {"PATCH", "/v1/files/file-1", 405}, {"POST", "/v1/files/file-1/content", 405},
		{"DELETE", "/v1/batches", 405}, {"DELETE", "/v1/batches/batch_1", 405}, {"GET", "/v1/batches/batch_1/cancel", 405},
		{"GET", "/v1/files/file-1/other", 404}, {"GET", "/v1/batches", 404}, // 404: off by default
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if w.Code != c.status {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
}
