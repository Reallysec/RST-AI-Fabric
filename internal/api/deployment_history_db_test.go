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

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Saving records revisions, an earlier one can be restored, and exported
// deployments can be imported again. Secrets never leave the gateway and
// survive both.
func TestDeploymentHistoryDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	s.Catalog = gateway.NewCatalog(st)
	clean := func() { _, _ = st.DB.Exec(ctx, `DELETE FROM nodes WHERE id='node_hist'`) }
	clean()
	t.Cleanup(clean)
	if err := st.CreateNode(ctx, &store.Node{ID: "node_hist", Name: "hist", TokenHash: "hist"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(ctx, `UPDATE nodes SET info='{"manage":true,"engines":["vllm","sglang"]}' WHERE id='node_hist'`); err != nil {
		t.Fatal(err)
	}
	type answer struct {
		Deployment store.Deployment           `json:"deployment"`
		MissingEnv []string                   `json:"missing_env"`
		Revisions  []store.DeploymentRevision `json:"-"`
		Items      json.RawMessage            `json:"items"`
		Valid      bool                       `json:"valid"`
		Applied    int                        `json:"applied"`
	}
	call := func(h http.HandlerFunc, want int, body any, path ...string) (string, answer) {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPost, "/?node_id=node_hist", strings.NewReader(string(b)))
		r.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(path); i += 2 {
			r.SetPathValue(path[i], path[i+1])
		}
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body)
		}
		var a answer
		_ = json.Unmarshal(w.Body.Bytes(), &a)
		return w.Body.String(), a
	}
	type obj = map[string]any
	_, a := call(s.createDeployment, 201, obj{"node_id": "node_hist", "name": "qwen", "model": "Qwen/Qwen3-8B", "served_model_name": "qwen", "port": 8000,
		"image": "vllm/vllm-openai:v1", "args": []string{"--max-model-len", "8192"}, "env": obj{"HF_TOKEN": "hf_one", "TZ": "UTC"}})
	id := a.Deployment.ID
	saved := func() *store.Deployment {
		t.Helper()
		d, err := st.GetDeployment(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	depKey := saved().Env[store.DeploymentKeyEnv]
	revisions := func() []store.DeploymentRevision {
		t.Helper()
		body, a := call(s.listDeploymentRevisions, 200, nil, "id", id)
		if strings.Contains(body, "hf_") || strings.Contains(body, depKey) {
			t.Fatalf("secret in revisions: %s", body)
		}
		var revs []store.DeploymentRevision
		if err := json.Unmarshal(a.Items, &revs); err != nil {
			t.Fatal(err)
		}
		return revs
	}

	// Stopping and rotating a secret are not configuration changes to compare.
	call(s.updateDeployment, 200, obj{"desired_state": "stopped"}, "id", id)
	call(s.updateDeployment, 200, obj{"env": obj{"HF_TOKEN": "hf_two", "TZ": "UTC"}}, "id", id)
	if n := len(revisions()); n != 1 {
		t.Fatalf("%d revisions, want 1", n)
	}
	call(s.updateDeployment, 200, obj{"image": "vllm/vllm-openai:v2", "port": 8001, "args": []string{}}, "id", id)
	if revs := revisions(); len(revs) != 2 || revs[0].Number != 2 || revs[0].Spec.Image != "vllm/vllm-openai:v2" || revs[1].Spec.Env["HF_TOKEN"] != store.MaskedEnv || revs[1].Spec.Env["TZ"] != "UTC" {
		t.Fatalf("revisions = %+v", revs)
	}

	_, a = call(s.restoreDeploymentRevision, 200, nil, "id", id, "number", "1")
	d := saved()
	if d.Image != "vllm/vllm-openai:v1" || d.Port != 8000 || len(d.Args) != 2 || d.Env["HF_TOKEN"] != "hf_two" || d.Env[store.DeploymentKeyEnv] != depKey ||
		d.DesiredState != "stopped" || len(a.MissingEnv) != 0 {
		t.Fatalf("restored %+v, missing %v", d, a.MissingEnv)
	}
	if revs := revisions(); len(revs) != 3 || revs[0].RestoredFrom != 1 {
		t.Fatalf("revisions after restore = %+v", revs)
	}
	call(s.restoreDeploymentRevision, 404, nil, "id", id, "number", "9")
	call(s.updateDeployment, 200, obj{"env": obj{}}, "id", id)
	if _, a = call(s.restoreDeploymentRevision, 200, nil, "id", id, "number", "1"); len(a.MissingEnv) != 1 || a.MissingEnv[0] != "HF_TOKEN" {
		t.Fatalf("missing = %v", a.MissingEnv)
	}
	call(s.updateDeployment, 200, obj{"env": obj{"HF_TOKEN": "hf_two"}, "desired_state": "running"}, "id", id)

	file, _ := call(s.exportDeployments, 200, nil)
	if strings.Contains(file, "hf_") || strings.Contains(file, depKey) || strings.Contains(file, store.DeploymentKeyEnv) {
		t.Fatalf("secret in export: %s", file)
	}
	if body, a := call(s.importDeployments, 200, obj{"yaml": file}); !a.Valid || a.Applied != 0 || !strings.Contains(body, `"unchanged"`) {
		t.Fatalf("importing the export changed something: %s", body)
	}
	changed := strings.ReplaceAll(file, "vllm-openai:v1", "vllm-openai:v3") + `
  - name: second
    node: hist
    engine: sglang
    image: lmsysorg/sglang:v1
    model: Qwen/Qwen3-8B
    served_model_name: qwen
    port: 8000
    env:
      HF_TOKEN: "******"
      WORKERS: 2
`
	if body, a := call(s.importDeployments, 200, obj{"yaml": changed}); a.Valid || a.Applied != 0 || !strings.Contains(body, "端口已被其他部署占用") || saved().Image != "vllm/vllm-openai:v1" {
		t.Fatalf("port clash: %s", body)
	}
	changed = strings.Replace(changed, "lmsysorg/sglang:v1\n    model: Qwen/Qwen3-8B\n    served_model_name: qwen\n    port: 8000", "lmsysorg/sglang:v1\n    model: Qwen/Qwen3-8B\n    served_model_name: qwen\n    port: 8002", 1)
	if body, a := call(s.importDeployments, 200, obj{"yaml": changed, "dry_run": true}); !a.Valid || a.Applied != 0 || !strings.Contains(body, `"missing_env":["HF_TOKEN"]`) {
		t.Fatalf("dry run: %s", body)
	}
	if body, a := call(s.importDeployments, 200, obj{"yaml": changed}); a.Applied != 2 {
		t.Fatalf("import: %s", body)
	}
	if d = saved(); d.Image != "vllm/vllm-openai:v3" || d.Env["HF_TOKEN"] != "hf_two" || d.Env[store.DeploymentKeyEnv] != depKey {
		t.Fatalf("imported over %+v", d)
	}
	list, err := st.ListDeployments(ctx, "node_hist")
	if err != nil || len(list) != 2 || list[1].Env["WORKERS"] != "2" || list[1].Env[store.DeploymentKeyEnv] == "" || list[1].GPUs != "all" {
		t.Fatalf("created %+v, %v", list, err)
	}
	for _, bad := range []string{"", "a: [", "deployments:\n  - nmae: x", "version: 2\ndeployments: []"} {
		call(s.importDeployments, 400, obj{"yaml": bad})
	}
	if body, a := call(s.importDeployments, 200, obj{"yaml": "deployments: [{name: x, node: nowhere}]"}); a.Valid || !strings.Contains(body, "节点不存在") {
		t.Fatalf("unknown node: %s", body)
	}
}
