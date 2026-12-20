// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package autoscale starts and stops a model's prepared vLLM deployments
// with its load. It never creates a deployment: an admin prepares them on the
// nodes of their choice and turns scaling on for the model.
package autoscale

import (
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	// idleFactor: a replica is only stopped when the others would then carry
	// at most this share of the scale-up load, and of each limit on waiting
	// times, so stopping one cannot by itself cause the next scale-up.
	idleFactor = 0.5
	// KV cache usage that counts as pressure whatever the request count (few
	// but long requests), and the most the remaining replicas may reach after
	// a scale-down.
	kvHigh = 0.9
	kvLow  = 0.7
	// maxGap caps the time one evaluation may add to the pressure, so a
	// stalled loop does not turn one busy sample into a sustained one.
	maxGap = 15 * time.Second
	// drainTimeout bounds a drain. A replica that still has requests then goes
	// back into rotation instead of cutting them off.
	drainTimeout = 30 * time.Minute
)

// Replica is one managed deployment as the decision sees it.
type Replica struct {
	ID     string
	State  string    // store.Replica*
	Since  time.Time // draining: when this process first saw the drain
	Manual bool      // started or stopped by an admin: never stopped or started here
	// Shared: registered for another model as well since it was scaled. That
	// model needs it running, so it is put back instead of scaled, and it is
	// not counted as capacity.
	Shared bool

	Healthy bool // active: the balancer can reach it
	Lost    bool // active, but unreachable for a while: no longer counted as capacity
	Ready   bool // starting: the model is loaded and answers the gateway
	Failed  string
	Drained bool // draining: no request left
	// Startable: stopped, its node is online and no failed start is being waited out.
	Startable bool
	Blocked   string // stopped and not Startable: why (Blocked*)
	Failures  int

	Load int     // running + queued requests on it
	KV   float64 // KV cache usage 0..1
}

// Input is everything one evaluation of a model looks at. Replicas are in the
// order in which they are preferred for starting.
type Input struct {
	Now            time.Time
	Cfg            store.AutoscaleConfig
	MaxConcurrency int // the model's cap on requests in flight, 0 = none
	Queued         int // requests waiting for that cap
	OtherInflight  int // in flight on upstreams that are not scaled
	// What users waited lately, measured since Memory.Since.
	Queue, TTFT gateway.Signal
	Replicas    []Replica
}

// Memory carries a model's timers from one evaluation to the next. It is not
// persisted: after a restart load has to prove itself again.
type Memory struct {
	last      time.Time
	pressure  time.Duration // busy time minus quiet time, never below 0
	idleSince time.Time
	// Since is when the last replica joined. Waiting times from before it say
	// nothing about the present capacity.
	Since time.Time
}

// What to do with a replica.
const (
	ActStart   = "autoscale.start"   // stopped -> starting
	ActReady   = "autoscale.ready"   // starting -> active
	ActFail    = "autoscale.fail"    // starting -> stopped, retried later
	ActDrain   = "autoscale.drain"   // active -> draining
	ActRestore = "autoscale.restore" // draining -> active
	ActStop    = "autoscale.stop"    // draining -> stopped
)

// Why, as recorded in the audit log.
const (
	ReasonBelowMin     = "below_min"
	ReasonSchedule     = "schedule" // below the minimum of a time window
	ReasonAboveMax     = "above_max"
	ReasonLoad         = "load"
	ReasonKVCache      = "kv_cache"
	ReasonQueueWait    = "queue_wait"
	ReasonTTFT         = "ttft"
	ReasonIdle         = "idle"
	ReasonDrained      = "drained"
	ReasonDrainTimeout = "drain_timeout"
	ReasonReady        = "ready"
	ReasonOff          = "autoscale_off"
	ReasonShared       = "shared"
	// Failed starts.
	ReasonNodeOffline  = "node_offline"
	ReasonStartError   = "start_error"
	ReasonStartTimeout = "start_timeout"
)

// Why nothing more is started although the load or the minimum asks for it.
const (
	NoteAtMax      = "at_max"
	NoteNoReplica  = "no_replica"  // none of the others can be started, see Status.Blocked
	NoteAllRunning = "all_running" // there are no others
	NoteCap        = "concurrency_cap"
)

