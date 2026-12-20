// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/autoscale"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// The default maximum covers every deployment that can be scaled, and one that
// is scaled down is not registered for another model.
func TestAutoscaleDeploymentsDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	clean := func() {
		_, _ = st.DB.Exec(ctx, `DELETE FROM models WHERE name LIKE 'asreg%'; DELETE FROM nodes WHERE id='node_asreg'`)
	}
	clean()
	t.Cleanup(clean)
	if err := st.CreateNode(ctx, &store.Node{ID: "node_asreg", Name: "asreg", TokenHash: "asreg"}); err != nil {
		t.Fatal(err)
	}
	m := &store.Model{ID: "mdl_asreg", Name: "asreg", Enabled: true, Aliases: []string{}}
	for i := range 5 {
		id := fmt.Sprintf("asreg%d", i)
		if err := st.CreateDeployment(ctx, &store.Deployment{NodeID: "node_asreg", DeploymentSpec: store.DeploymentSpec{ID: "dep_" + id, Name: id,
			Image: "vllm/vllm-openai", Model: "m", ServedModelName: "m", Port: 18500 + i, GPUs: "all", Args: []string{}, DesiredState: "running",
			Env: map[string]string{store.DeploymentKeyEnv: "sk-" + id}}}); err != nil {
			t.Fatal(err)
		}
		m.Upstreams = append(m.Upstreams, store.Upstream{ID: "ups_" + id, URL: fmt.Sprintf("http://127.0.0.1:%d/v1", 18500+i), UpstreamModel: "m",
			APIKey: "sk-" + id, Weight: 1, Enabled: true})
	}
	if err := st.CreateModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	s.Autoscale = autoscale.New(st, s.Gateway, nil)
	call := func(h http.HandlerFunc, id, body string) (int, string) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		h(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := call(s.putAutoscale, m.ID, `{"enabled":true}`); code != 200 || !strings.Contains(body, `"max_replicas":5`) {
		t.Fatalf("default maximum: %d %s", code, body)
	}

	for _, state := range []string{store.ReplicaStopped, store.ReplicaStarting, store.ReplicaDraining} {
		if err := st.CreateReplica(ctx, &store.AutoscaleReplica{DeploymentID: "dep_asreg0", ModelID: m.ID, UpstreamID: "ups_asreg0",
			State: state, StateSince: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if code, body := call(s.registerDeployment, "dep_asreg0", `{"model_name":"asreg-other","host":"127.0.0.1"}`); code != http.StatusConflict || !strings.Contains(body, "自动伸缩") {
			t.Fatalf("%s: %d %s", state, code, body)
		}
		if err := st.DeleteReplica(ctx, "dep_asreg0"); err != nil {
			t.Fatal(err)
		}
	}
	models, err := st.ListModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range models {
		if x.Name == "asreg-other" {
			t.Fatal("registered although it is scaled down")
		}
	}
}

func TestAutoscaleSettingDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	clean := func() { _, _ = st.DB.Exec(ctx, `DELETE FROM models WHERE id='mdl_asapi'`) }
	clean()
	t.Cleanup(clean)
	m := &store.Model{ID: "mdl_asapi", Name: "asapi", Enabled: true, Aliases: []string{},
		Upstreams: []store.Upstream{{ID: "ups_asapi", URL: "http://127.0.0.1:1/v1", UpstreamModel: "m", Weight: 1, Enabled: true}}}
	if err := st.CreateModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	s.Autoscale = autoscale.New(st, s.Gateway, nil)
	call := func(h http.HandlerFunc, id, body string) (int, autoscaleView) {
		r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		h(w, r)
		var v autoscaleView
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, v
	}

	if code, v := call(s.getAutoscale, m.ID, ""); code != 200 || !reflect.DeepEqual(v.Config, store.DefaultAutoscale(0)) || v.Config.MaxReplicas != 2 || v.Config.Enabled {
		t.Fatalf("default: %d %+v", code, v)
	}
	for _, bad := range []string{`{"min_replicas":0}`, `{"min_replicas":3,"max_replicas":2}`, `{"max_replicas":65}`, `{"scale_up_load":0}`,
		`{"scale_up_seconds":1}`, `{"scale_down_seconds":5}`, `{"scale_up_queue_ms":5}`, `{"scale_up_ttft_ms":-1}`, `{"schedule_lead_minutes":121}`,
		`{"schedule":[{"days":[1],"from":"8:00","to":"18:00","min_replicas":1}]}`, `{"schedule":[{"days":[1],"from":"08:00","to":"24:00","min_replicas":1}]}`,
		`{"schedule":[{"days":[],"from":"08:00","to":"18:00","min_replicas":1}]}`, `{"schedule":[{"days":[0],"from":"08:00","to":"18:00","min_replicas":1}]}`,
		`{"schedule":[{"days":[1],"from":"08:00","to":"18:00","min_replicas":3}]}`} {
		if code, _ := call(s.putAutoscale, m.ID, bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, _ := call(s.putAutoscale, "mdl_none", `{}`); code != http.StatusNotFound {
		t.Errorf("unknown model: %d", code)
	}
	if code, v := call(s.putAutoscale, m.ID, `{"enabled":true,"max_replicas":4}`); code != 200 || !v.Config.Enabled || v.Config.MaxReplicas != 4 || v.Config.ScaleUpLoad != 16 {
		t.Fatalf("save: %d %+v", code, v)
	}

	// The windows are replaced as a whole, and kept when they are not sent.
	if code, v := call(s.putAutoscale, m.ID, `{"scale_up_ttft_ms":3000,"schedule":[{"days":[1,2],"from":"08:00","to":"18:00","min_replicas":3}]}`); code != 200 || len(v.Config.Schedule) != 1 {
		t.Fatalf("schedule: %d %+v", code, v)
	}
	if code, _ := call(s.putAutoscale, m.ID, `{"schedule":[{"from":"09:00","to":"18:00","min_replicas":3}]}`); code != http.StatusBadRequest {
		t.Fatalf("days taken from the old window: %d", code)
	}
	if code, v := call(s.putAutoscale, m.ID, `{"scale_up_load":17}`); code != 200 || len(v.Config.Schedule) != 1 || v.Config.Schedule[0].From != "08:00" || v.Config.ScaleUpTTFTMS != 3000 {
		t.Fatalf("kept: %d %+v", code, v)
	}
	if code, v := call(s.putAutoscale, m.ID, `{"schedule":[]}`); code != 200 || len(v.Config.Schedule) != 0 {
		t.Fatalf("cleared: %d %+v", code, v)
	}

	// Paged history, newest first.
	if _, err := st.DB.Exec(ctx, `INSERT INTO autoscale_history (model_id, deployment_id, deployment, node, action, reason, value, limit_value, outcome, created_at)
		SELECT 'mdl_asapi', 'd', 'd'||i, 'n', 'start', 'load', i, 10, 'done', now() FROM generate_series(1,5) i`); err != nil {
		t.Fatal(err)
	}
	hr := httptest.NewRequest(http.MethodGet, "/?page=2&page_size=2", nil)
	hr.SetPathValue("id", m.ID)
	hw := httptest.NewRecorder()
	s.autoscaleHistory(hw, hr)
	var page struct {
		Items []store.AutoscaleDecision
		Total int
	}
	if err := json.Unmarshal(hw.Body.Bytes(), &page); err != nil || page.Total != 5 || len(page.Items) != 2 || page.Items[0].Deployment != "d3" || *page.Items[0].Value != 3 {
		t.Fatalf("history: %d %s", hw.Code, hw.Body)
	}

	// Saving the model rewrites its upstreams; the rotation state stays.
	if err := st.CreateNode(ctx, &store.Node{ID: "node_asapi", Name: "asapi", TokenHash: "asapi"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = st.DB.Exec(ctx, `DELETE FROM nodes WHERE id='node_asapi'`) })
	if err := st.CreateDeployment(ctx, &store.Deployment{NodeID: "node_asapi", DeploymentSpec: store.DeploymentSpec{ID: "dep_asapi", Name: "asapi",
		Image: "vllm/vllm-openai", Model: "m", ServedModelName: "m", Port: 18400, GPUs: "all", Args: []string{}, DesiredState: "stopped"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateReplica(ctx, &store.AutoscaleReplica{DeploymentID: "dep_asapi", ModelID: m.ID, UpstreamID: "ups_asapi",
		State: store.ReplicaDraining, Manual: true, StateSince: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetModel(ctx, m.ID); err != nil || got.Upstreams[0].AutoState != store.ReplicaDraining || !got.Upstreams[0].Enabled {
		t.Fatalf("after saving the model: %+v %v", got.Upstreams, err)
	}
	if code, _ := call(s.resumeAutoscale, m.ID, ""); code != 200 {
		t.Fatalf("resume: %d", code)
	}
	if recs, _ := st.ListReplicas(ctx); recs["dep_asapi"].Manual {
		t.Fatal("still manual after resume")
	}
}
