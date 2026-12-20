// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/edition"
	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Replicas copy a registered deployment onto other nodes and serve the same
// model under their own keys; lowering the count removes the newest ones and
// their upstreams, never the deployment copied.
func TestDeploymentReplicasDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	s.Gateway = gateway.New(gateway.NewCatalog(st), gateway.NewRecorder(st), st, time.Second, nil)
	s.Catalog = s.Gateway.Catalog
	s.License = edition.Community{}
	clean := func() {
		_, _ = st.DB.Exec(ctx, `DELETE FROM models WHERE name='rep-model'`)
		_, _ = st.DB.Exec(ctx, `DELETE FROM nodes WHERE id LIKE 'node_rep%'`)
	}
	clean()
	t.Cleanup(clean)
	for i, ip := range []string{"10.9.0.1", "10.9.0.2"} {
		id := "node_rep" + string(rune('a'+i))
		if err := st.CreateNode(ctx, &store.Node{ID: id, Name: id, TokenHash: id}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB.Exec(ctx, `UPDATE nodes SET last_seen_at=now(), agent_ip=$2, approved_host=$2,
			info='{"manage":true,"engines":["vllm"],"gpus":[{"index":0,"memory_total":24576},{"index":1,"memory_total":24576}]}' WHERE id=$1`, id, ip); err != nil {
			t.Fatal(err)
		}
	}
	call := func(h http.HandlerFunc, want int, body any, path ...string) string {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(b)))
		r.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(path); i += 2 {
			r.SetPathValue(path[i], path[i+1])
		}
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	type obj = map[string]any
	var created struct {
		Deployment store.Deployment `json:"deployment"`
	}
	_ = json.Unmarshal([]byte(call(s.createDeployment, 201, obj{"node_id": "node_repa", "name": "rep", "model": "Qwen/Qwen3-8B",
		"served_model_name": "rep-model", "port": 8000, "gpus": "0", "image": "vllm/vllm-openai:v1"})), &created)
	id := created.Deployment.ID
	call(s.registerDeployment, 201, obj{}, "id", id)

	var got struct {
		Items      []store.Deployment `json:"items"`
		Registered int                `json:"registered"`
	}
	_ = json.Unmarshal([]byte(call(s.setReplicas, 200, obj{"replicas": 3}, "id", id)), &got)
	if len(got.Items) != 3 || got.Items[0].ID != id || got.Registered != 1 {
		t.Fatalf("items %+v, want the deployment and two replicas", got.Items)
	}
	r2, r3 := got.Items[1], got.Items[2]
	if r2.NodeID != "node_repb" || r2.Name != "rep-r2" || r2.Placement == nil || r2.Placement.Group != id || !r2.Placement.Failover {
		t.Fatalf("first replica %+v: want rep-r2 on the node without one, in the group, failover on", r2)
	}
	if r3.Name != "rep-r3" || r3.NodeID == "" {
		t.Fatalf("second replica %+v", r3)
	}
	model := func() *store.Model {
		t.Helper()
		ms, err := st.ListModels(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range ms {
			if m.Name == "rep-model" {
				return m
			}
		}
		t.Fatal("model gone")
		return nil
	}
	ups := model().Upstreams
	keys := map[string]bool{}
	for _, u := range ups {
		keys[u.APIKey] = true
	}
	if len(ups) != 3 || len(keys) != 3 || !strings.HasPrefix(ups[1].URL, "http://10.9.0.2:") {
		t.Fatalf("upstreams %+v: want one per member, own keys, the replica at its node", ups)
	}
	// Editing a replica keeps it in its group, also when placement is turned off.
	call(s.updateDeployment, 200, obj{"placement": obj{"auto": true, "gpus": 1, "strategy": "spread"}}, "id", r2.ID)
	call(s.updateDeployment, 200, obj{"placement": nil}, "id", r3.ID)
	for _, rid := range []string{r2.ID, r3.ID} {
		if d, err := st.GetDeployment(ctx, rid); err != nil || d.Placement == nil || d.Placement.Group != id {
			t.Fatalf("%s after edit: %+v %v", rid, d.Placement, err)
		}
	}
	if d, _ := st.GetDeployment(ctx, r3.ID); d.Placement.Failover {
		t.Fatal("placement null must turn failover off")
	}
	// Replicas of a replica join the same group.
	_ = json.Unmarshal([]byte(call(s.setReplicas, 200, obj{"replicas": 2}, "id", r3.ID)), &got)
	if len(got.Items) != 2 || got.Items[0].ID != id || got.Items[1].ID != r2.ID || got.Registered != -1 {
		t.Fatalf("after lowering: %+v, want the deployment and rep-r2", got.Items)
	}
	if _, err := st.GetDeployment(ctx, r3.ID); err == nil {
		t.Fatal("rep-r3 still exists")
	}
	if n := len(model().Upstreams); n != 2 {
		t.Fatalf("%d upstreams, want 2", n)
	}
	call(s.setReplicas, 400, obj{"replicas": 9}, "id", id)
	// Only 4 GPUs: the third and fourth copies fit, a fifth does not.
	body := call(s.setReplicas, 400, obj{"replicas": 5}, "id", id)
	if !strings.Contains(body, "已有 4 个副本") {
		t.Fatalf("body %s", body)
	}
	_ = json.Unmarshal([]byte(call(s.setReplicas, 200, obj{"replicas": 1}, "id", id)), &got)
	if len(got.Items) != 1 || len(model().Upstreams) != 1 {
		t.Fatalf("after 1: %+v", got.Items)
	}
}