// Why a deployment cannot be started. One that is starting without success
// has the reason of the failure instead.
const (
	BlockedManual     = "manual"
	BlockedOffline    = ReasonNodeOffline
	BlockedNotManaged = "not_managed" // the node's agent does not manage containers
	BlockedRetry      = "start_failed"
	BlockedLost       = "unreachable" // running, but the gateway cannot reach it
)

// Action is one decision. Value is what was measured and Limit what it was
// compared with; Limit 0 = the reason is not a comparison.
type Action struct {
	Kind    string
	Replica string
	Reason  string
	Value   float64
	Limit   float64
}

// Blocker is a deployment that cannot be started now.
type Blocker struct {
	DeploymentID string `json:"deployment_id"`
	Reason       string `json:"reason"`
}

// Status summarises the evaluation for the console.
type Status struct {
	Serving  int     `json:"serving"` // active and reachable
	Starting int     `json:"starting"`
	Draining int     `json:"draining"`
	Load     int     `json:"load"` // on the serving replicas
	Queued   int     `json:"queued"`
	PerUnit  float64 `json:"load_per_replica"` // what is compared with scale_up_load
	Note     string  `json:"note"`
	// Blocked goes with NoteNoReplica.
	Blocked []Blocker `json:"blocked"`
	// Min is the minimum that applies now; Scheduled: a time window raised it.
	Min       int  `json:"min_replicas"`
	Scheduled bool `json:"scheduled"`
	// Waiting times in ms, null without enough recent requests.
	QueueMS *int `json:"queue_ms"`
	TTFTMS  *int `json:"ttft_ms"`
	// Busy is the reason to scale up at the moment ("" = none), and
	// BusySeconds how much of scale_up_seconds it has lasted.
	Busy        string `json:"busy"`
	BusySeconds int    `json:"busy_seconds"`
}

