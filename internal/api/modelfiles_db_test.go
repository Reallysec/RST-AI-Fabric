// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Model files end to end through the handlers: old agents keep their
// heartbeat untouched, a new agent gets its tasks and reports progress,
// downloads are queued per node, deleting a model a running deployment uses
// is refused, and tasks can be canceled.
func TestModelFilesDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	clean := func() {
		_, _ = st.DB.Exec(ctx, `DELETE FROM deployments WHERE node_id IN ('node_mfa','node_mfb'); DELETE FROM nodes WHERE id IN ('node_mfa','node_mfb')`)
	}
	clean()
	t.Cleanup(clean)
	for _, id := range []string{"node_mfa", "node_mfb"} {
		if err := st.CreateNode(ctx, &store.Node{ID: id, Name: id, TokenHash: gateway.HashKey("fnd_" + id)}); err != nil {
			t.Fatal(err)
		}
	}
	type obj = map[string]any
	heartbeat := func(node string, body obj) map[string]json.RawMessage {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPost, "/api/agent/heartbeat", strings.NewReader(string(b)))
		r.Header.Set("Authorization", "Bearer fnd_"+node)
		w := httptest.NewRecorder()
		s.agentHeartbeat(w, r)
		if w.Code != 200 {
			t.Fatalf("heartbeat %d: %s", w.Code, w.Body)
		}
		var out map[string]json.RawMessage
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	call := func(h http.HandlerFunc, method, target string, body any, want int, path ...string) string {
		t.Helper()
		var rd *strings.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = strings.NewReader(string(b))
		} else {
			rd = strings.NewReader("")
		}
		r := httptest.NewRequest(method, target, rd)
		r.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(path); i += 2 {
			r.SetPathValue(path[i], path[i+1])
		}
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: status %d, want %d: %s", method, target, w.Code, want, w.Body)
		}
		return w.Body.String()
	}

	// An old managed agent: no model_files, no model_tasks in the answer.
	if out := heartbeat("node_mfa", obj{"hostname": "a", "info": obj{"manage": true, "engines": []string{"vllm"}}}); out["model_tasks"] != nil {
		t.Fatalf("old agent got model_tasks: %s", out["model_tasks"])
	}
	// Downloads need an agent that supports them.
	dl := obj{"node_ids": []string{"node_mfa"}, "model": "Qwen/Qwen2.5-0.5B-Instruct", "hf_token": "hf_secret"}
	if body := call(s.downloadModelFiles, "POST", "/", dl, 400); !strings.Contains(body, "agent_outdated") {
		t.Fatal(body)
	}
	newInfo := obj{"manage": true, "engines": []string{"vllm"}, "model_files": true}
	if out := heartbeat("node_mfa", obj{"hostname": "a", "info": newInfo}); string(out["model_tasks"]) != "[]" {
		t.Fatalf("new agent without tasks: %s", out["model_tasks"])
	}
	heartbeat("node_mfb", obj{"hostname": "b", "info": newInfo})

	for _, bad := range []obj{
		{"node_ids": []string{"node_mfa"}, "model": "../../etc"},
		{"node_ids": []string{"node_mfa"}, "model": "a/b", "source": "s3"},
		{"node_ids": []string{"node_mfa"}, "model": "a/b", "revision": "--x"},
		{"node_ids": []string{}, "model": "a/b"},
		{"node_ids": []string{"node_nope"}, "model": "a/b"},
	} {
		call(s.downloadModelFiles, "POST", "/", bad, 400)
	}
	dl["node_ids"] = []string{"node_mfa", "node_mfb"}
	var created struct {
		Tasks   []store.ModelFileTask `json:"tasks"`
		Skipped []string              `json:"skipped"`
	}
	body := call(s.downloadModelFiles, "POST", "/", dl, 201)
	_ = json.Unmarshal([]byte(body), &created)
	if len(created.Tasks) != 2 || strings.Contains(body, "hf_secret") {
		t.Fatalf("created: %s", body)
	}
	call(s.downloadModelFiles, "POST", "/", dl, 409) // both already have it

	// The agent gets its task (with the token) and reports progress, then the result.
	out := heartbeat("node_mfa", obj{"hostname": "a", "info": newInfo})
	var tasks []store.ModelTaskSpec
	_ = json.Unmarshal(out["model_tasks"], &tasks)
	if len(tasks) != 1 || tasks[0].Model != "Qwen/Qwen2.5-0.5B-Instruct" || tasks[0].HFToken != "hf_secret" {
		t.Fatalf("tasks: %s", out["model_tasks"])
	}
	id := tasks[0].ID
	heartbeat("node_mfa", obj{"hostname": "a", "info": newInfo, "model_tasks": []obj{{"id": id, "state": "downloading", "bytes": 4096}},
		"model_cache": obj{"scanned_at": "2026-12-13T10:00:00Z", "models": []obj{{"source": "huggingface", "model": "Qwen/Qwen2.5-0.5B-Instruct", "bytes": 4096, "complete": false}}}})
	var list struct {
		Supported bool                  `json:"supported"`
		Cache     *store.ModelCache     `json:"cache"`
		Tasks     []store.ModelFileTask `json:"tasks"`
	}
	_ = json.Unmarshal([]byte(call(s.listModelFiles, "GET", "/", nil, 200, "id", "node_mfa")), &list)
	if !list.Supported || list.Cache == nil || len(list.Cache.Models) != 1 || len(list.Tasks) != 1 || list.Tasks[0].Bytes != 4096 || list.Tasks[0].State != "downloading" {
		t.Fatalf("list: %+v", list)
	}
	out = heartbeat("node_mfa", obj{"hostname": "a", "info": newInfo, "model_tasks": []obj{{"id": id, "state": "done", "bytes": 9000}}})
	if string(out["model_tasks"]) != "[]" {
		t.Fatalf("finished task still sent: %s", out["model_tasks"])
	}

	// Delete: refused while a running deployment on the node uses the model.
	if _, err := st.DB.Exec(ctx, `INSERT INTO deployments (id, node_id, name, image, model, served_model_name, port, gpus, args, env, desired_state)
		VALUES ('dep_mf', 'node_mfa', 'mf', 'vllm/vllm-openai:latest', 'qwen/qwen2.5-0.5b-instruct', 'mf', 18400, '0', '{}', '{}', 'running')`); err != nil {
		t.Fatal(err)
	}
	q := "/?source=huggingface&model=" + url.QueryEscape("Qwen/Qwen2.5-0.5B-Instruct")
	if body := call(s.deleteModelFiles, "DELETE", q, nil, 409, "id", "node_mfa"); !strings.Contains(body, "model_in_use") {
		t.Fatal(body)
	}
	call(s.deleteModelFiles, "DELETE", "/?model="+url.QueryEscape("../../etc"), nil, 400, "id", "node_mfa")
	call(s.deleteModelFiles, "DELETE", "/?model="+url.QueryEscape("a/../../b"), nil, 400, "id", "node_mfa")
	if _, err := st.DB.Exec(ctx, `UPDATE deployments SET desired_state='stopped' WHERE id='dep_mf'`); err != nil {
		t.Fatal(err)
	}
	var del struct {
		Task store.ModelFileTask `json:"task"`
	}
	_ = json.Unmarshal([]byte(call(s.deleteModelFiles, "DELETE", q, nil, 202, "id", "node_mfa")), &del)
	if del.Task.Action != "delete" || del.Task.State != "queued" {
		t.Fatalf("delete: %+v", del.Task)
	}

	// Cancel: the task leaves the agent's list; a second cancel conflicts.
	call(s.cancelModelTask, "POST", "/", nil, 200, "id", del.Task.ID)
	call(s.cancelModelTask, "POST", "/", nil, 409, "id", del.Task.ID)
	call(s.cancelModelTask, "POST", "/", nil, 404, "id", "mft_nope")
	if out = heartbeat("node_mfa", obj{"hostname": "a", "info": newInfo, "model_tasks": []obj{{"id": del.Task.ID, "state": "deleting"}}}); string(out["model_tasks"]) != "[]" {
		t.Fatalf("canceled task revived: %s", out["model_tasks"])
	}
}
