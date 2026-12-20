// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package autoscale

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/alerts"
	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	tickEvery = 5 * time.Second
	// startTimeout bounds container start plus model load.
	startTimeout = 30 * time.Minute
	// lostAfter: an active replica unreachable this long is replaced, and a
	// start on a node offline this long has failed. The balancer ejects for
	// 30s after a single failed request, which is no reason to start another
	// container; and after a gateway restart or outage every heartbeat is old
	// until the agents have reported again.
	lostAfter = time.Minute
	// quietAfter: without engine metrics, how long a draining replica must
	// have had no gateway request in this process. Longer than the 30s a
	// gateway that is shutting down gives its last requests.
	quietAfter = time.Minute
	// Wait after a failed start, doubled for each further one.
	retryBase = 5 * time.Minute
	retryMax  = 2 * time.Hour
	// cleanEvery is how often the history is trimmed.
	cleanEvery = 10 * time.Minute
	// maxProbes bounds the starting replicas probed at the same time.
	maxProbes = 8
	// Actor is the audit log user name of automatic actions.
	Actor = "(autoscale)"
)

// Controller evaluates every scaled model each tickEvery.
//
// The deployment's desired_state and the replica record are written together,
// so a desired_state that does not fit the record means an admin started or
// stopped the deployment by hand. The controller follows that and leaves the
// deployment alone (Manual) until ResumeReplicas hands it back.
//
// Everything needed after a restart is in the database: a drain goes on where
// it was, and no traffic reaches a replica that is not active.
type Controller struct {
	Store   *store.Store
	Gateway *gateway.Gateway
	Alerts  *alerts.Engine // nil = no alerts

	// Used by the loop only. The times are those observed by this process:
	// a stored time also runs while the gateway is down and nobody looks.
	mem     map[string]*Memory   // by model id
	parked  map[string]bool      // upstream ids taken out of the balancer
	downAt  map[string]time.Time // deployment id -> active but unreachable since
	quiet   map[string]time.Time // deployment id -> draining without requests since
	offline map[string]time.Time // node id -> no heartbeat since
	entered map[string]entry     // deployment id -> starting or draining since
	warned  map[string]bool      // deployment id -> failed start reported, not given up

	mu     sync.Mutex
	status map[string]Status // by model id, for the console
}

type entry struct {
	state string
	since time.Time // the record's: tells two drains of one replica apart
	seen  time.Time
}

func New(s *store.Store, g *gateway.Gateway, a *alerts.Engine) *Controller {
	return &Controller{Store: s, Gateway: g, Alerts: a, mem: map[string]*Memory{}, parked: map[string]bool{},
		downAt: map[string]time.Time{}, quiet: map[string]time.Time{}, offline: map[string]time.Time{},
		entered: map[string]entry{}, warned: map[string]bool{}, status: map[string]Status{}}
}