// Decide returns the actions for one model. State changes that are due
// (ready, failed, drained) come first and alone; otherwise at most one
// replica is started, drained or put back per evaluation.
func Decide(in Input, mem *Memory) ([]Action, Status) {
	dt := time.Duration(0)
	if !mem.last.IsZero() {
		dt = max(0, min(in.Now.Sub(mem.last), maxGap))
	}
	mem.last = in.Now

	var serving, starting, draining, failed []Replica
	var due []Action
	var kv float64
	st := Status{Queued: in.Queued, Blocked: []Blocker{}, QueueMS: millis(in.Queue), TTFTMS: millis(in.TTFT)}
	steady := true // no active replica in trouble right now
	for _, r := range in.Replicas {
		if r.Shared {
			switch {
			case r.State == store.ReplicaStarting && r.Ready:
				due = append(due, Action{Kind: ActReady, Replica: r.ID, Reason: ReasonReady})
			case r.State == store.ReplicaDraining:
				due = append(due, Action{Kind: ActRestore, Replica: r.ID, Reason: ReasonShared})
			case r.State == store.ReplicaStopped && r.Startable && !r.Manual && in.Cfg.Enabled:
				due = append(due, Action{Kind: ActStart, Replica: r.ID, Reason: ReasonShared})
			}
			continue
		}
		switch r.State {
		case store.ReplicaActive:
			if r.Lost {
				continue
			}
			serving = append(serving, r)
			steady = steady && r.Healthy
			st.Load += r.Load
			kv += r.KV
		case store.ReplicaStarting:
			switch {
			case r.Ready:
				due = append(due, Action{Kind: ActReady, Replica: r.ID, Reason: ReasonReady})
				mem.Since = in.Now
				starting = append(starting, r)
			case r.Failed == "":
				starting = append(starting, r)
			case !r.Manual && in.Cfg.Enabled: // a failed manual start is the admin's to handle
				failed = append(failed, r)
			}
		case store.ReplicaDraining:
			draining = append(draining, r)
			if !in.Cfg.Enabled {
				due = append(due, Action{Kind: ActRestore, Replica: r.ID, Reason: ReasonOff})
			}
		}
	}
	for _, r := range failed {
		// While nothing else serves, only a container that is known to have
		// failed is given up: an unreachable or slow one may be the model's
		// last. It is not counted, so another one is started next to it.
		if len(serving) > 0 || r.Failed == ReasonStartError {
			due = append(due, Action{Kind: ActFail, Replica: r.ID, Reason: r.Failed})
		}
	}
	n, cfg := len(serving), in.Cfg
	st.Serving, st.Starting, st.Draining = n, len(starting), len(draining)

	// Requests beyond the model's concurrency cap cannot reach another
	// replica either, so only the part the cap lets through counts.
	useful := st.Load + in.Queued
	if in.MaxConcurrency > 0 {
		useful = max(st.Load, min(useful, in.MaxConcurrency-in.OtherInflight))
	}
	if n > 0 {
		st.PerUnit = float64(useful) / float64(n)
		kv /= float64(n)
	}
	st.Min = cfg.MinAt(in.Now)
	st.Scheduled = st.Min > cfg.MinReplicas
	if len(due) > 0 || !cfg.Enabled {
		return due, st
	}
	one := func(kind, id string, why pressure) ([]Action, Status) {
		mem.pressure, mem.idleSince = 0, time.Time{}
		if kind == ActRestore {
			mem.Since = in.Now
		}
		return []Action{{kind, id, why.reason, why.value, why.limit}}, st
	}
	cannotStart := func() {
		st.Note, st.Blocked = NoteNoReplica, blocked(in.Replicas)
		if len(st.Blocked) == 0 {
			st.Note = NoteAllRunning
		}
	}

	if have := n + len(starting); have < st.Min {
		why := pressure{ReasonBelowMin, float64(have), float64(st.Min)}
		if have >= cfg.MinReplicas {
			why.reason = ReasonSchedule
		}
		if len(draining) > 0 {
			return one(ActRestore, draining[0].ID, why)
		}
		if id := pickStart(in.Replicas); id != "" {
			return one(ActStart, id, why)
		}
		cannotStart()
	}

	var why pressure // the first limit that is reached
	if n > 0 {
		switch {
		case st.PerUnit >= float64(cfg.ScaleUpLoad):
			why = pressure{ReasonLoad, st.PerUnit, float64(cfg.ScaleUpLoad)}
		case kv >= kvHigh:
			why = pressure{ReasonKVCache, kv, kvHigh}
		case cfg.ScaleUpQueueMS > 0 && in.Queue.Over:
			why = pressure{ReasonQueueWait, float64(*st.QueueMS), float64(cfg.ScaleUpQueueMS)}
		// Slow with no more than one request per replica is how long the model
		// takes, not a lack of replicas.
		case cfg.ScaleUpTTFTMS > 0 && in.TTFT.Over && useful > n:
			why = pressure{ReasonTTFT, float64(*st.TTFTMS), float64(cfg.ScaleUpTTFTMS)}
		}
	}
	// With a replica for every request the cap lets through, another one would
	// never get any.
	capped := in.MaxConcurrency > 0 && n >= in.MaxConcurrency && why.reason == ReasonQueueWait
	if capped {
		why = pressure{}
	}
	busy := why.reason != ""
	st.Busy = why.reason
	if (capped || in.Queued > 0 && !busy && n > 0 && in.MaxConcurrency > 0) && st.Note == "" {
		st.Note = NoteCap
	}
	if busy && len(draining) > 0 && n < cfg.MaxReplicas { // the quickest capacity there is
		return one(ActRestore, draining[0].ID, why)
	}

	// Finish the drain before considering anything else: one at a time.
	for _, r := range draining {
		switch {
		case r.Drained:
			return one(ActStop, r.ID, pressure{reason: ReasonDrained})
		case in.Now.Sub(r.Since) >= drainTimeout:
			return one(ActRestore, r.ID, pressure{reason: ReasonDrainTimeout})
		}
	}

	if len(starting) > 0 {
		// A replica is already on its way for this pressure. Once it serves,
		// the load has to last again before another one is started.
		mem.pressure, mem.idleSince = 0, time.Time{}
		return nil, st
	}

	if n > cfg.MaxReplicas && len(draining) == 0 && steady {
		if id := pickStop(serving); id != "" {
			return one(ActDrain, id, pressure{ReasonAboveMax, float64(n), float64(cfg.MaxReplicas)})
		}
	}

	need := time.Duration(cfg.ScaleUpSeconds) * time.Second
	if busy {
		mem.idleSince = time.Time{}
		mem.pressure = min(mem.pressure+dt, need)
		st.BusySeconds = int(mem.pressure / time.Second)
		if mem.pressure < need {
			return nil, st
		}
		if n >= cfg.MaxReplicas {
			st.Note = NoteAtMax
			return nil, st
		}
		if id := pickStart(in.Replicas); id != "" {
			return one(ActStart, id, why)
		}
		cannotStart()
		return nil, st
	}
	mem.pressure = max(0, mem.pressure-dt)

	if len(draining) > 0 || !steady || n <= st.Min {
		mem.idleSince = time.Time{}
		return nil, st
	}
	left := float64(n - 1)
	// Like scaling up: where the others would have one request each at most,
	// the time to first token does not depend on the number of replicas.
	slow := useful > n-1 && !quiet(in.TTFT, cfg.ScaleUpTTFTMS)
	if in.Queued > 0 || float64(useful) > left*float64(cfg.ScaleUpLoad)*idleFactor || kv*float64(n) > left*kvLow ||
		!quiet(in.Queue, cfg.ScaleUpQueueMS) || slow {
		mem.idleSince = time.Time{}
		return nil, st
	}
	if mem.idleSince.IsZero() {
		mem.idleSince = in.Now
	}
	if in.Now.Sub(mem.idleSince) >= time.Duration(cfg.ScaleDownSeconds)*time.Second {
		if id := pickStop(serving); id != "" {
			return one(ActDrain, id, pressure{ReasonIdle, st.PerUnit, float64(cfg.ScaleUpLoad)})
		}
	}
	return nil, st
}

