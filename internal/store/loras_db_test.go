// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestValidateLoras(t *testing.T) {
	base := DeploymentSpec{Name: "d", Image: "vllm/vllm-openai:latest", Model: "org/m", ServedModelName: "m", Port: 8000, GPUs: "all", DesiredState: "running"}
	for _, tc := range []struct {
		engine string
		args   []string
		loras  []Lora
		want   string
	}{
		{loras: []Lora{{"a", "org/a"}, {"b", "/models/b"}}},
		{engine: EngineSGLang, loras: []Lora{{"a", "org/a"}}, want: "只支持 vLLM"},
		{loras: []Lora{{"a", "org/a"}, {"a", "org/b"}}, want: "重复"},
		{loras: []Lora{{"m", "org/a"}}, want: "重复"},
		{loras: []Lora{{"a", "/models/../etc"}}, want: "格式"},
		{loras: []Lora{{"a=b", "org/a"}}, want: "格式"},
		{loras: []Lora{{"--x", "org/a"}}, want: "格式"},
		{loras: []Lora{{"a", "org/a"}}, args: []string{"--lora_modules=x=y"}, want: "--lora-modules"},
		{args: []string{"--lora-modules", "x=org/x"}}, // set by hand before adapters existed
	} {
		sp := base
		sp.Engine, sp.Args, sp.Loras = tc.engine, tc.args, tc.loras
		if got := sp.Validate(); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q, want %q", tc, got, tc.want)
		}
	}
}

// Registered adapters follow a rename, and one that a model uses cannot be removed.
func TestLoraUpstreamsDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `DELETE FROM models WHERE id LIKE 'mdl_lora%'; DELETE FROM deployments WHERE node_id = 'node_lora'; DELETE FROM nodes WHERE id = 'node_lora'`); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateNode(ctx, &Node{ID: "node_lora", Name: "lora", TokenHash: "lora-hash"}); err != nil {
		t.Fatal(err)
	}
	d := &Deployment{NodeID: "node_lora", DeploymentSpec: DeploymentSpec{ID: "dep_lora", Name: "lora", Image: "vllm/vllm-openai:latest",
		Model: "org/m", ServedModelName: "base", Port: 18300, GPUs: "all", DesiredState: "running", Args: []string{},
		Env: map[string]string{DeploymentKeyEnv: "sk-dep-lora"}, Loras: []Lora{{"law", "org/law"}, {"med", "org/med"}}}}
	if err := st.CreateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetDeployment(ctx, d.ID); err != nil || !reflect.DeepEqual(got.Loras, d.Loras) {
		t.Fatalf("saved %+v %v", got, err)
	}
	up := func(id, model string) []Upstream {
		return []Upstream{{ID: id, URL: "http://gpu:18300/v1", UpstreamModel: model, APIKey: "sk-dep-lora", Weight: 1, Enabled: true}}
	}
	for _, m := range []*Model{
		{ID: "mdl_lora_b", Name: "lora-base", Enabled: true, Aliases: []string{}, Upstreams: up("ups_lora_b", "base")},
		{ID: "mdl_lora_l", Name: "lora-law", Enabled: true, Aliases: []string{}, Upstreams: up("ups_lora_l", "law")},
	} {
		if err := st.CreateModel(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	// med is not registered and can go; law is renamed; the port changes.
	d.Loras, d.Port = []Lora{{"law-v2", "org/law"}}, 18301
	if err := st.UpdateDeployment(ctx, d, false); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"mdl_lora_b": "base", "mdl_lora_l": "law-v2"} {
		m, err := st.GetModel(ctx, id)
		if err != nil || m.Upstreams[0].UpstreamModel != want || m.Upstreams[0].URL != "http://gpu:18301/v1" {
			t.Errorf("%s: %+v %v", id, m, err)
		}
	}
	d.Loras = nil
	var inUse *LoraInUseError
	if err := st.UpdateDeployment(ctx, d, false); !errors.As(err, &inUse) || inUse.Lora != "law-v2" || inUse.Model != "lora-law" {
		t.Fatalf("removing a used adapter: %v", err)
	}
	if got, _ := st.GetDeployment(ctx, d.ID); len(got.Loras) != 1 {
		t.Errorf("a refused change was saved: %+v", got.Loras)
	}
	if revs, err := st.ListDeploymentRevisions(ctx, d.ID); err != nil || len(revs) != 2 || len(revs[1].Spec.Loras) != 2 {
		t.Errorf("revisions %+v %v", revs, err)
	}
	if err := st.DeleteDeployment(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"mdl_lora_b", "mdl_lora_l"} {
		if m, err := st.GetModel(ctx, id); err != nil || len(m.Upstreams) != 0 {
			t.Errorf("upstream kept after delete: %+v %v", m, err)
		}
	}
}
