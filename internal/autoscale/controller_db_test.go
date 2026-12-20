// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package autoscale

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// replica is a fake GPU node with one vLLM deployment on it. Like a stopped
// container, it drops connections while it is not up.
type replica struct {
	id, node string
	srv      *httptest.Server
	up       atomic.Bool
	served   atomic.Int32
	hold     chan struct{} // requests saying "hold" wait for it
	// What the agent finds when it starts the container.
	loading, broken bool
	// Serving, but too busy to answer the agent's health check in time.
	busy bool
}

type env struct {
	t    *testing.T
	st   *store.Store
	gw   *gateway.Gateway
	c    *Controller
	now  time.Time
	reps []*replica
}

const testModel = "mdl_as"

// newEnv prepares n deployments of one model in a disposable database
// (RST_FABRIC_TEST_DATABASE_URL): the first running, the others stopped.
func newEnv(t *testing.T, n int, cfg store.AutoscaleConfig) *env {
	dsn := os.Getenv("RST_FABRIC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("RST_FABRIC_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, st: st, now: time.Now()}
	clean := `DELETE FROM models WHERE id LIKE 'mdl_as%'; DELETE FROM nodes WHERE id LIKE 'node_as%'; DELETE FROM audit_logs WHERE target_id LIKE 'mdl_as%'`
	e.exec(clean)
	t.Cleanup(func() { _, _ = st.DB.Exec(ctx, clean) })

	m := &store.Model{ID: testModel, Name: "as-model", Enabled: true, Aliases: []string{}}
	for i := range n {
		r := &replica{id: fmt.Sprintf("dep_as%d", i), node: fmt.Sprintf("node_as%d", i), hold: make(chan struct{})}
		r.srv = httptest.NewServer(r)
		t.Cleanup(r.srv.Close)
		e.reps = append(e.reps, r)
		if err := st.CreateNode(ctx, &store.Node{ID: r.node, Name: r.node, TokenHash: r.node}); err != nil {
			t.Fatal(err)
		}
		e.exec(`UPDATE nodes SET agent_ip='127.0.0.1', approved_host='127.0.0.1', info='{"manage":true}' WHERE id=$1`, r.node)
		e.online(i, true)
		u, _ := url.Parse(r.srv.URL)
		port, _ := strconv.Atoi(u.Port())
		d := &store.Deployment{NodeID: r.node, DeploymentSpec: store.DeploymentSpec{ID: r.id, Name: fmt.Sprintf("as%d", i), Image: "vllm/vllm-openai:latest",
			Model: "Qwen/Qwen3-8B", ServedModelName: "qwen", Port: port, GPUs: "all", Args: []string{}, DesiredState: "stopped",
			Env: map[string]string{store.DeploymentKeyEnv: "sk-" + r.id}}}
		if i == 0 {
			d.DesiredState = "running"
		}
		if err := st.CreateDeployment(ctx, d); err != nil {
			t.Fatal(err)
		}
		m.Upstreams = append(m.Upstreams, store.Upstream{ID: fmt.Sprintf("ups_as%d", i), URL: r.srv.URL + "/v1", UpstreamModel: "qwen",
			APIKey: "sk-" + r.id, Weight: 1, Enabled: true})
	}
	if err := st.CreateModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	if err := st.PutAutoscale(ctx, testModel, cfg); err != nil {
		t.Fatal(err)
	}
	e.agents()
	e.restart()
	return e
}

