// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Batches under faults and next to interactive traffic. Harness:
// batch_db_test.go.

// chat sends an interactive request with one user message.
func (h *batchHarness) chat(key, prompt string) *httptest.ResponseRecorder {
	return h.do(key, "POST", "/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":"m","messages":[{"role":"user","content":%q}]}`, prompt)), "application/json")
}

// noCloud fails the test when a request was served by another model than m.
func (h *batchHarness) noCloud() {
	h.t.Helper()
	for len(h.g.Recorder.ch) > 0 {
		if l := <-h.g.Recorder.ch; l.Model != "m" || l.RouteNote != nil {
			h.t.Errorf("a line left its model: %s %v", l.Model, l.RouteNote)
		}
	}
}

// While nothing listens at the model's address, lines wait however long it
// takes: no attempt is used up, and the batch completes once the server is back.
func TestBatchWaitsOutAnOutageDB(t *testing.T) {
	h := newBatchHarness(t)
	var url string
	if err := h.st.DB.QueryRow(context.Background(), `SELECT url FROM model_upstreams WHERE id='ups_m'`).Scan(&url); err != nil {
		t.Fatal(err)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	h.exec(`UPDATE model_upstreams SET url=$1 WHERE id='ups_m'`, gone.URL+"/v1")
	h.start()
	id := h.submit("sk-a", chatLines(5)).ID
	refused := 0
	for end := time.Now().Add(20 * time.Second); refused <= 5*maxLineFailures; {
		if time.Now().After(end) {
			t.Fatalf("only %d attempts", refused)
		}
		select {
		case l := <-h.g.Recorder.ch:
			if l.StatusCode == 502 {
				refused++
			}
		case <-time.After(100 * time.Millisecond):
		}
	}
	h.exec(`UPDATE model_upstreams SET url=$1 WHERE id='ups_m'`, url)
	h.g.Catalog.Invalidate()
	if b := h.waitStatus(id, "completed"); b.RequestCounts != (batchCounts{5, 5, 0}) {
		t.Fatalf("%+v", b.RequestCounts)
	}
}

// A line that always breaks the model server does not hold up the others and
// is given up after maxLineFailures attempts.
func TestBatchPoisonLineDB(t *testing.T) {
	for _, bad := range []string{"r0", "r5"} {
		t.Run(bad, func(t *testing.T) {
			h := newBatchHarness(t)
			h.exec(`UPDATE api_keys SET max_concurrency=1 WHERE id='key_a'`)
			h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
				if p == bad {
					w.WriteHeader(503)
					return
				}
				if h.calls(bad) > 1 {
					t.Errorf("%s was retried before %s ran", bad, p)
				}
				echo(w, r, p)
			})
			h.start()
			b := h.waitStatus(h.submit("sk-a", chatLines(20)).ID, "completed")
			e := h.resultsOf(b.ErrorFileID)[bad]
			if b.RequestCounts != (batchCounts{20, 19, 1}) || e.Response == nil || e.Response.StatusCode != 502 || !strings.Contains(string(e.Response.Body), "upstream_unavailable") {
				t.Fatalf("%+v %+v", b.RequestCounts, e)
			}
			if n := h.calls(bad); n != maxLineFailures {
				t.Errorf("%d attempts, want %d", n, maxLineFailures)
			}
			h.noCloud()
		})
	}
}

// Rate limits are waited for however long they last.
func TestBatchRateLimitUsesNoAttemptsDB(t *testing.T) {
	h := newBatchHarness(t)
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		if h.calls(p) <= 2*maxLineFailures {
			w.WriteHeader(429)
			_, _ = io.WriteString(w, `{"error":{"message":"slow down","code":"rate_limit_exceeded"}}`)
			return
		}
		echo(w, r, p)
	})
	h.start()
	if b := h.waitStatus(h.submit("sk-a", chatLines(1)).ID, "completed"); b.RequestCounts.Completed != 1 {
		t.Fatalf("%+v", b.RequestCounts)
	}
}

// A line may generate longer than an interactive request may wait for its
// first byte, and a line that takes too long does not eject the upstream.
func TestBatchLongLineDB(t *testing.T) {
	shortHeaders := func(d time.Duration) *http.Transport {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.ResponseHeaderTimeout = d
		return tr
	}
	slow := func(h *batchHarness) {
		h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
			select {
			case <-time.After(400 * time.Millisecond):
			case <-r.Context().Done():
			}
			echo(w, r, p)
		})
	}
	healthy := func(h *batchHarness) bool {
		ok, _ := h.g.Balancer.Status("ups_m", time.Now())
		return ok
	}
	t.Run("finishes", func(t *testing.T) {
		h := newBatchHarness(t)
		slow(h)
		h.g.HTTP = &http.Client{Transport: shortHeaders(100 * time.Millisecond)}
		h.g.batch.http = newBatchClient(shortHeaders(100 * time.Millisecond)) // must raise the limit
		h.start()
		b := h.waitStatus(h.submit("sk-a", chatLines(2)).ID, "completed")
		if b.RequestCounts.Completed != 2 || len(h.seen) != 2 || !healthy(h) {
			t.Fatalf("%+v, %d calls, healthy %v", b.RequestCounts, len(h.seen), healthy(h))
		}
		if w := h.chat("sk-a", "hi"); w.Code != 502 || healthy(h) {
			t.Errorf("interactive header timeouts must still eject: %d, healthy %v", w.Code, healthy(h))
		}
	})
	t.Run("header timeout", func(t *testing.T) {
		h := newBatchHarness(t)
		slow(h)
		h.g.batch.http = &http.Client{Transport: shortHeaders(50 * time.Millisecond)}
		h.start()
		id := h.submit("sk-a", chatLines(1)).ID
		h.waitFor("a second attempt", func() bool { return h.calls("r0") >= 2 })
		if !healthy(h) {
			t.Error("a batch line's header timeout ejected the upstream")
		}
		if b := h.waitStatus(id, "completed"); b.RequestCounts.Failed != 1 || h.calls("r0") != maxLineFailures {
			t.Errorf("%+v after %d attempts", b.RequestCounts, h.calls("r0"))
		}
	})
	t.Run("time limit", func(t *testing.T) {
		h := newBatchHarness(t)
		slow(h)
		setVar(t, &batchLineTime, 100*time.Millisecond)
		h.start()
		b := h.waitStatus(h.submit("sk-a", chatLines(1)).ID, "completed")
		e := h.resultsOf(b.ErrorFileID)["r0"]
		if e.Error == nil || e.Error.Code != "request_timeout" || h.calls("r0") != 1 || !healthy(h) {
			t.Errorf("%+v, %d attempts, healthy %v", e, h.calls("r0"), healthy(h))
		}
	})
}

// With long lines on the model, interactive requests are answered by it at
// once, not refused and not sent to the fallback model.
func TestBatchLeavesRoomForInteractiveDB(t *testing.T) {
	h := newBatchHarness(t)
	h.configure(BatchConfig{Enabled: true, Concurrency: 8})
	release := make(chan struct{})
	var lines, most atomic.Int32
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		if strings.HasPrefix(p, "r") {
			n := lines.Add(1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			defer lines.Add(-1)
			if h.calls("r5") > 0 { // the first lines end at once, so the batch speeds up
				select {
				case <-release:
				case <-r.Context().Done():
				}
			}
		}
		echo(w, r, p)
	})
	h.start()
	id := h.submit("sk-a", chatLines(16)).ID
	h.waitFor("three lines in flight", func() bool { return lines.Load() == 3 }) // of the model's four slots
	time.Sleep(200 * time.Millisecond)
	for i := range 5 {
		if w := h.chat("sk-a", fmt.Sprintf("hello %d", i)); w.Code != 200 {
			t.Errorf("interactive request: %d %s", w.Code, w.Body)
		}
	}
	close(release)
	if b := h.waitStatus(id, "completed"); b.RequestCounts.Completed != 16 {
		t.Errorf("%+v", b.RequestCounts)
	}
	if n := most.Load(); n != 3 {
		t.Errorf("%d lines at once, want 3", n)
	}
	h.noCloud()
}

// A line waiting for a busy model gives its worker slot to other batches.
func TestBatchBusyModelDoesNotBlockOthersDB(t *testing.T) {
	h := newBatchHarness(t)
	h.configure(BatchConfig{Enabled: true, Concurrency: 1})
	h.g.QueueTimeout = 30 * time.Second
	for range 4 {
		if _, _, err := h.g.Scheduler.Acquire(t.Context(), "mdl_m", 4, PriorityValue("normal"), time.Second); err != nil {
			t.Fatal(err)
		}
	}
	h.start()
	busy := h.submit("sk-a", chatLines(3)).ID
	h.waitStatus(busy, "in_progress")
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	h.waitStatus(h.submit("sk-a", strings.ReplaceAll(chatLines(10), `"model":"m"`, `"model":"cloud"`)).ID, "completed")
	if d := time.Since(start); d > 8*time.Second {
		t.Errorf("a batch for an idle model took %s", d)
	}
	if b := h.batch("sk-a", busy); b.RequestCounts.Completed+b.RequestCounts.Failed != 0 {
		t.Errorf("busy model: %+v", b.RequestCounts)
	}
}

// Money held by lines in flight is waited for; a balance that is used up is
// final.
func TestBatchPrepaidBalanceDB(t *testing.T) {
	h := newBatchHarness(t)
	h.exec(`UPDATE projects SET billing_mode='prepaid', balance=1 WHERE id='prj_a'`)
	h.exec(`UPDATE models SET output_price=2000 WHERE id='mdl_m'`) // a line reserves 2.05 and costs 0.006
	h.g.Catalog.Invalidate()
	h.g.Wallet = &fakeWallet{balance: 1}
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		time.Sleep(30 * time.Millisecond)
		echo(w, r, p)
	})
	h.start()
	b := h.waitStatus(h.submit("sk-a", chatLines(15)).ID, "completed")
	if b.RequestCounts != (batchCounts{15, 15, 0}) {
		t.Fatalf("balance only held: %+v", b.RequestCounts)
	}
	h.g.Wallet.Spend("prj_a", 5)
	b = h.waitStatus(h.submit("sk-a", chatLines(3)).ID, "completed")
	if e := h.resultsOf(b.ErrorFileID)["r1"]; b.RequestCounts.Failed != 3 || e.Response.StatusCode != 402 || !strings.Contains(string(e.Response.Body), `"insufficient_balance"`) {
		t.Fatalf("balance used up: %+v %+v", b.RequestCounts, e)
	}
}

// Without the moderation service a generated reply is not generated again,
// while a request that was not sent yet waits for the service.
func TestBatchModerationUnavailableDB(t *testing.T) {
	var down atomic.Bool
	mod := newModServer(t, func(w http.ResponseWriter, _ modCall) {
		if down.Load() {
			w.WriteHeader(500)
			return
		}
		_, _ = io.WriteString(w, `{"allowed":true}`)
	})
	h := newBatchHarness(t)
	cfg := moderated(mod.URL, "block")
	cfg.Moderation.Input = false
	h.g.SetSafety(cfg)
	down.Store(true)
	h.start()
	b := h.waitStatus(h.submit("sk-a", chatLines(2)).ID, "completed")
	e := h.resultsOf(b.ErrorFileID)["r0"]
	if b.RequestCounts.Failed != 2 || e.Response == nil || e.Response.StatusCode != 503 || !strings.Contains(string(e.Response.Body), "moderation_unavailable") {
		t.Fatalf("reply: %+v %+v", b.RequestCounts, e)
	}
	if len(h.seen) != 2 {
		t.Errorf("2 replies generated %d times", len(h.seen))
	}

	cfg = moderated(mod.URL, "block")
	cfg.Moderation.Output = false
	h.g.SetSafety(cfg)
	id := h.submit("sk-a", chatLines(2)).ID
	h.waitStatus(id, "in_progress")
	time.Sleep(200 * time.Millisecond)
	if len(h.seen) != 2 {
		t.Error("an unscreened request reached the model")
	}
	down.Store(false)
	if b := h.waitStatus(id, "completed"); b.RequestCounts.Completed != 2 {
		t.Errorf("request: %+v", b.RequestCounts)
	}
}

// Results count towards the project's storage. When it is full the batch
// fails with its finished results, and no new one is accepted.
func TestBatchStorageFullDB(t *testing.T) {
	h := newBatchHarness(t)
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		if p == "r3" {
			h.exec(`UPDATE batch_files SET bytes=$1 WHERE purpose='batch'`, int64(maxBatchProjectBytes))
		}
		echo(w, r, p)
	})
	h.exec(`UPDATE api_keys SET max_concurrency=1 WHERE id='key_a'`)
	h.start()
	in := h.submit("sk-a", chatLines(10))
	b := h.waitStatus(in.ID, "failed")
	out, errs := h.resultsOf(b.OutputFileID), h.resultsOf(b.ErrorFileID)
	if b.Errors == nil || len(b.Errors.Data) != 1 || b.Errors.Data[0].Code != "file_storage_full" || b.RequestCounts != (batchCounts{10, 3, 7}) ||
		len(out) != 3 || len(errs) != 7 || errs["r3"].Error == nil || errs["r9"].Error.Code != "file_storage_full" {
		t.Fatalf("%+v %+v, %d results, %d errors", b, b.Errors, len(out), len(errs))
	}
	if h.calls("r4") != 0 {
		t.Error("lines ran on after the storage was full")
	}
	w := h.do("sk-a", "POST", "/v1/batches", strings.NewReader(`{"input_file_id":"`+in.InputFileID+`","endpoint":"/v1/chat/completions","completion_window":"24h"}`), "")
	if w.Code != 413 || errorCodeOf(w) != "file_storage_full" {
		t.Errorf("new batch with full storage: %d %s", w.Code, w.Body)
	}
}

// Batch lines never run on another model: not when every upstream answers
// 5xx, not for a 500, not for a context that is too long.
func TestBatchNeverFallsBackDB(t *testing.T) {
	const tooLong = `{"error":{"message":"This model's maximum context length is 10 tokens","code":400}}`
	for _, c := range []struct {
		name, sql  string
		status     int
		body, want string
	}{
		{"three upstreams 503", `INSERT INTO model_upstreams (id, model_id, position, url, upstream_model, provider)
			SELECT 'ups_m' || n, model_id, n, url, upstream_model, provider FROM model_upstreams, generate_series(2, 3) n WHERE id='ups_m'`, 503, `{"error":{"message":"down"}}`, "down"},
		{"one upstream 500", ``, 500, `{"error":{"message":"broken"}}`, "broken"},
		{"context error", `UPDATE models SET long_context_model='cloud' WHERE id='mdl_m'`, 400, tooLong, "maximum context length"},
		{"known to be too long", `UPDATE models SET long_context_model='cloud', context_window=5 WHERE id='mdl_m'`, 400, tooLong, "maximum context length"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newBatchHarness(t)
			if c.sql != "" {
				h.exec(c.sql)
				h.g.Catalog.Invalidate()
			}
			h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			h.start()
			b := h.waitStatus(h.submit("sk-a", chatLines(1)).ID, "completed")
			e := h.resultsOf(b.ErrorFileID)["r0"]
			if e.Response == nil || e.Response.StatusCode != c.status || !strings.Contains(string(e.Response.Body), c.want) {
				t.Errorf("%+v", e)
			}
			if c.status != 503 && len(h.seen) != 1 {
				t.Errorf("%d calls for a final error", len(h.seen))
			}
			h.noCloud()
		})
	}
}

// One project cannot take every upload slot, and a stalled upload loses its.
func TestBatchUploadSlotsDB(t *testing.T) {
	h := newBatchHarness(t)
	setVar(t, &batchUploadIdle, 300*time.Millisecond)
	srv := httptest.NewServer(h.mux)
	defer srv.Close()
	const boundary = "xx"
	head := "--xx\r\nContent-Disposition: form-data; name=\"purpose\"\r\n\r\nbatch\r\n--xx\r\nContent-Disposition: form-data; name=\"file\"; filename=\"f\"\r\n\r\n"
	tail := "\r\n--xx--\r\n"
	post := func(key string, body io.Reader) int {
		req, _ := http.NewRequest("POST", srv.URL+"/v1/files", body)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0 // the server closed the connection
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	uploads := func() int {
		h.g.batch.mu.Lock()
		defer h.g.batch.mu.Unlock()
		return h.g.batch.uploads["prj_a"]
	}
	var wg sync.WaitGroup
	var slow atomic.Int32
	// One upload stalls; the other keeps sending, slower than the limit allows in all.
	stalled, stalledW := io.Pipe()
	steady, steadyW := io.Pipe()
	defer stalledW.Close()
	wg.Add(1)
	go func() { defer wg.Done(); slow.Store(int32(post("sk-a", steady))) }()
	go post("sk-a", stalled)
	go func() { _, _ = io.WriteString(stalledW, head+`{"custom`) }()
	_, _ = io.WriteString(steadyW, head)
	h.waitFor("two uploads", func() bool { return uploads() == 2 })
	if code := post("sk-a2", strings.NewReader(head+chatLine("a")+tail)); code != 429 {
		t.Errorf("third upload of the project: %d", code)
	}
	if code := post("sk-b", strings.NewReader(head+chatLine("b")+tail)); code != 200 {
		t.Errorf("upload of another project: %d", code)
	}
	for i := range 10 {
		_, _ = io.WriteString(steadyW, chatLine(fmt.Sprint(i))+"\n")
		time.Sleep(100 * time.Millisecond)
	}
	if n := uploads(); n != 1 {
		t.Errorf("%d uploads, the stalled one should have ended", n)
	}
	_, _ = io.WriteString(steadyW, tail)
	steadyW.Close()
	wg.Wait()
	if slow.Load() != 200 || uploads() != 0 {
		t.Errorf("slow but steady upload: %d, %d left", slow.Load(), uploads())
	}
}

// Lines are answered from the response cache but never fill it.
func TestBatchReadsCacheOnlyDB(t *testing.T) {
	h := newBatchHarness(t)
	h.exec(`UPDATE models SET cache_mode='exact', cache_ttl=3600 WHERE id='mdl_m'`)
	h.g.Catalog.Invalidate()
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"object":"chat.completion","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":%q}}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`, p)
	})
	h.chat("sk-a", "r0")
	h.start()
	if b := h.waitStatus(h.submit("sk-a", chatLines(2)).ID, "completed"); b.RequestCounts.Completed != 2 {
		t.Fatalf("%+v", b.RequestCounts)
	}
	if h.calls("r0") != 1 {
		t.Error("the cached answer was not used")
	}
	if w := h.chat("sk-a", "r1"); w.Header().Get(cacheHeader) != cacheMiss || h.calls("r1") != 2 {
		t.Errorf("a line's answer was cached: %s", w.Header().Get(cacheHeader))
	}
}

// Once stop is called the line in flight finishes and no other starts.
func TestBatchStopStartsNoLineDB(t *testing.T) {
	h := newBatchHarness(t)
	h.exec(`UPDATE api_keys SET max_concurrency=1 WHERE id='key_a'`)
	stopped := make(chan struct{})
	var stop func()
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		if p == "r3" {
			go func() { stop(); close(stopped) }()
			time.Sleep(200 * time.Millisecond)
		}
		echo(w, r, p)
	})
	stop = h.start()
	id := h.submit("sk-a", chatLines(8)).ID
	<-stopped
	if b := h.batch("sk-a", id); b.RequestCounts.Completed != 4 || len(h.seen) != 4 {
		t.Errorf("%+v, %d lines started", b.RequestCounts, len(h.seen))
	}
}