// pressure is why a replica is started or stopped: value against limit.
type pressure struct {
	reason       string
	value, limit float64
}

// quiet reports whether a waiting time leaves room for one replica less: at
// most idleFactor of the limit. That covers the worst case, one replica
// instead of two with twice the requests. It is not projected further, because
// part of the time to first token does not depend on the load: an idle model
// would keep its replicas. Without enough recent requests the load decides
// alone.
func quiet(s gateway.Signal, limitMS int) bool {
	return limitMS == 0 || !s.Valid || float64(s.P75.Milliseconds()) <= float64(limitMS)*idleFactor
}

func millis(s gateway.Signal) *int {
	if !s.Valid {
		return nil
	}
	ms := int(s.P75.Milliseconds())
	return &ms
}

// blocked lists the deployments that would be started if they could.
func blocked(list []Replica) []Blocker {
	out := []Blocker{}
	for _, r := range list {
		why := r.Blocked
		switch {
		case r.Shared:
			continue
		case r.State == store.ReplicaStarting:
			why = r.Failed
		case r.State == store.ReplicaActive && r.Lost:
			why = BlockedLost
		case r.State != store.ReplicaStopped:
			continue
		case r.Manual:
			why = BlockedManual
		}
		if why != "" {
			out = append(out, Blocker{r.ID, why})
		}
	}
	return out
}

// pickStart prefers the deployment with the fewest failed starts.
func pickStart(list []Replica) string {
	id, fewest := "", 0
	for _, r := range list {
		if r.State == store.ReplicaStopped && r.Startable && !r.Manual && !r.Shared && (id == "" || r.Failures < fewest) {
			id, fewest = r.ID, r.Failures
		}
	}
	return id
}

// pickStop takes the replica with the least to finish, the newest on a tie.
func pickStop(serving []Replica) string {
	var best *Replica
	for i := range serving {
		r := &serving[i]
		if !r.Manual && (best == nil || r.Load < best.Load || r.Load == best.Load && r.Since.After(best.Since)) {
			best = r
		}
	}
	if best == nil {
		return ""
	}
	return best.ID
}