func (r *replica) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	if !r.up.Load() {
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
		return
	}
	if strings.HasSuffix(q.URL.Path, "/models") {
		return
	}
	body, _ := io.ReadAll(q.Body)
	r.served.Add(1)
	if strings.Contains(string(body), "hold") {
		<-r.hold
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"`+r.id+`"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.st.DB.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

// restart replaces the gateway process: everything in memory is gone.
func (e *env) restart() {
	cat := gateway.NewCatalog(e.st)
	e.gw = gateway.New(cat, gateway.NewRecorder(e.st), e.st, time.Second, nil)
	e.c = New(e.st, e.gw, nil)
}

func (e *env) online(i int, on bool) {
	seen := time.Now().Add(24 * time.Hour) // the test clock runs ahead of the real one
	if !on {
		seen = time.Now().Add(-time.Hour)
	}
	e.exec(`UPDATE nodes SET last_seen_at=$2 WHERE id=$1`, e.reps[i].node, seen)
}

// agents lets every online node converge on its desired state and report.
func (e *env) agents() {
	e.t.Helper()
	ctx := context.Background()
	for _, r := range e.reps {
		n, err := e.st.GetNode(ctx, r.node)
		if err != nil {
			e.t.Fatal(err)
		}
		if !n.Online {
			continue
		}
		specs, err := e.st.Specs(ctx, r.node)
		if err != nil {
			e.t.Fatal(err)
		}
		for _, sp := range specs {
			s := store.DeploymentStatus{ID: sp.ID, Status: "stopped"}
			if sp.DesiredState == "running" {
				switch {
				case r.broken:
					s.Status, s.Message = "error", "CUDA out of memory"
				case r.loading, r.busy:
					s.Status = "starting"
				default:
					s.Status = "running"
				}
			}
			r.up.Store(s.Status == "running" || s.Status == "starting" && !r.loading)
			if err := e.st.ReportDeployments(ctx, r.node, []store.DeploymentStatus{s}); err != nil {
				e.t.Fatal(err)
			}
		}
	}
}

// step runs the controller for d of test time, the agents after every tick.
func (e *env) step(d time.Duration) {
	e.t.Helper()
	for end := e.now.Add(d); e.now.Before(end); {
		e.now = e.now.Add(tickEvery)
		if err := e.c.tick(context.Background(), e.now); err != nil {
			e.t.Fatal(err)
		}
		e.agents()
	}
}

func (e *env) upstreams() []store.Upstream {
	e.t.Helper()
	m, err := e.gw.Catalog.Model(context.Background(), "as-model")
	if err != nil || m == nil {
		e.t.Fatal(m, err)
	}
	return m.Upstreams
}

// want checks each deployment's record, desired state and what the gateway routes to.
func (e *env) want(what string, states ...string) {
	e.t.Helper()
	ctx := context.Background()
	recs, err := e.st.ListReplicas(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	ups := e.upstreams()
	for i, r := range e.reps {
		d, err := e.st.GetDeployment(ctx, r.id)
		if err != nil {
			e.t.Fatal(err)
		}
		if recs[r.id] == nil || recs[r.id].State != states[i] || d.DesiredState != store.DesiredFor(states[i]) {
			e.t.Fatalf("%s: deployment %d: record %+v, desired %s; want %s", what, i, recs[r.id], d.DesiredState, states[i])
		}
		if ups[i].Routable() != (states[i] == store.ReplicaActive) {
			e.t.Fatalf("%s: deployment %d is %s but routable=%v", what, i, states[i], ups[i].Routable())
		}
	}
}

// busy puts n requests in flight through the balancer and returns their end.
func (e *env) busy(n int) func() {
	e.t.Helper()
	var ends []func()
	for range n {
		_, done, ok := e.gw.Balancer.Pick(e.upstreams(), nil, e.now)
		if !ok {
			e.t.Fatal("no upstream")
		}
		ends = append(ends, done)
	}
	return func() {
		for _, f := range ends {
			f()
		}
	}
}

// chat sends one request through the gateway and returns the answering deployment.
func (e *env) chat(content string) string {
	w := httptest.NewRecorder()
	e.gw.ServePlayground(w, httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"as-model","messages":[{"role":"user","content":"`+content+`"}]}`)))
	for _, r := range e.reps {
		if w.Code == 200 && strings.Contains(w.Body.String(), r.id) {
			return r.id
		}
	}
	return fmt.Sprintf("%d %s", w.Code, w.Body)
}

func (e *env) events() []string {
	e.t.Helper()
	list, err := e.st.AutoscaleEvents(context.Background(), testModel, 100)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for i := len(list) - 1; i >= 0; i-- {
		var d struct{ Deployment, Reason string }
		_ = json.Unmarshal(list[i].Detail, &d)
		out = append(out, strings.TrimPrefix(list[i].Action, "autoscale.")+" "+d.Deployment+" "+d.Reason)
	}
	return out
}

// history returns the decisions, oldest first.
func (e *env) history() []store.AutoscaleDecision {
	e.t.Helper()
	list, total, err := e.st.AutoscaleHistory(context.Background(), testModel, 1, 500)
	if err != nil || total != len(list) {
		e.t.Fatal(total, len(list), err)
	}
	slices.Reverse(list)
	return list
}

const (
	on   = store.ReplicaActive
	wait = store.ReplicaStarting
	dr   = store.ReplicaDraining
	off  = store.ReplicaStopped
)

func TestScaleCycleDB(t *testing.T) {
	e := newEnv(t, 2, cfg(1, 2))
	e.step(tickEvery)
	e.want("adopted", on, off)

	e.reps[1].loading = true
	end := e.busy(12)
	e.step(90 * time.Second)
	e.want("scaled up", on, wait)
	for range 10 { // the new replica is still loading
		if got := e.chat("hi"); got != "dep_as0" {
			t.Fatalf("answered by %s", got)
		}
	}
	e.step(10 * time.Minute)
	e.want("slow start", on, wait)
	e.reps[1].loading = false
	e.step(2 * tickEvery)
	e.want("loaded", on, on)
	end()

	// Both idle: one is drained. A request on it finishes; new ones go elsewhere.
	answer := make(chan string)
	e.step(4 * time.Minute)
	for e.reps[1].served.Load() == 0 { // until one is held by the replica that will be stopped
		go func() { answer <- e.chat("hold") }()
		deadline := time.Now().Add(5 * time.Second)
		for held := e.reps[0].served.Load() + e.reps[1].served.Load(); e.reps[0].served.Load()+e.reps[1].served.Load() == held; {
			if time.Now().After(deadline) {
				t.Fatal("request did not arrive")
			}
			time.Sleep(time.Millisecond)
		}
		if e.reps[1].served.Load() == 0 {
			e.reps[0].hold <- struct{}{}
			<-answer
		}
	}
	e.exec(`UPDATE autoscale_replicas SET state='draining', state_since=$1 WHERE deployment_id='dep_as1'`, e.now)
	e.step(5 * time.Minute)
	e.want("request running", on, dr)
	for range 10 {
		if got := e.chat("hi"); got != "dep_as0" {
			t.Fatalf("during the drain answered by %s", got)
		}
	}
	if !e.reps[1].up.Load() {
		t.Fatal("stopped with a request in flight")
	}
	close(e.reps[1].hold)
	if got := <-answer; got != "dep_as1" {
		t.Fatalf("drained request: %s", got)
	}
	e.step(quietAfter + 2*tickEvery)
	e.want("drained", on, off)
	if e.reps[1].up.Load() {
		t.Fatal("container still up")
	}
	if got := e.chat("hi"); got != "dep_as0" {
		t.Fatalf("after the stop answered by %s", got)
	}
	ev := strings.Join(e.events(), ", ")
	if ev != "start as1 load, ready as1 ready, stop as1 drained" {
		t.Fatalf("audit: %s", ev)
	}
}

// A queued request may hold a model snapshot from before the drain.
func TestDrainBeatsStaleSnapshotDB(t *testing.T) {
	e := newEnv(t, 2, cfg(1, 2))
	e.exec(`UPDATE deployments SET desired_state='running'`)
	e.agents()
	e.step(tickEvery)
	old := e.upstreams()
	e.step(6 * time.Minute)
	drained := 0
	for i, u := range e.upstreams() {
		if !u.Routable() {
			drained++
			for range 5 {
				if got, done, ok := e.gw.Balancer.Pick(old, nil, e.now); !ok || got.ID == old[i].ID {
					t.Fatalf("picked the draining replica: %v %v", got.ID, ok)
				} else {
					done()
				}
			}
		}
	}
	if drained != 1 {
		t.Fatalf("%d replicas out of rotation", drained)
	}
}

func TestRestartInMidDrainDB(t *testing.T) {
	setup := func(t *testing.T) *env {
		e := newEnv(t, 2, cfg(1, 2))
		e.exec(`UPDATE deployments SET desired_state='running'`)
		e.agents()
		e.step(tickEvery)
		e.want("both running", on, on)
		hold := e.busy(2) // keeps the drain open
		e.step(5*time.Minute + 2*tickEvery)
		states := []string{on, on}
		for i, u := range e.upstreams() {
			if u.AutoState == dr {
				states[i] = dr
			}
		}
		if states[0] == states[1] {
			t.Fatalf("no drain: %v", e.events())
		}
		_ = hold // these requests die with the process
		e.restart()
		return e
	}
	draining := func(e *env) int {
		for i, u := range e.upstreams() {
			if u.AutoState == dr {
				return i
			}
		}
		return -1
	}

	t.Run("goes on", func(t *testing.T) {
		e := setup(t)
		// Before the controller has run once, the new process already avoids it.
		i := draining(e)
		if i < 0 {
			t.Fatal("rotation state lost in the restart")
		}
		for range 10 {
			if got := e.chat("hi"); got != e.reps[1-i].id {
				t.Fatalf("answered by %s", got)
			}
		}
		// The old process may still be finishing requests: not stopped at once.
		e.step(tickEvery)
		if !e.reps[i].up.Load() {
			t.Fatal("stopped right after the restart")
		}
		// The engine still reports a request: keep waiting.
		for range 24 {
			e.gw.Balancer.SetStats(fmt.Sprintf("ups_as%d", i), gateway.EngineStats{Running: 1, At: e.now})
			e.step(tickEvery)
		}
		if !e.reps[i].up.Load() {
			t.Fatal("stopped although the engine is busy")
		}
		e.step(quietAfter + 3*tickEvery)
		states := []string{on, on}
		states[i] = off
		e.want("finished after the restart", states...)
	})
	t.Run("is cancelled by load", func(t *testing.T) {
		e := setup(t)
		e.step(tickEvery)
		defer e.busy(12)()
		e.step(tickEvery)
		e.want("back in rotation", on, on)
	})
	t.Run("is cancelled by turning scaling off", func(t *testing.T) {
		e := setup(t)
		c := cfg(1, 2)
		c.Enabled = false
		if err := e.st.PutAutoscale(context.Background(), testModel, c); err != nil {
			t.Fatal(err)
		}
		e.step(2 * tickEvery)
		if recs, _ := e.st.ListReplicas(context.Background()); len(recs) != 0 {
			t.Fatalf("records left: %v", recs)
		}
		for _, u := range e.upstreams() {
			if !u.Routable() {
				t.Fatalf("%s still out of rotation", u.ID)
			}
		}
	})
}

func TestFailedStartTriesAnotherDB(t *testing.T) {
	e := newEnv(t, 4, cfg(1, 4))
	e.reps[1].broken = true
	e.online(2, false)
	e.step(tickEvery)
	defer e.busy(50)()
	e.step(4 * time.Minute)
	e.want("as1 fails, as2 is offline", on, off, off, on)
	if ev := strings.Join(e.events(), ", "); !strings.HasPrefix(ev, "start as1 load, fail as1 start_error, start as3 load, ready as3 ready") {
		t.Fatalf("audit: %s", ev)
	}

	// The load stays and only the broken one is left: it is retried with
	// growing pauses (5, 10, 20 minutes ...), not in a loop.
	e.step(time.Hour)
	starts := 0
	for _, ev := range e.events() {
		if strings.HasPrefix(ev, "start as1") {
			starts++
		}
	}
	if starts < 3 || starts > 5 {
		t.Fatalf("%d starts of the broken deployment in an hour: %v", starts, e.events())
	}
}

func TestNodeLossDB(t *testing.T) {
	e := newEnv(t, 2, cfg(1, 1))
	e.step(tickEvery)
	// A single failed request ejects for 30s: no reason to start a container.
	e.gw.Balancer.MarkFailed("ups_as0", e.now)
	e.step(45 * time.Second)
	e.want("short failure", on, off)

	for range 24 { // what the prober does while the node is down
		e.gw.Balancer.MarkFailed("ups_as0", e.now)
		e.step(tickEvery)
	}
	e.want("replaced", on, on)
	// It comes back: one too many, and only one is stopped.
	e.step(30*time.Second + quietAfter + 5*tickEvery)
	recs, _ := e.st.ListReplicas(context.Background())
	if a, b := recs["dep_as0"].State, recs["dep_as1"].State; (a == on) == (b == on) {
		t.Fatalf("after the recovery: %s, %s", a, b)
	}
}

func TestManualActionsWinDB(t *testing.T) {
	e := newEnv(t, 3, cfg(1, 3))
	ctx := context.Background()
	admin := func(i int, desired string) { // as PATCH /api/deployments/{id} does
		t.Helper()
		d, err := e.st.GetDeployment(ctx, e.reps[i].id)
		if err != nil {
			t.Fatal(err)
		}
		d.DesiredState = desired
		if err := e.st.UpdateDeployment(ctx, d, true); err != nil {
			t.Fatal(err)
		}
		e.agents()
	}
	e.step(tickEvery)
	admin(1, "running")
	e.step(2 * tickEvery)
	e.want("started by hand", on, on, off)

	// Idle: the deployment the controller owns goes, the manual one stays.
	e.step(8 * time.Minute)
	e.want("manual start kept", off, on, off)

	// Stopped by hand: not started again, another one takes over.
	admin(1, "stopped")
	e.step(4 * tickEvery)
	e.want("manual stop kept", on, off, off)
	end := e.busy(50)
	e.step(5 * time.Minute)
	e.want("scaled without it", on, off, on)
	end()

	if err := e.st.ResumeReplicas(ctx, testModel); err != nil {
		t.Fatal(err)
	}
	defer e.busy(50)()
	e.step(3 * time.Minute)
	e.want("handed back", on, on, on)

	// An admin's stop between the evaluation and the write is not overwritten.
	recs, _ := e.st.ListReplicas(ctx)
	r := *recs["dep_as2"]
	r.State = dr
	admin(2, "stopped")
	if err := e.st.MoveReplica(ctx, &r, on, store.DecisionEnd{Outcome: store.OutcomeDone}, &store.AutoscaleDecision{Action: "stop"}); err != store.ErrReplicaChanged {
		t.Fatalf("got %v", err)
	}
	for _, h := range e.history() {
		if h.Action == "stop" && h.DeploymentID == "dep_as2" {
			t.Fatalf("recorded although nothing was done: %+v", h)
		}
	}
}

// Scaling that is off leaves everything as it was, also for a deployment that
// serves two models.
func TestNotManagedDB(t *testing.T) {
	c := cfg(1, 2)
	c.Enabled = false
	e := newEnv(t, 2, c)
	e.step(time.Minute)
	if recs, _ := e.st.ListReplicas(context.Background()); len(recs) != 0 {
		t.Fatalf("managed while off: %v", recs)
	}
	for _, u := range e.upstreams() {
		if !u.Routable() {
			t.Fatalf("%s out of rotation while off", u.ID)
		}
	}

	ctx := context.Background()
	if err := e.st.PutAutoscale(ctx, testModel, cfg(1, 2)); err != nil {
		t.Fatal(err)
	}
	u := e.upstreams()[0]
	u.ID = "ups_as_other"
	if err := e.st.CreateModel(ctx, &store.Model{ID: "mdl_as2", Name: "as-other", Enabled: true, Aliases: []string{}, Upstreams: []store.Upstream{u}}); err != nil {
		t.Fatal(err)
	}
	e.step(tickEvery)
	recs, _ := e.st.ListReplicas(ctx)
	if recs["dep_as0"] != nil || recs["dep_as1"] == nil {
		t.Fatalf("shared deployment managed: %v", recs)
	}
}

// Turning scaling on takes no serving replica out, whatever the agent last
// reported about it.
func TestAdoptServingReplicaDB(t *testing.T) {
	for _, online := range []bool{true, false} {
		e := newEnv(t, 2, cfg(1, 2))
		e.reps[0].busy = true
		e.agents()
		e.online(0, online)
		for range 24 {
			e.step(tickEvery)
			e.want("busy replica", on, off)
			if got := e.chat("hi"); got != "dep_as0" {
				t.Fatalf("online=%v: %s", online, got)
			}
		}
		if ev := e.events(); len(ev) > 0 {
			t.Fatalf("online=%v: %v", online, ev)
		}
	}

	// On an offline node, the report of a replica that does not answer is
	// outdated: it is treated as lost, not as a failed start, and not stopped.
	e := newEnv(t, 1, cfg(1, 1))
	e.reps[0].busy = true
	e.agents()
	e.online(0, false)
	e.reps[0].up.Store(false)
	e.step(time.Hour)
	e.want("unreachable", on)
}

// A replica that loads for long is the model's only one: never given up.
func TestLastReplicaIsNotStoppedDB(t *testing.T) {
	e := newEnv(t, 1, cfg(1, 1))
	e.reps[0].loading = true
	e.agents()
	e.step(tickEvery)
	e.want("loading", wait)
	e.step(startTimeout + time.Minute)
	e.want("slow", wait)
	e.online(0, false)
	e.step(10 * time.Minute)
	e.want("node offline", wait)
	e.online(0, true)
	e.reps[0].loading = false
	e.agents()
	e.step(2 * tickEvery)
	e.want("loaded", on)
}

// After a gateway outage every heartbeat and every stored time is old.
func TestRestartAfterOutageDB(t *testing.T) {
	t.Run("while starting", func(t *testing.T) {
		e := newEnv(t, 2, cfg(2, 2))
		e.reps[1].loading = true
		e.step(2 * tickEvery)
		e.want("starting", on, wait)

		e.now = e.now.Add(time.Hour)
		e.online(0, false)
		e.online(1, false)
		e.restart()
		e.step(30 * time.Second)
		e.want("before the first heartbeats", on, wait)
		e.online(0, true)
		e.online(1, true)
		e.step(5 * time.Minute)
		e.want("still loading", on, wait)
		e.reps[1].loading = false
		e.step(2 * tickEvery)
		e.want("loaded", on, on)
		for _, ev := range e.events() {
			if strings.HasPrefix(ev, "fail") {
				t.Fatalf("%v", e.events())
			}
		}

		// A node that stays away is given up as before.
		e.exec(`UPDATE autoscale_replicas SET state='starting' WHERE deployment_id='dep_as1'`)
		e.reps[1].up.Store(false)
		e.online(1, false)
		e.restart()
		e.step(lostAfter + 2*tickEvery)
		e.want("node lost", on, off)
	})
	t.Run("while draining", func(t *testing.T) {
		e := newEnv(t, 2, cfg(1, 2))
		e.exec(`UPDATE deployments SET desired_state='running'`)
		e.agents()
		e.step(tickEvery)
		e.exec(`UPDATE autoscale_replicas SET state='draining', state_since=$1 WHERE deployment_id='dep_as1'`, e.now)
		e.now = e.now.Add(time.Hour)
		e.restart()
		e.step(quietAfter + 3*tickEvery)
		e.want("drain finished", on, off)
	})
}

// Disabling and enabling a model or an upstream neither forgets a manual stop
// nor routes to a stopped container.
func TestDisabledKeepsRecordDB(t *testing.T) {
	for _, what := range []string{"models", "model_upstreams"} {
		e := newEnv(t, 3, cfg(1, 3))
		e.step(tickEvery)
		e.exec(`UPDATE deployments SET desired_state='running' WHERE id='dep_as1'`)
		e.agents()
		e.step(2 * tickEvery)
		e.exec(`UPDATE deployments SET desired_state='stopped' WHERE id='dep_as1'`)
		e.step(2 * tickEvery)
		e.want("stopped by hand", on, off, off)

		where := map[string]string{"models": "id", "model_upstreams": "model_id"}[what]
		e.exec(`UPDATE ` + what + ` SET enabled=false WHERE ` + where + `='mdl_as'`)
		e.gw.Catalog.Invalidate()
		e.step(time.Minute)
		e.exec(`UPDATE ` + what + ` SET enabled=true WHERE ` + where + `='mdl_as'`)
		e.gw.Catalog.Invalidate()
		e.want(what+" enabled again, before the next evaluation", on, off, off)

		end := e.busy(50)
		e.step(10 * time.Minute)
		e.want(what+" scaled up", on, off, on)
		end()
		if recs, _ := e.st.ListReplicas(context.Background()); !recs["dep_as1"].Manual {
			t.Fatalf("%s: manual mark lost", what)
		}

		// The record goes with the upstream.
		e.exec(`DELETE FROM model_upstreams WHERE id='ups_as1'`)
		e.step(tickEvery)
		if recs, _ := e.st.ListReplicas(context.Background()); recs["dep_as1"] != nil {
			t.Fatalf("%s: record of a removed upstream kept", what)
		}
	}
}

// A deployment that gets a second model while it is scaled down or draining
// is brought back before it is let go.
func TestSharedWhileOutOfServiceDB(t *testing.T) {
	for _, state := range []string{off, dr} {
		e := newEnv(t, 2, cfg(1, 2))
		if state == dr {
			e.exec(`UPDATE deployments SET desired_state='running'`)
			e.agents()
		}
		e.step(tickEvery)
		if state == dr {
			e.exec(`UPDATE autoscale_replicas SET state='draining', state_since=$1 WHERE deployment_id='dep_as1'`, e.now)
		}
		u := e.upstreams()[1]
		u.ID = "ups_as_other"
		ctx := context.Background()
		if err := e.st.CreateModel(ctx, &store.Model{ID: "mdl_as2", Name: "as-other", Enabled: true, Aliases: []string{}, Upstreams: []store.Upstream{u}}); err != nil {
			t.Fatal(err)
		}
		e.step(10 * time.Minute)
		d, err := e.st.GetDeployment(ctx, "dep_as1")
		if err != nil || d.DesiredState != "running" || !e.reps[1].up.Load() {
			t.Fatalf("%s: not brought back: %+v %v", state, d, err)
		}
		if recs, _ := e.st.ListReplicas(ctx); recs["dep_as1"] != nil {
			t.Fatalf("%s: still managed: %+v", state, recs["dep_as1"])
		}
		for _, u := range e.upstreams() {
			if !u.Routable() {
				t.Fatalf("%s: %s out of rotation", state, u.ID)
			}
		}
	}
}

// The history answers why something was started or stopped, how it ended and
// how long a start took.
func TestHistoryDB(t *testing.T) {
	e := newEnv(t, 3, cfg(1, 3))
	ctx := context.Background()
	e.reps[1].broken = true
	e.reps[2].loading = true
	e.step(tickEvery)
	end := e.busy(12)
	e.step(5 * time.Minute)
	e.want("second start", on, off, wait)
	h := e.history()
	if len(h) != 2 {
		t.Fatalf("%+v", h)
	}
	if a := h[0]; a.Deployment != "as1" || a.Node != "node_as1" || a.Action != "start" || a.Reason != ReasonLoad || a.Value == nil || *a.Value != 12 || *a.Limit != 10 ||
		a.Outcome != store.OutcomeFailed || a.OutcomeReason != ReasonStartError || a.Message != "CUDA out of memory" || a.FinishedAt == nil {
		t.Fatalf("failed start: %+v", a)
	}
	if a := h[1]; a.Deployment != "as2" || a.Outcome != store.OutcomePending || a.FinishedAt != nil {
		t.Fatalf("start under way: %+v", a)
	}

	// It survives a restart, and the time taken runs on.
	e.restart()
	e.step(2 * time.Minute)
	e.reps[2].loading = false
	e.step(2 * tickEvery)
	h = e.history()
	if a := h[1]; a.Outcome != store.OutcomeDone || a.FinishedAt.Sub(a.CreatedAt) < 5*time.Minute {
		t.Fatalf("finished start: %+v", a)
	}
	if d, err := e.st.SlowestStart(ctx, testModel); err != nil || d < 5*time.Minute || d > 10*time.Minute {
		t.Fatalf("slowest start: %v %v", d, err)
	}
	end()

	// Idle: a stop, cancelled by new load.
	e.exec(`UPDATE deployments SET desired_state='stopped' WHERE id='dep_as1'`)
	e.step(5*time.Minute + 2*tickEvery)
	defer e.busy(30)()
	e.step(2 * tickEvery)
	h = e.history()
	if len(h) < 4 {
		t.Fatalf("%+v", h)
	}
	stop, restore := h[2], h[3]
	if stop.Action != "stop" || stop.Reason != ReasonIdle || stop.Outcome != store.OutcomeCancelled || stop.OutcomeReason != ReasonLoad ||
		restore.Action != "restore" || restore.Reason != ReasonLoad || restore.Outcome != store.OutcomeDone {
		t.Fatalf("stop %+v\nrestore %+v", stop, restore)
	}

	// Old entries go, and one whose deployment is gone does not stay open.
	e.exec(`INSERT INTO autoscale_history (model_id, deployment_id, deployment, node, action, reason, outcome, created_at) VALUES
		('mdl_as','dep_gone','gone','n','start','load','pending',$1), ('mdl_as','dep_gone','old','n','start','load','done',$2)`, e.now, e.now.Add(-100*24*time.Hour))
	if err := e.st.CleanAutoscaleHistory(ctx, e.now.Add(-store.AutoscaleHistoryRetention), e.now); err != nil {
		t.Fatal(err)
	}
	h = e.history()
	if a := h[len(h)-1]; a.Deployment != "gone" || a.Outcome != store.OutcomeCancelled || a.OutcomeReason != store.CancelledRemoved {
		t.Fatalf("%+v", a)
	}
}

// A state that lasts (no free deployment) is shown, not written every time.
func TestBlockedIsNotLoggedDB(t *testing.T) {
	e := newEnv(t, 2, cfg(1, 2))
	e.step(tickEvery)
	e.online(1, false)
	defer e.busy(50)()
	e.step(20 * time.Minute)
	if h := e.history(); len(h) != 0 {
		t.Fatalf("%+v", h)
	}
	st, _, err := e.c.View(context.Background(), testModel)
	if err != nil || st.Note != NoteNoReplica || !slices.Equal(st.Blocked, []Blocker{{"dep_as1", BlockedOffline}}) {
		t.Fatalf("%+v %v", st, err)
	}
}

// Waiting times from before a replica joined, or from before a restart, do
// not start another one.
func TestWaitingTimeDB(t *testing.T) {
	c := cfg(1, 3)
	c.ScaleUpTTFTMS, c.ScaleUpSeconds = 1000, 10
	e := newEnv(t, 3, c)
	e.step(tickEvery)
	slow := func(d time.Duration) {
		for range int(d / tickEvery) {
			for range 3 {
				e.gw.Signals.ObserveTTFT(testModel, 4*time.Second, e.now)
			}
			e.step(tickEvery)
		}
	}
	e.busy(3) // in flight until the restart
	slow(45 * time.Second)
	e.step(2 * tickEvery)
	e.want("first answer to slow replies", on, on, off)
	if h := e.history(); len(h) != 1 || h[0].Reason != ReasonTTFT || *h[0].Value != 4000 || *h[0].Limit != 1000 {
		t.Fatalf("%+v", h)
	}
	e.step(time.Minute)
	e.want("no new slow reply", on, on, off)

	slow(20 * time.Second)
	e.restart()
	e.step(time.Minute)
	e.want("after a restart", on, on, off)
	e.busy(3)
	slow(time.Minute)
	e.step(2 * tickEvery)
	e.want("still slow", on, on, on)
}

func TestScheduleDB(t *testing.T) {
	c := cfg(1, 3)
	e := newEnv(t, 3, c)
	e.step(tickEvery)
	from := e.now.Add(20 * time.Minute)
	c.Schedule = []store.AutoscaleWindow{{Days: []int{1, 2, 3, 4, 5, 6, 7}, From: from.Format("15:04"), To: from.Add(time.Hour).Format("15:04"), MinReplicas: 3}}
	c.ScheduleLeadMinutes = 10
	if err := e.st.PutAutoscale(context.Background(), testModel, c); err != nil {
		t.Fatal(err)
	}
	// Stopped by hand: the window leaves it alone.
	e.exec(`UPDATE deployments SET desired_state='running' WHERE id='dep_as2'`)
	e.step(2 * tickEvery)
	e.exec(`UPDATE deployments SET desired_state='stopped' WHERE id='dep_as2'`)
	e.step(5 * time.Minute)
	e.want("long before", on, off, off)
	e.step(8 * time.Minute)
	e.want("loaded before it begins", on, on, off)
	if h := e.history(); len(h) != 1 || h[0].Reason != ReasonSchedule || *h[0].Limit != 3 {
		t.Fatalf("%+v", h)
	}
	e.step(50 * time.Minute)
	e.want("idle in the window", on, on, off)
	e.step(30 * time.Minute)
	recs, _ := e.st.ListReplicas(context.Background())
	if a, b := recs["dep_as0"].State, recs["dep_as1"].State; (a == on) == (b == on) {
		t.Fatalf("after the window: %s, %s", a, b)
	}
}

// Every automatic action has a label on the audit page, in both languages.
func TestActionLabels(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		b, err := os.ReadFile("../../web/src/lib/i18n/" + lang + ".ts")
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range []string{ActStart, ActReady, ActFail, ActDrain, ActRestore, ActStop} {
			if !strings.Contains(string(b), `"`+a+`":`) {
				t.Errorf("%s.ts: no label for %s", lang, a)
			}
		}
	}
}