func (c *Controller) Run(ctx context.Context) {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	var cleaned time.Time
	for {
		now := time.Now()
		if err := c.tick(ctx, now); err != nil && ctx.Err() == nil {
			slog.Error("autoscale", "err", err)
		}
		if now.Sub(cleaned) >= cleanEvery {
			cleaned = now
			if err := c.Store.CleanAutoscaleHistory(ctx, now.Add(-store.AutoscaleHistoryRetention), now); err != nil && ctx.Err() == nil {
				slog.Error("autoscale history", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// link is an upstream of a model that runs on a deployment.
type link struct {
	model    *store.Model
	upstream store.Upstream
}

// on reports whether the admin has both the model and the upstream enabled.
func (l *link) on() bool { return l.model.Enabled && l.upstream.Enabled }

// world is the state of the database one evaluation works on.
type world struct {
	models      []*store.Model
	deployments []*store.Deployment // oldest first: the order of starting
	nodes       map[string]*store.Node
	links       map[string][]link // by deployment id, disabled ones too
	replicas    map[string]*store.AutoscaleReplica
	answers     map[string]bool // by deployment id, see probe
}

// linkOf returns the upstream a record stands for, nil if it no longer exists
// or points elsewhere.
func (w *world) linkOf(r *store.AutoscaleReplica) *link {
	for i, l := range w.links[r.DeploymentID] {
		if l.model.ID == r.ModelID && l.upstream.ID == r.UpstreamID {
			return &w.links[r.DeploymentID][i]
		}
	}
	return nil
}

// adoptable returns the upstream of a deployment that is to be scaled but has
// no record yet. One that serves several models (or is registered twice) is
// not scaled: stopping it for one would take it from the other. A disabled
// registration counts, since enabling it must not lead to a stopped container.
func (w *world) adoptable(d *store.Deployment, cfgs map[string]store.AutoscaleConfig) *link {
	links := w.links[d.ID]
	if w.replicas[d.ID] != nil || len(links) != 1 || !links[0].on() || !cfgs[links[0].model.ID].Enabled {
		return nil
	}
	return &links[0]
}

func (c *Controller) load(ctx context.Context) (*world, error) {
	w := &world{nodes: map[string]*store.Node{}, links: map[string][]link{}}
	var err error
	if w.replicas, err = c.Store.ListReplicas(ctx); err != nil {
		return nil, err
	}
	if w.models, err = c.Store.ListModels(ctx); err != nil {
		return nil, err
	}
	if w.deployments, err = c.Store.ListDeployments(ctx, ""); err != nil {
		return nil, err
	}
	nodes, err := c.Store.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		w.nodes[n.ID] = n
	}
	for _, d := range w.deployments {
		for _, m := range w.models {
			for _, u := range m.Upstreams {
				if store.RegisteredOn(d, w.nodes[d.NodeID], u) {
					w.links[d.ID] = append(w.links[d.ID], link{m, u})
				}
			}
		}
	}
	return w, nil
}

func (c *Controller) tick(ctx context.Context, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cfgs, err := c.Store.EnabledAutoscale(ctx)
	if err != nil {
		return err
	}
	if len(cfgs) == 0 {
		// Nothing is scaled; replicas left from a setting that was turned off
		// still have to go back into rotation.
		if rs, err := c.Store.ListReplicas(ctx); err != nil || len(rs) == 0 {
			if err == nil {
				c.park(nil)
				c.setStatus(nil)
				clear(c.offline)
				clear(c.entered)
				clear(c.downAt)
				clear(c.quiet)
			}
			return err
		}
	}
	w, err := c.load(ctx)
	if err != nil {
		return err
	}
	for _, n := range w.nodes {
		if n.Online {
			delete(c.offline, n.ID)
		} else {
			elapsed(c.offline, n.ID, now)
		}
	}
	c.probe(ctx, w, cfgs)
	changed := c.adopt(ctx, w, cfgs, now)
	c.park(w.replicas)

	status := map[string]Status{}
	for _, m := range w.models {
		cfg, scaled := cfgs[m.ID]
		reps := c.replicas(w, m, now)
		if len(reps) == 0 && !scaled || !m.Enabled {
			delete(c.mem, m.ID)
			continue
		}
		if c.mem[m.ID] == nil {
			c.mem[m.ID] = &Memory{}
		}
		in := Input{Now: now, Cfg: cfg, MaxConcurrency: m.MaxConcurrency, Queued: c.Gateway.Scheduler.Queued(m.ID), Replicas: reps,
			Queue: c.Gateway.Signals.Queue(m.ID, time.Duration(cfg.ScaleUpQueueMS)*time.Millisecond, c.mem[m.ID].Since, now),
			TTFT:  c.Gateway.Signals.TTFT(m.ID, time.Duration(cfg.ScaleUpTTFTMS)*time.Millisecond, c.mem[m.ID].Since, now)}
		for _, u := range m.Upstreams {
			_, n := c.Gateway.Balancer.Status(u.ID, now)
			in.OtherInflight += n
		}
		for _, r := range w.replicas {
			if l := w.linkOf(r); r.ModelID == m.ID && l != nil && l.on() {
				_, n := c.Gateway.Balancer.Status(r.UpstreamID, now)
				in.OtherInflight -= n
			}
		}
		acts, st := Decide(in, c.mem[m.ID])
		for _, a := range acts {
			switch err := c.apply(ctx, w, m, a, st, now); {
			case errors.Is(err, store.ErrReplicaChanged): // an admin was faster: adopt sees it next time
			case err != nil:
				slog.Error("autoscale", "model", m.Name, "action", a.Kind, "err", err)
			default:
				changed = true
			}
		}
		for _, v := range reps {
			c.warn(ctx, w, m, v, scaled, now)
		}
		if scaled {
			status[m.ID] = st
		}
	}
	c.setStatus(status)
	if changed || c.stale(ctx, w) {
		c.Gateway.Catalog.Invalidate()
	}
	c.park(w.replicas) // after the actions: drained and restored replicas
	return nil
}

// probe asks the replicas that may be loading whether they serve already. The
// agent's word is not enough: it reports a busy engine whose /health is slow
// as starting, its report may be from before a restart, and the gateway may
// not reach the node at all.
func (c *Controller) probe(ctx context.Context, w *world, cfgs map[string]store.AutoscaleConfig) {
	w.answers = map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, maxProbes)
	for _, d := range w.deployments {
		var l *link
		if r := w.replicas[d.ID]; r == nil {
			if d.DesiredState == "running" && loading(d) {
				l = w.adoptable(d, cfgs)
			}
		} else if r.State == store.ReplicaStarting {
			l = w.linkOf(r)
		}
		if l == nil || !l.on() {
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			ok := c.Gateway.Answers(ctx, l.upstream)
			mu.Lock()
			defer mu.Unlock()
			w.answers[d.ID] = ok
		})
	}
	wg.Wait()
}

func loading(d *store.Deployment) bool { return d.Status == "pending" || d.Status == "starting" }

// adopt brings the replica records in line with the admin's configuration:
// it adds deployments that are registered for a scaled model, forgets those
// that no longer are, and follows manual starts and stops. The record of a
// disabled model or upstream is kept, so that enabling it again neither
// routes to a stopped container nor forgets what was done by hand.
func (c *Controller) adopt(ctx context.Context, w *world, cfgs map[string]store.AutoscaleConfig, now time.Time) (changed bool) {
	fail := func(d *store.Deployment, err error) {
		if !errors.Is(err, store.ErrReplicaChanged) {
			slog.Error("autoscale", "deployment", d.Name, "err", err)
		}
	}
	for _, d := range w.deployments {
		r := w.replicas[d.ID]
		// With scaling off, or once it is shared, a replica that is in
		// rotation needs no record. Any other is first brought back (Decide).
		if r != nil && (w.linkOf(r) == nil ||
			r.State == store.ReplicaActive && d.DesiredState == "running" && (!cfgs[r.ModelID].Enabled || len(w.links[d.ID]) > 1)) {
			if err := c.Store.DeleteReplica(ctx, d.ID); err != nil {
				fail(d, err)
				continue
			}
			delete(w.replicas, d.ID)
			r, changed = nil, true
		}
		if r == nil {
			l := w.adoptable(d, cfgs)
			if l == nil {
				continue
			}
			r = &store.AutoscaleReplica{DeploymentID: d.ID, ModelID: l.model.ID, UpstreamID: l.upstream.ID, State: store.ReplicaActive, StateSince: now}
			switch {
			case d.DesiredState == "stopped":
				r.State = store.ReplicaStopped
			case loading(d) && !w.answers[d.ID] && w.nodes[d.NodeID] != nil && w.nodes[d.NodeID].Online:
				// Not for an offline node: its last report says nothing about
				// now, and the balancer avoids a dead upstream by itself.
				r.State = store.ReplicaStarting
			}
			if err := c.Store.CreateReplica(ctx, r); err != nil {
				fail(d, err)
				continue
			}
			w.replicas[d.ID], changed = r, true
			continue
		}
		if d.DesiredState == store.DesiredFor(r.State) {
			continue
		}
		next := *r
		next.Manual, next.StateSince, next.Failures, next.RetryAt, next.Note = true, now, 0, nil, ""
		next.State = store.ReplicaStopped
		if d.DesiredState == "running" {
			next.State = store.ReplicaStarting
		}
		if err := c.Store.FollowManual(ctx, &next, r.State); err != nil {
			fail(d, err)
			continue
		}
		*r, changed = next, true
	}
	return changed
}

// replicas turns a model's records into what Decide looks at. Those of a
// disabled model or upstream are paused: not counted, started or stopped.
func (c *Controller) replicas(w *world, m *store.Model, now time.Time) []Replica {
	var out []Replica
	for _, d := range w.deployments {
		r := w.replicas[d.ID]
		if r == nil || r.ModelID != m.ID {
			continue
		}
		if l := w.linkOf(r); l == nil || !l.on() {
			delete(c.downAt, d.ID)
			delete(c.quiet, d.ID)
			delete(c.entered, d.ID)
			continue
		}
		v := Replica{ID: d.ID, State: r.State, Since: r.StateSince, Manual: r.Manual, Shared: len(w.links[d.ID]) > 1, Failures: r.Failures}
		healthy, inflight := c.Gateway.Balancer.Status(r.UpstreamID, now)
		eng, fresh := c.Gateway.Balancer.Stats(r.UpstreamID, now)
		v.Load = inflight
		if fresh {
			v.Load, v.KV = max(inflight, eng.Running+eng.Waiting), eng.KVCache
		}
		n := w.nodes[d.NodeID]
		online := n != nil && n.Online
		if r.State != store.ReplicaActive || healthy {
			delete(c.downAt, d.ID)
		}
		if r.State != store.ReplicaDraining || v.Load > 0 {
			delete(c.quiet, d.ID)
		}
		if r.State == store.ReplicaStarting || r.State == store.ReplicaDraining {
			e := c.entered[d.ID]
			if e.state != r.State || !e.since.Equal(r.StateSince) {
				e = entry{r.State, r.StateSince, now}
				c.entered[d.ID] = e
			}
			v.Since = e.seen
		} else {
			delete(c.entered, d.ID)
		}
		switch r.State {
		case store.ReplicaActive:
			v.Healthy = healthy
			if !healthy {
				v.Lost = elapsed(c.downAt, d.ID, now) >= lostAfter
			}
		case store.ReplicaStarting:
			switch {
			case w.answers[d.ID] && (d.Status != "pending" || !online):
				// Pending: the agent has yet to act, and may be about to
				// replace the container that answers.
				v.Ready = true
			case !online:
				if n == nil || now.Sub(c.offline[n.ID]) >= lostAfter {
					v.Failed = ReasonNodeOffline
				}
			case d.Status == "error":
				v.Failed = ReasonStartError
			case now.Sub(v.Since) >= startTimeout:
				v.Failed = ReasonStartTimeout
			}
		case store.ReplicaDraining:
			// Load 0 in fresh engine metrics also rules out clients that do
			// not come through this gateway.
			v.Drained = v.Load == 0 && (elapsed(c.quiet, d.ID, now) >= quietAfter || fresh)
		case store.ReplicaStopped:
			switch {
			case !online:
				v.Blocked = BlockedOffline
			case !n.Info.Manage:
				v.Blocked = BlockedNotManaged
			case r.RetryAt != nil && now.Before(*r.RetryAt):
				v.Blocked = BlockedRetry
			default:
				v.Startable = true
			}
		}
		out = append(out, v)
	}
	return out
}

// elapsed returns how long id has been in since, adding it now if it is not.
func elapsed(since map[string]time.Time, id string, now time.Time) time.Duration {
	t, ok := since[id]
	if !ok {
		since[id] = now
		return 0
	}
	return now.Sub(t)
}

func (c *Controller) apply(ctx context.Context, w *world, m *store.Model, a Action, st Status, now time.Time) error {
	r := w.replicas[a.Replica]
	var d *store.Deployment
	for _, x := range w.deployments {
		if x.ID == a.Replica {
			d = x
		}
	}
	next := *r
	next.StateSince = now
	switch a.Kind {
	case ActStart:
		next.State = store.ReplicaStarting
	case ActReady:
		next.State, next.Failures, next.RetryAt, next.Note = store.ReplicaActive, 0, nil, ""
	case ActDrain:
		next.State = store.ReplicaDraining
	case ActRestore:
		next.State = store.ReplicaActive
	case ActStop:
		next.State = store.ReplicaStopped
	case ActFail:
		next.State, next.Failures, next.Note = store.ReplicaStopped, r.Failures+1, a.Reason
		retry := now.Add(retryAfter(next.Failures))
		next.RetryAt = &retry
	}
	end, decision := decisionOf(a, d, now)
	if err := c.Store.MoveReplica(ctx, &next, r.State, end, decision); err != nil {
		return err
	}
	*r = next

	detail := map[string]any{"model": m.Name, "deployment": d.Name, "node": d.NodeName, "reason": a.Reason, "serving": st.Serving,
		"load": st.Load, "queued": st.Queued, "load_per_replica": st.PerUnit}
	if a.Kind == ActFail {
		detail["failures"], detail["retry_at"] = next.Failures, next.RetryAt
		if d.StatusMessage != "" && a.Reason != ReasonNodeOffline { // else from before it went offline
			detail["message"] = d.StatusMessage
		}
		c.alertFailed(ctx, m, d, a.Reason, now)
	}
	raw, _ := json.Marshal(detail)
	slog.Info("autoscale", "model", m.Name, "deployment", d.Name, "action", a.Kind, "reason", a.Reason)
	if err := c.Store.InsertAudit(ctx, &store.Audit{Username: Actor, Action: a.Kind, TargetType: "model", TargetID: m.ID, Detail: raw}); err != nil {
		slog.Error("audit", "err", err, "action", a.Kind)
	}
	return nil
}

// decisionOf translates an action for the history: what it means for the
// deployment's pending decision, and the new one (nil: it only ends that one).
func decisionOf(a Action, d *store.Deployment, now time.Time) (store.DecisionEnd, *store.AutoscaleDecision) {
	h := &store.AutoscaleDecision{Deployment: d.Name, Node: d.NodeName, Reason: a.Reason, Outcome: store.OutcomePending, CreatedAt: now}
	if a.Limit != 0 {
		h.Value, h.Limit = &a.Value, &a.Limit
	}
	end := store.DecisionEnd{Outcome: store.OutcomeCancelled, Reason: a.Reason}
	switch a.Kind {
	case ActStart:
		h.Action = "start"
	case ActDrain:
		h.Action = "stop"
	case ActRestore:
		h.Action, h.Outcome, h.FinishedAt = "restore", store.OutcomeDone, &now
	case ActFail:
		end.Outcome = store.OutcomeFailed
		if a.Reason != ReasonNodeOffline { // else from before it went offline
			end.Message = d.StatusMessage
		}
		h.Action, h.Reason, h.Outcome, h.OutcomeReason, h.Message, h.FinishedAt = "start", "", end.Outcome, end.Reason, end.Message, &now
	default: // ready, stopped
		return store.DecisionEnd{Outcome: store.OutcomeDone}, nil
	}
	return end, h
}

func retryAfter(failures int) time.Duration {
	return min(retryBase<<min(failures-1, 10), retryMax)
}

// warn reports a failed start that Decide does not give up because nothing
// else serves the model, or because another model needs the deployment.
func (c *Controller) warn(ctx context.Context, w *world, m *store.Model, v Replica, scaled bool, now time.Time) {
	held := scaled && v.Failed != "" && !v.Manual && w.replicas[v.ID].State == store.ReplicaStarting
	if !held {
		delete(c.warned, v.ID)
		return
	}
	if c.warned[v.ID] {
		return
	}
	c.warned[v.ID] = true
	for _, d := range w.deployments {
		if d.ID == v.ID {
			slog.Warn("autoscale", "model", m.Name, "deployment", d.Name, "start", v.Failed)
			c.alertFailed(ctx, m, d, v.Failed, now)
		}
	}
}

// alertFailed reports a failed start, once per deployment and day, under the
// same rule as a failed upstream. Delivery can be slow, so it does not hold
// up the loop.
func (c *Controller) alertFailed(ctx context.Context, m *store.Model, d *store.Deployment, reason string, now time.Time) {
	if c.Alerts == nil {
		return
	}
	if rules, err := c.Alerts.Rules(ctx); err != nil || !rules.UpstreamDown {
		return
	}
	why := map[string]string{ReasonNodeOffline: "节点离线", ReasonStartError: "容器出错", ReasonStartTimeout: "启动超时"}[reason]
	if d.StatusMessage != "" && reason != ReasonNodeOffline {
		why += "：" + d.StatusMessage
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		c.Alerts.Fire(ctx, "autoscale_failed", "autoscale_failed:"+d.ID+":"+now.Format("2006-01-02"),
			fmt.Sprintf("自动扩容失败：%s", d.Name),
			fmt.Sprintf("模型 %s 自动启动节点 %s 上的部署 %s 失败（%s），将改用其他已准备的部署，并在稍后重试。", m.Name, d.NodeName, d.Name, why), now)
	}()
}

// park mirrors the records in the balancer (see gateway/autoscale.go).
func (c *Controller) park(replicas map[string]*store.AutoscaleReplica) {
	want := map[string]bool{}
	for _, r := range replicas {
		if r.State != store.ReplicaActive {
			want[r.UpstreamID] = true
			c.Gateway.Balancer.SetParked(r.UpstreamID, true)
		}
	}
	for id := range c.parked {
		if !want[id] {
			c.Gateway.Balancer.SetParked(id, false)
		}
	}
	c.parked = want
}

// stale reports that the gateway's cached catalog shows another rotation
// state than the records, e.g. because it was loading during the last change.
func (c *Controller) stale(ctx context.Context, w *world) bool {
	models, err := c.Gateway.Catalog.Models(ctx)
	if err != nil {
		return false
	}
	want := map[string]string{}
	for _, r := range w.replicas {
		if r.State != store.ReplicaActive {
			want[r.UpstreamID] = r.State
		}
	}
	for _, m := range models {
		for _, u := range m.Upstreams {
			if u.AutoState != want[u.ID] {
				return true
			}
		}
	}
	return false
}

func (c *Controller) setStatus(s map[string]Status) {
	c.mu.Lock()
	c.status = s
	c.mu.Unlock()
}

// ReplicaView is one deployment of a model as shown in the console.
type ReplicaView struct {
	DeploymentID  string `json:"deployment_id"`
	Name          string `json:"name"`
	NodeName      string `json:"node_name"`
	Status        string `json:"status"` // the agent's report
	StatusMessage string `json:"status_message"`
	// State is "" while the deployment is not managed: scaling is off, or
	// Shared (registered for several models, or twice).
	State    string     `json:"state"`
	Shared   bool       `json:"shared"`
	Manual   bool       `json:"manual"`
	Since    *time.Time `json:"state_since"`
	Failures int        `json:"failures"`
	RetryAt  *time.Time `json:"retry_at"`
	Note     string     `json:"note"` // reason of the last failed start
}

// View returns the model's latest evaluation (nil when it is not scaled) and
// the deployments registered for it as enabled upstreams.
func (c *Controller) View(ctx context.Context, modelID string) (*Status, []ReplicaView, error) {
	w, err := c.load(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := []ReplicaView{}
	for _, d := range w.deployments {
		links := w.links[d.ID]
		mine := false
		for _, l := range links {
			mine = mine || l.model.ID == modelID && l.upstream.Enabled
		}
		if !mine {
			continue
		}
		v := ReplicaView{DeploymentID: d.ID, Name: d.Name, NodeName: d.NodeName, Status: d.Status, StatusMessage: d.StatusMessage, Shared: len(links) > 1}
		if r := w.replicas[d.ID]; r != nil && r.ModelID == modelID {
			v.State, v.Manual, v.Since, v.Failures, v.RetryAt, v.Note = r.State, r.Manual, &r.StateSince, r.Failures, r.RetryAt, r.Note
		}
		out = append(out, v)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if st, ok := c.status[modelID]; ok {
		return &st, out, nil
	}
	return nil, out, nil
}
