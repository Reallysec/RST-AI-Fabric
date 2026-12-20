// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"errors"
	"testing"
)

// Moving a deployment changes its node, GPUs and port, repoints the upstream
// registered for it (and no manual one), and keeps its placement; labels
// round-trip.
func TestMoveDeploymentDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `DELETE FROM models WHERE id = 'mdl_mv'; DELETE FROM deployments WHERE id = 'dep_mv'; DELETE FROM nodes WHERE id IN ('node_mv1', 'node_mv2')`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"node_mv1", "node_mv2"} {
		if err := st.CreateNode(ctx, &Node{ID: id, Name: id, TokenHash: id + "-hash"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetNodeLabels(ctx, "node_mv2", map[string]string{"zone": "b"}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.GetNode(ctx, "node_mv2"); err != nil || n.Labels["zone"] != "b" {
		t.Fatalf("labels = %+v, %v", n, err)
	}
	if err := st.SetNodeLabels(ctx, "node_none", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown node: %v", err)
	}

	d := &Deployment{NodeID: "node_mv1", DeploymentSpec: DeploymentSpec{ID: "dep_mv", Name: "mv", Image: "vllm/vllm-openai:latest",
		Model: "Qwen/Qwen2.5-0.5B-Instruct", ServedModelName: "mv", Port: 18300, GPUs: "0", DesiredState: "running",
		Args: []string{}, Env: map[string]string{DeploymentKeyEnv: "sk-dep-mv"}},
		Placement: &Placement{Auto: true, GPUs: 1, Failover: true}}
	if err := st.CreateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	m := &Model{ID: "mdl_mv", Name: "mv-model", Enabled: true, Aliases: []string{}, Upstreams: []Upstream{
		{ID: "ups_mv", URL: "http://10.0.0.1:18300/v1", UpstreamModel: "mv", APIKey: "sk-dep-mv", Weight: 1, Enabled: true},
		{ID: "ups_mv_manual", URL: "http://10.0.0.1:18300/v1", UpstreamModel: "mv", Weight: 1, Enabled: true},
	}}
	if err := st.CreateModel(ctx, m); err != nil {
		t.Fatal(err)
	}

	if err := st.MoveDeployment(ctx, "dep_mv", "node_mv2", "node_mv1", "1", 8000, "x", "t"); !errors.Is(err, ErrMoved) {
		t.Fatalf("wrong source node: %v", err)
	}
	if err := st.MoveDeployment(ctx, "dep_mv", "node_mv1", "node_mv2", "2,3", 18400, "10.0.0.2", "failover"); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetDeployment(ctx, "dep_mv")
	if err != nil || got.NodeID != "node_mv2" || got.GPUs != "2,3" || got.Port != 18400 || got.Status != "pending" ||
		got.Placement == nil || !got.Placement.Failover {
		t.Fatalf("moved = %+v, %v", got, err)
	}
	mm, err := st.GetModel(ctx, "mdl_mv")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range mm.Upstreams {
		want := map[string]string{"ups_mv": "http://10.0.0.2:18400/v1", "ups_mv_manual": "http://10.0.0.1:18300/v1"}[u.ID]
		if u.URL != want {
			t.Errorf("%s: url %s, want %s", u.ID, u.URL, want)
		}
	}

	// Saving without placement turns it off.
	got.Placement = nil
	if err := st.UpdateDeployment(ctx, got, false); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.GetDeployment(ctx, "dep_mv"); got.Placement != nil {
		t.Fatalf("placement = %+v", got.Placement)
	}
	if err := st.DeleteDeployment(ctx, "dep_mv"); err != nil {
		t.Fatal(err)
	}
}
