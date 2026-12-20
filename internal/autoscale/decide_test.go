// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package autoscale

import (
	"slices"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func cfg(min, max int) store.AutoscaleConfig {
	return store.AutoscaleConfig{Enabled: true, MinReplicas: min, MaxReplicas: max, ScaleUpLoad: 10, ScaleUpSeconds: 60, ScaleDownSeconds: 300}
}

func active(id string, load int) Replica {
	return Replica{ID: id, State: store.ReplicaActive, Healthy: true, Load: load}
}

func (a Action) is(kind, replica, reason string) bool {
	return a.Kind == kind && a.Replica == replica && a.Reason == reason
}

func stopped(id string) Replica {
	return Replica{ID: id, State: store.ReplicaStopped, Startable: true}
}

// run evaluates in every 5s for d and returns the first action and when it came.
func run(in Input, mem *Memory, from time.Time, d time.Duration) (Action, time.Duration, Status) {
	var st Status
	for e := time.Duration(0); e <= d; e += 5 * time.Second {
		in.Now = from.Add(e)
		acts, s := Decide(in, mem)
		st = s
		if len(acts) > 0 {
			return acts[0], e, s
		}
	}
	return Action{}, 0, st
}

func TestScaleUpNeedsSustainedPressure(t *testing.T) {
	in := Input{Cfg: cfg(1, 3), Replicas: []Replica{active("a", 10), stopped("b"), stopped("c")}}
	act, after, _ := run(in, &Memory{}, t0, 5*time.Minute)
	if !act.is(ActStart, "b", ReasonLoad) || after != time.Minute {
		t.Fatalf("got %+v after %v", act, after)
	}

	in.Replicas[0].Load = 9
	if act, _, _ := run(in, &Memory{}, t0, 5*time.Minute); act.Kind != "" {
		t.Fatalf("below the threshold: %+v", act)
	}

	// A long gap between evaluations is not sustained pressure.
	in.Replicas[0].Load = 10
	mem := &Memory{}
	for i := range 3 {
		in.Now = t0.Add(time.Duration(i) * time.Hour)
		if acts, _ := Decide(in, mem); len(acts) > 0 {
			t.Fatalf("gap counted as pressure: %+v", acts)
		}
	}
}

func TestKVCachePressure(t *testing.T) {
	a := active("a", 2)
	a.KV = 0.95
	act, _, _ := run(Input{Cfg: cfg(1, 2), Replicas: []Replica{a, stopped("b")}}, &Memory{}, t0, 2*time.Minute)
	if !act.is(ActStart, "b", ReasonKVCache) {
		t.Fatalf("got %+v", act)
	}
}

// vLLM takes minutes to load: a starting replica answers the pressure, and
// once it serves the load has to last again before the next start.
func TestStartingReplicaCounts(t *testing.T) {
	mem := &Memory{}
	in := Input{Cfg: cfg(1, 3), Replicas: []Replica{active("a", 50), {ID: "b", State: store.ReplicaStarting}, stopped("c")}}
	if act, _, st := run(in, mem, t0, 20*time.Minute); act.Kind != "" || st.Starting != 1 {
		t.Fatalf("started another one for the same pressure: %+v %+v", act, st)
	}
	in.Replicas[1].Ready = true
	if act, _, _ := run(in, mem, t0.Add(20*time.Minute), 0); !act.is(ActReady, "b", ReasonReady) {
		t.Fatalf("got %+v", act)
	}
	in.Replicas[1] = active("b", 50)
	act, after, _ := run(in, mem, t0.Add(20*time.Minute+5*time.Second), 5*time.Minute)
	if !act.is(ActStart, "c", ReasonLoad) || after < 55*time.Second {
		t.Fatalf("got %+v after %v", act, after)
	}
}

func TestScaleDown(t *testing.T) {
	in := Input{Cfg: cfg(1, 3), Replicas: []Replica{active("a", 3), active("b", 1), active("c", 2)}}
	mem := &Memory{}
	act, after, _ := run(in, mem, t0, time.Hour)
	if !act.is(ActDrain, "b", ReasonIdle) || after != 5*time.Minute {
		t.Fatalf("got %+v after %v", act, after)
	}

	// One at a time: nothing more while b drains, and the idle time starts over.
	in.Replicas[1] = Replica{ID: "b", State: store.ReplicaDraining, Load: 1, Since: t0.Add(after)}
	if act, _, _ := run(in, mem, t0.Add(after), 20*time.Minute); act.Kind != "" {
		t.Fatalf("during a drain: %+v", act)
	}
	in.Replicas[1].Drained = true
	if act, _, _ := run(in, mem, t0.Add(25*time.Minute), 0); !act.is(ActStop, "b", ReasonDrained) {
		t.Fatalf("got %+v", act)
	}
	in.Replicas[1] = stopped("b")
	if act, after, _ := run(in, mem, t0.Add(26*time.Minute), time.Hour); act.Kind != ActDrain || after != 5*time.Minute {
		t.Fatalf("got %+v after %v", act, after)
	}

	// Never below the minimum.
	in = Input{Cfg: cfg(2, 3), Replicas: []Replica{active("a", 0), active("b", 0), stopped("c")}}
	if act, _, _ := run(in, &Memory{}, t0, time.Hour); act.Kind != "" {
		t.Fatalf("below the minimum: %+v", act)
	}
	// Not if the rest would be back near the threshold, or requests are queued.
	in = Input{Cfg: cfg(1, 2), Replicas: []Replica{active("a", 3), active("b", 3)}}
	if act, _, _ := run(in, &Memory{}, t0, time.Hour); act.Kind != "" {
		t.Fatalf("would overload the rest: %+v", act)
	}
	in = Input{Cfg: cfg(1, 2), MaxConcurrency: 2, Queued: 3, Replicas: []Replica{active("a", 1), active("b", 1)}}
	if act, _, _ := run(in, &Memory{}, t0, time.Hour); act.Kind != "" {
		t.Fatalf("with a queue: %+v", act)
	}
	// Not while another replica is in trouble: the healthy one may be needed.
	in = Input{Cfg: cfg(1, 2), Replicas: []Replica{active("a", 0), {ID: "b", State: store.ReplicaActive}}}
	if act, _, _ := run(in, &Memory{}, t0, time.Hour); act.Kind != "" {
		t.Fatalf("with an unhealthy replica: %+v", act)
	}
}

func TestDrainIsBoundedAndReversible(t *testing.T) {
	drain := Replica{ID: "b", State: store.ReplicaDraining, Load: 1, Since: t0}
	in := Input{Cfg: cfg(1, 2), Replicas: []Replica{active("a", 1), drain}}
	act, after, _ := run(in, &Memory{}, t0, time.Hour)
	if !act.is(ActRestore, "b", ReasonDrainTimeout) || after != drainTimeout {
		t.Fatalf("stuck request: %+v after %v", act, after)
	}
	// Load is back: the draining replica is the quickest capacity, even if it is already empty.
	in.Replicas[0].Load, in.Replicas[1].Drained = 12, true
	if act, after, _ := run(in, &Memory{}, t0, time.Hour); !act.is(ActRestore, "b", ReasonLoad) || after != 0 {
		t.Fatalf("load is back: %+v after %v", act, after)
	}
	// The other replica was lost: the minimum comes first.
	in.Replicas[0] = Replica{ID: "a", State: store.ReplicaActive, Lost: true}
	if act, _, _ := run(in, &Memory{}, t0, 0); !act.is(ActRestore, "b", ReasonBelowMin) {
		t.Fatalf("below the minimum: %+v", act)
	}
}

func TestReplaceLostAndFailed(t *testing.T) {
	lost := Replica{ID: "a", State: store.ReplicaActive, Lost: true}
	offline := Replica{ID: "b", State: store.ReplicaStopped}
	failedOnce := stopped("c")
	failedOnce.Failures = 1
	in := Input{Cfg: cfg(1, 2), Replicas: []Replica{lost, offline, failedOnce, stopped("d")}}
	if act, _, _ := run(in, &Memory{}, t0, 0); !act.is(ActStart, "d", ReasonBelowMin) {
		t.Fatalf("got %+v", act)
	}
	in.Replicas = []Replica{lost, offline}
	if act, _, st := run(in, &Memory{}, t0, time.Hour); act.Kind != "" || st.Note != NoteNoReplica {
		t.Fatalf("got %+v %+v", act, st)
	}
	in.Replicas = []Replica{active("a", 0), {ID: "b", State: store.ReplicaStarting, Failed: ReasonStartError}}
	if act, _, _ := run(in, &Memory{}, t0, 0); !act.is(ActFail, "b", ReasonStartError) {
		t.Fatalf("got %+v", act)
	}
	// The lost replica came back after its replacement started.
	in = Input{Cfg: cfg(1, 1), Replicas: []Replica{active("a", 0), active("b", 4)}}
	if act, _, _ := run(in, &Memory{}, t0, 0); !act.is(ActDrain, "a", ReasonAboveMax) {
		t.Fatalf("got %+v", act)
	}
}

// With nothing serving, a start that only looks failed from here goes on and
// another one is started next to it.
func TestLastStartIsNotGivenUp(t *testing.T) {
	for _, why := range []string{ReasonNodeOffline, ReasonStartTimeout} {
		slow := Replica{ID: "a", State: store.ReplicaStarting, Failed: why}
		in := Input{Cfg: cfg(1, 2), Replicas: []Replica{slow, stopped("b")}}
		if act, _, _ := run(in, &Memory{}, t0, 0); !act.is(ActStart, "b", ReasonBelowMin) {
			t.Fatalf("%s: %+v", why, act)
		}
		in.Replicas = []Replica{slow}
		if act, _, st := run(in, &Memory{}, t0, time.Hour); act.Kind != "" || st.Note != NoteNoReplica {
			t.Fatalf("%s: %+v %+v", why, act, st)
		}
		in.Replicas = []Replica{slow, active("b", 0)}
		if act, _, _ := run(in, &Memory{}, t0, 0); !act.is(ActFail, "a", why) {
			t.Fatalf("%s: %+v", why, act)
		}
	}
}

func TestManualReplicasAreLeftAlone(t *testing.T) {
	up, down := active("a", 0), stopped("c")
	up.Manual, down.Manual = true, true
	in := Input{Cfg: cfg(1, 3), Replicas: []Replica{up, active("b", 4), down}}
	if act, _, _ := run(in, &Memory{}, t0, time.Hour); !act.is(ActDrain, "b", ReasonIdle) {
		t.Fatalf("got %+v", act)
	}
	in.Replicas = []Replica{active("b", 40), down}
	if act, _, st := run(in, &Memory{}, t0, time.Hour); act.Kind != "" || st.Note != NoteNoReplica {
		t.Fatalf("started a deployment an admin stopped: %+v %+v", act, st)
	}
	// A manual start that fails is the admin's, and does not block scaling.
	in.Replicas = []Replica{active("b", 40), {ID: "c", State: store.ReplicaStarting, Manual: true, Failed: ReasonStartError}, stopped("d")}
	if act, _, _ := run(in, &Memory{}, t0, time.Hour); !act.is(ActStart, "d", ReasonLoad) {
		t.Fatalf("got %+v", act)
	}
}

// Requests the model's concurrency cap holds back would not reach another
// replica either.
func TestConcurrencyCap(t *testing.T) {
	in := Input{Cfg: cfg(1, 4), MaxConcurrency: 16, Queued: 100, Replicas: []Replica{active("a", 16), stopped("b"), stopped("c")}}
	if act, _, _ := run(in, &Memory{}, t0, time.Hour); !act.is(ActStart, "b", ReasonLoad) {
		t.Fatalf("got %+v", act)
	}
	in.Replicas = []Replica{active("a", 8), active("b", 8), stopped("c")}
	if act, _, st := run(in, &Memory{}, t0, time.Hour); act.Kind != "" || st.Note != NoteCap {
		t.Fatalf("a third replica gets no request under the cap: %+v %+v", act, st)
	}
	in.MaxConcurrency = 0
	if act, _, _ := run(in, &Memory{}, t0, time.Hour); act.Kind != ActStart {
		t.Fatalf("without a cap: %+v", act)
	}
}

func TestOff(t *testing.T) {
	c := cfg(1, 3)
	c.Enabled = false
	in := Input{Now: t0, Cfg: c, Replicas: []Replica{active("a", 99), {ID: "b", State: store.ReplicaDraining, Drained: true}, stopped("c"),
		{ID: "d", State: store.ReplicaStarting, Failed: ReasonStartTimeout}}}
	acts, _ := Decide(in, &Memory{})
	if len(acts) != 1 || !acts[0].is(ActRestore, "b", ReasonOff) {
		t.Fatalf("got %+v", acts)
	}
}

func wait75(d time.Duration, over bool) gateway.Signal {
	return gateway.Signal{P75: d, Samples: 20, Valid: true, Over: over}
}

// Waiting times scale up like the load does, each on its own and only where a
// limit is set.
func TestWaitingTimeScalesUp(t *testing.T) {
	c := cfg(1, 3)
	c.ScaleUpQueueMS, c.ScaleUpTTFTMS = 2000, 3000
	slow := wait75(4*time.Second, true)
	for _, x := range []struct {
		name        string
		cfg         store.AutoscaleConfig
		queue, ttft gateway.Signal
		reason      string
	}{
		{"queue", c, slow, wait75(time.Second, false), ReasonQueueWait},
		{"ttft", c, gateway.Signal{}, slow, ReasonTTFT},
		{"no limits", cfg(1, 3), slow, slow, ""},
		{"no recent data", c, gateway.Signal{}, gateway.Signal{Samples: 3}, ""},
	} {
		in := Input{Cfg: x.cfg, Queue: x.queue, TTFT: x.ttft, Replicas: []Replica{active("a", 2), stopped("b")}}
		act, after, _ := run(in, &Memory{}, t0, 5*time.Minute)
		if x.reason == "" {
			if act.Kind != "" {
				t.Errorf("%s: %+v", x.name, act)
			}
			continue
		}
		if !act.is(ActStart, "b", x.reason) || after != time.Minute || act.Value != 4000 || act.Limit == 0 {
			t.Errorf("%s: %+v after %v", x.name, act, after)
		}
	}
}

// A limit below what the model takes for a single request must not start
// replicas that cannot help, nor keep them after a busy time.
func TestTTFTNeedsMoreRequestsThanReplicas(t *testing.T) {
	c := cfg(1, 4)
	c.ScaleUpTTFTMS = 300
	slow := wait75(700*time.Millisecond, true)
	for _, x := range []struct {
		loads []int
		kind  string
	}{
		{[]int{0}, ""},
		{[]int{1}, ""},
		{[]int{2}, ActStart},
		{[]int{1, 1}, ""},
		{[]int{2, 1}, ActStart},
		{[]int{1, 0}, ActDrain}, // one replica gives the only request the same time
		{[]int{0, 0, 0}, ActDrain},
	} {
		in := Input{Cfg: c, TTFT: slow}
		for i, load := range x.loads {
			in.Replicas = append(in.Replicas, active(string(rune('a'+i)), load))
		}
		in.Replicas = append(in.Replicas, stopped("z"))
		if act, _, st := run(in, &Memory{}, t0, time.Hour); act.Kind != x.kind || act.Kind == "" && st.Busy != "" {
			t.Errorf("%v: %+v %+v", x.loads, act, st)
		}
	}
}

// Scaling down needs every configured signal at no more than half of its limit.
func TestWaitingTimeHoldsScaleDown(t *testing.T) {
	c := cfg(1, 3)
	c.ScaleUpTTFTMS = 3000
	in := Input{Cfg: c, Replicas: []Replica{active("a", 1), active("b", 1)}}
	for _, x := range []struct {
		ttft gateway.Signal
		down bool
	}{
		{wait75(2*time.Second, false), false},
		{wait75(1600*time.Millisecond, false), false}, // may double on one replica
		{wait75(1500*time.Millisecond, false), true},
		{wait75(800*time.Millisecond, false), true},
		{gateway.Signal{}, true}, // no recent requests
	} {
		in.TTFT = x.ttft
		if act, _, _ := run(in, &Memory{}, t0, time.Hour); (act.Kind == ActDrain) != x.down {
			t.Errorf("%v: %+v", x.ttft.P75, act)
		}
	}
	in.Cfg.ScaleUpTTFTMS, in.TTFT = 0, wait75(time.Minute, false)
	if act, _, _ := run(in, &Memory{}, t0, time.Hour); act.Kind != ActDrain {
		t.Errorf("a signal that is not used held a replica: %+v", act)
	}
}

// The time to first token has a part that does not depend on the load, so an
// idle model must not need more than the documented half of the limit to scale
// down. The other part may double with one replica instead of two; neither
// brings the stopped replica back.
func TestTTFTFloorScalesDownOnce(t *testing.T) {
	c := cfg(1, 2)
	c.ScaleUpTTFTMS = 1000
	for _, x := range []struct{ floor, shared int }{{260, 0}, {400, 0}, {499, 0}, {0, 980}, {200, 600}} {
		reps := []Replica{active("a", 1), active("b", 1)}
		mem, kinds := &Memory{}, []string{}
		for e := time.Duration(0); e < 6*time.Hour; e += 5 * time.Second {
			n := 0
			for i := range reps {
				if reps[i].State == store.ReplicaActive {
					n++
				}
				reps[i].Drained = reps[i].State == store.ReplicaDraining
			}
			ms := x.floor + x.shared/n
			acts, _ := Decide(Input{Now: t0.Add(e), Cfg: c, TTFT: wait75(time.Duration(ms)*time.Millisecond, ms >= 1000), Replicas: reps}, mem)
			for _, a := range acts {
				kinds = append(kinds, a.Kind)
				i := slices.IndexFunc(reps, func(r Replica) bool { return r.ID == a.Replica })
				switch a.Kind {
				case ActDrain:
					reps[i].State, reps[i].Since = store.ReplicaDraining, t0.Add(e)
				case ActStop:
					reps[i] = stopped(a.Replica)
				}
			}
		}
		if !slices.Equal(kinds, []string{ActDrain, ActStop}) {
			t.Errorf("%d ms and %d ms by load: %v", x.floor, x.shared, kinds)
		}
	}
}

// With as many replicas as the model may have requests in flight, another one
// would never get a request, whatever the users wait.
func TestWaitingTimeAtConcurrencyCap(t *testing.T) {
	c := cfg(1, 12)
	c.ScaleUpQueueMS, c.ScaleUpTTFTMS = 2000, 3000
	slow := wait75(5*time.Second, true)
	for _, x := range []struct {
		name        string
		n, cap      int
		queue, ttft gateway.Signal
		reason      string // "" = nothing is started
	}{
		{"queue, more replicas than slots", 10, 8, slow, gateway.Signal{}, ""},
		{"queue, one per slot", 8, 8, slow, gateway.Signal{}, ""},
		{"queue, a slot for another one", 7, 8, slow, gateway.Signal{}, ReasonQueueWait},
		{"first token, which includes the queue", 8, 8, gateway.Signal{}, slow, ""},
		{"first token, no cap", 8, 0, gateway.Signal{}, slow, ReasonTTFT},
	} {
		in := Input{Cfg: c, MaxConcurrency: x.cap, Queue: x.queue, TTFT: x.ttft}
		if x.cap > 0 {
			in.Queued = 2
		}
		for i := range x.n {
			load := 1
			if x.cap == 0 {
				load = 2
			}
			if x.cap > 0 && i >= x.cap {
				load = 0
			}
			in.Replicas = append(in.Replicas, active(string(rune('a'+i)), load))
		}
		in.Replicas = append(in.Replicas, stopped("z"))
		act, _, st := run(in, &Memory{}, t0, time.Hour)
		if x.reason != "" {
			if !act.is(ActStart, "z", x.reason) {
				t.Errorf("%s: %+v %+v", x.name, act, st)
			}
			continue
		}
		if act.Kind != "" || st.Note != NoteCap || st.Busy != "" {
			t.Errorf("%s: %+v %+v", x.name, act, st)
		}
	}
}

// Prompts that are slow on any number of replicas take the model to its
// maximum, where it stays.
func TestSlowAtMaxDoesNotFlap(t *testing.T) {
	c := cfg(1, 2)
	c.ScaleUpTTFTMS = 1000
	in := Input{Cfg: c, TTFT: wait75(5*time.Second, true), Replicas: []Replica{active("a", 2), active("b", 1), stopped("c")}}
	act, _, st := run(in, &Memory{}, t0, 6*time.Hour)
	if act.Kind != "" || st.Note != NoteAtMax || st.Busy != ReasonTTFT {
		t.Fatalf("%+v %+v", act, st)
	}
}

func TestScheduleRaisesMinimum(t *testing.T) {
	c := cfg(1, 3)
	c.Schedule = []store.AutoscaleWindow{{Days: []int{1, 2, 3, 4, 5, 6, 7}, From: "08:00", To: "18:00", MinReplicas: 3}}
	c.ScheduleLeadMinutes = 15
	at := func(h, m int) time.Time { return time.Date(2026, 3, 4, h, m, 0, 0, time.Local) }
	byHand := stopped("c")
	byHand.Manual = true
	in := Input{Cfg: c, Replicas: []Replica{active("a", 0), stopped("b"), byHand}}

	if act, _, st := run(in, &Memory{}, at(7, 40), time.Minute); act.Kind != "" || st.Min != 1 || st.Scheduled {
		t.Fatalf("before the lead time: %+v %+v", act, st)
	}
	if act, _, st := run(in, &Memory{}, at(7, 45), 0); !act.is(ActStart, "b", ReasonSchedule) || act.Value != 1 || act.Limit != 3 || !st.Scheduled {
		t.Fatalf("lead time: %+v %+v", act, st)
	}
	// What an admin stopped stays stopped, and the status says so.
	in.Replicas[1] = active("b", 0)
	act, _, st := run(in, &Memory{}, at(9, 0), 8*time.Hour)
	if act.Kind != "" || st.Note != NoteNoReplica || !slices.Equal(st.Blocked, []Blocker{{"c", BlockedManual}}) {
		t.Fatalf("manual stop: %+v %+v", act, st)
	}
	// Afterwards the normal rules apply: idle first, then one is drained.
	if act, after, _ := run(in, &Memory{}, at(18, 0), time.Hour); act.Kind != ActDrain || after != 5*time.Minute {
		t.Fatalf("after the window: %+v after %v", act, after)
	}
	in.Cfg.Schedule[0].MinReplicas, in.Cfg.MaxReplicas = 3, 2
	in.Replicas[2] = stopped("c")
	if act, _, st := run(in, &Memory{}, at(9, 0), time.Hour); act.Kind != "" || st.Min != 2 {
		t.Fatalf("above the maximum: %+v %+v", act, st)
	}
}

func TestBlockedReasons(t *testing.T) {
	off, retry := stopped("b"), stopped("c")
	off.Startable, off.Blocked = false, BlockedOffline
	retry.Startable, retry.Blocked = false, BlockedRetry
	in := Input{Cfg: cfg(1, 3), Replicas: []Replica{active("a", 50), off, retry}}
	_, _, st := run(in, &Memory{}, t0, 2*time.Minute)
	if st.Note != NoteNoReplica || !slices.Equal(st.Blocked, []Blocker{{"b", BlockedOffline}, {"c", BlockedRetry}}) {
		t.Fatalf("%+v", st)
	}
	in.Replicas = in.Replicas[:1]
	if _, _, st := run(in, &Memory{}, t0, 2*time.Minute); st.Note != NoteAllRunning {
		t.Fatalf("%+v", st)
	}
	if _, _, st := run(in, &Memory{}, t0, 30*time.Second); st.Note != "" || st.Busy != ReasonLoad || st.BusySeconds != 30 {
		t.Fatalf("not lasting yet: %+v", st)
	}
}

// Load that jumps up and down every 30s around the threshold must not start
// and stop containers in turn.
func TestFlappingLoad(t *testing.T) {
	const load = 24 // busy phases; 0 in between
	reps := map[string]*Replica{"a": {ID: "a", State: store.ReplicaActive, Healthy: true}, "b": {ID: "b", State: store.ReplicaStopped, Startable: true}}
	mem, changes := &Memory{}, 0
	for e := time.Duration(0); e < 6*time.Hour; e += 5 * time.Second {
		now, n := t0.Add(e), 0
		for _, r := range reps {
			if r.State == store.ReplicaActive {
				n++
			}
			r.Ready = r.State == store.ReplicaStarting && now.Sub(r.Since) > 3*time.Minute
			r.Drained = r.State == store.ReplicaDraining
		}
		for _, r := range reps {
			r.Load = 0
			if r.State == store.ReplicaActive && int(e/(30*time.Second))%2 == 0 {
				r.Load = load / n
			}
		}
		acts, _ := Decide(Input{Now: now, Cfg: cfg(1, 2), Replicas: []Replica{*reps["a"], *reps["b"]}}, mem)
		for _, a := range acts {
			r := reps[a.Replica]
			r.Since = now
			switch a.Kind {
			case ActStart:
				r.State = store.ReplicaStarting
				changes++
			case ActReady, ActRestore:
				r.State, r.Healthy = store.ReplicaActive, true
			case ActDrain:
				r.State = store.ReplicaDraining
			case ActStop:
				r.State = store.ReplicaStopped
				changes++
			}
		}
	}
	if changes > 1 {
		t.Fatalf("%d starts and stops in 6h", changes)
	}
}
