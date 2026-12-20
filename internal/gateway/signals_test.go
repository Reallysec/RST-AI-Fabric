// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSignals(t *testing.T) {
	now := time.Now()
	const limit = 2 * time.Second
	fill := func(s *Signals, fast, slow int, at time.Time) {
		for range fast {
			s.ObserveTTFT("m", 100*time.Millisecond, at)
		}
		for range slow {
			s.ObserveTTFT("m", 5*time.Second, at)
		}
	}
	for _, x := range []struct {
		name        string
		fast, slow  int
		at, since   time.Time
		valid, over bool
	}{
		{"one long prompt", 9, 1, now, time.Time{}, true, false},
		{"a few long prompts", 8, 2, now, time.Time{}, true, false},
		{"slow model", 5, 5, now, time.Time{}, true, true},
		{"too few requests", 0, 9, now, time.Time{}, false, false},
		{"old", 0, 50, now.Add(-2 * time.Minute), time.Time{}, false, false},
		{"burst that is over", 0, 50, now.Add(-30 * time.Second), time.Time{}, true, false},
		{"before the last replica joined", 0, 50, now.Add(-10 * time.Second), now.Add(-5 * time.Second), false, false},
	} {
		var s Signals
		fill(&s, x.fast, x.slow, x.at)
		if got := s.TTFT("m", limit, x.since, now); got.Valid != x.valid || got.Over != x.over {
			t.Errorf("%s: %+v", x.name, got)
		}
		if got := s.TTFT("m", 0, x.since, now); got.Over {
			t.Errorf("%s: over although no limit is set", x.name)
		}
		if got := s.Queue("m", limit, x.since, now); got.Samples != 0 {
			t.Errorf("%s: seen as queue wait", x.name)
		}
	}

	var s Signals
	fill(&s, 3*signalKeep, 0, now)
	if n := len(s.ttft["m"]); n != signalKeep {
		t.Errorf("%d samples kept", n)
	}
}

// The proxy feeds both signals, except for batch lines.
func TestSignalsFromRequests(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		time.Sleep(5 * time.Millisecond)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"a\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer up.Close()
	g, h := obsGateway(t, up.URL, nil)
	send := func() {
		for range signalMin {
			if w := post(h, "/v1/chat/completions", `{"model":"q","stream":true,"messages":[{"role":"user","content":"hi"}]}`, nil); w.Code != 200 {
				t.Fatal(w.Code, w.Body)
			}
		}
	}
	key := g.Catalog.keys[HashKey(testKey)].key
	key.Priority = priorityBatch
	send()
	if q, f := g.Signals.Queue("m1", 0, time.Time{}, time.Now()), g.Signals.TTFT("m1", 0, time.Time{}, time.Now()); q.Samples+f.Samples != 0 {
		t.Fatalf("batch lines counted: %+v %+v", q, f)
	}
	key.Priority = "normal"
	send()
	q, f := g.Signals.Queue("m1", 0, time.Time{}, time.Now()), g.Signals.TTFT("m1", 0, time.Time{}, time.Now())
	if !q.Valid || q.P75 > time.Second || !f.Valid || f.P75 < 5*time.Millisecond || f.P75 > 10*time.Second {
		t.Fatalf("queue %+v, first token %+v", q, f)
	}
}
