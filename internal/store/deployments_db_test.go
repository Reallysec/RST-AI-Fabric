// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"errors"
	"testing"
)

// Editing or deleting a deployment repoints or removes only the upstreams
// registered for it; manual upstreams on the same host stay. A node with
// deployments cannot be deleted.
func TestDeploymentUpstreamsDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `DELETE FROM models WHERE id LIKE 'mdl_dut%'; DELETE FROM nodes WHERE id = 'node_dut'`); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateNode(ctx, &Node{ID: "node_dut", Name: "dut", TokenHash: "dut-hash"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(ctx, `UPDATE nodes SET agent_ip = '10.9.9.9' WHERE id = 'node_dut'`); err != nil {
		t.Fatal(err)
	}
	dep := func(id, name string, port int, key string) *Deployment {
		d := &Deployment{NodeID: "node_dut", DeploymentSpec: DeploymentSpec{ID: id, Name: name, Image: "vllm/vllm-openai:latest",
			Model: "Qwen/Qwen2.5-0.5B-Instruct", ServedModelName: name, Port: port, GPUs: "all", DesiredState: "running",
			Args: []string{}, Env: map[string]string{}}}
		if key != "" {
			d.Env[DeploymentKeyEnv] = key
		}
		if err := st.CreateDeployment(ctx, d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	keyed := dep("dep_dut_k", "keyed", 18100, "sk-dep-dut")
	if got, err := st.GetDeployment(ctx, keyed.ID); err != nil || got.Engine != EngineVLLM {
		t.Fatalf("default engine = %+v, %v", got, err)
	}
	keyed.Engine, keyed.HealthPath = EngineCustom, "/ready"
	if err := st.UpdateDeployment(ctx, keyed, false); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetDeployment(ctx, keyed.ID); err != nil || got.Engine != EngineCustom || got.Health() != "/ready" {
		t.Fatalf("saved engine = %+v, %v", got, err)
	}
	legacy := dep("dep_dut_l", "legacy", 18101, "")

	m := &Model{ID: "mdl_dut", Name: "dut-model", Enabled: true, Aliases: []string{}, Upstreams: []Upstream{
		// registered for keyed, via a host override
		{ID: "ups_dut_k", URL: "http://gpu.lan:18100/v1", UpstreamModel: "keyed", APIKey: "sk-dep-dut", Weight: 1, Enabled: true},
		// registered for legacy (node address, no key)
		{ID: "ups_dut_l", URL: "http://10.9.9.9:18101/v1", UpstreamModel: "legacy", Weight: 1, Enabled: true},
		// manual: same host and port as keyed, but not its key
		{ID: "ups_dut_m1", URL: "http://10.9.9.9:18100/v1", UpstreamModel: "keyed", Weight: 1, Enabled: true},
		// manual: same host as legacy, other port
		{ID: "ups_dut_m2", URL: "http://10.9.9.9:9000/v1", UpstreamModel: "legacy", Weight: 1, Enabled: true},
		// manual: legacy's URL but another model name
		{ID: "ups_dut_m3", URL: "http://10.9.9.9:18101/v1", UpstreamModel: "other", Weight: 1, Enabled: true},
	}}
	if err := st.CreateModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	ups := func() map[string]Upstream {
		t.Helper()
		got, err := st.GetModel(ctx, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Upstream{}
		for _, u := range got.Upstreams {
			out[u.ID] = u
		}
		return out
	}

	keyed.Port, keyed.ServedModelName = 18200, "keyed2"
	if err := st.UpdateDeployment(ctx, keyed, false); err != nil {
		t.Fatal(err)
	}
	legacy.Port = 18201
	if err := st.UpdateDeployment(ctx, legacy, false); err != nil {
		t.Fatal(err)
	}
	u := ups()
	if k := u["ups_dut_k"]; k.URL != "http://gpu.lan:18200/v1" || k.UpstreamModel != "keyed2" || k.APIKey != "sk-dep-dut" {
		t.Errorf("keyed upstream not repointed: %+v", k)
	}
	if l := u["ups_dut_l"]; l.URL != "http://10.9.9.9:18201/v1" || l.UpstreamModel != "legacy" {
		t.Errorf("legacy upstream not repointed: %+v", l)
	}
	for id, want := range map[string]string{"ups_dut_m1": "http://10.9.9.9:18100/v1", "ups_dut_m2": "http://10.9.9.9:9000/v1", "ups_dut_m3": "http://10.9.9.9:18101/v1"} {
		if u[id].URL != want {
			t.Errorf("manual upstream %s changed: %+v", id, u[id])
		}
	}

	// Saving a field keeps a desired state written since the read.
	stale, err := st.GetDeployment(ctx, keyed.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		set  bool
		want string
	}{{false, "running"}, {true, "stopped"}} {
		if _, err := st.DB.Exec(ctx, `UPDATE deployments SET desired_state='running', status='running' WHERE id=$1`, keyed.ID); err != nil {
			t.Fatal(err)
		}
		stale.Name, stale.DesiredState = "renamed", "stopped"
		if err := st.UpdateDeployment(ctx, stale, c.set); err != nil {
			t.Fatal(err)
		}
		if d, err := st.GetDeployment(ctx, keyed.ID); err != nil || d.Name != "renamed" || d.DesiredState != c.want || (d.Status == "pending") != c.set {
			t.Fatalf("setState %v: %+v %v", c.set, d, err)
		}
	}

	if err := st.DeleteNode(ctx, "node_dut"); !errors.Is(err, ErrNodeHasDeployments) {
		t.Fatalf("delete node with deployments: %v", err)
	}

	for _, id := range []string{keyed.ID, legacy.ID} {
		if err := st.DeleteDeployment(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	u = ups()
	if _, ok := u["ups_dut_k"]; ok {
		t.Error("keyed upstream kept after delete")
	}
	if _, ok := u["ups_dut_l"]; ok {
		t.Error("legacy upstream kept after delete")
	}
	if len(u) != 3 {
		t.Errorf("manual upstreams removed: %v", u)
	}
	if err := st.DeleteDeployment(ctx, keyed.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing deployment: %v", err)
	}

	if err := st.DeleteNode(ctx, "node_dut"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteNode(ctx, "node_dut"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing node: %v", err)
	}
	_, _ = st.DB.Exec(ctx, `DELETE FROM models WHERE id = 'mdl_dut'`)
}
