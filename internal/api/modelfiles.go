// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Model files on managed nodes (see store/modelfiles.go): the cache each agent
// reports, and download/delete tasks the agents run.

// agentModelFiles handles the model file part of a heartbeat: stores the
// agent's cache report and task statuses, and returns the node's unfinished
// tasks (an empty list, never nil: the agent cancels what is not in it).
func (s *Server) agentModelFiles(ctx context.Context, nodeID string, cache *store.ModelCache, sts []store.ModelTaskStatus) ([]store.ModelTaskSpec, error) {
	if cache != nil {
		if err := s.Store.SaveModelCache(ctx, nodeID, cache); err != nil {
			slog.Warn("save model cache", "node", nodeID, "err", err)
		}
	}
	if len(sts) > 100 {
		sts = sts[:100]
	}
	if err := s.Store.ReportModelTasks(ctx, nodeID, sts); err != nil {
		return nil, err
	}
	return s.Store.ActiveModelTasks(ctx, nodeID)
}

// modelFilesNode loads a node that can run model file tasks, or writes why not.
func (s *Server) modelFilesNode(w http.ResponseWriter, r *http.Request, id string) *store.Node {
	n, err := s.Store.GetNode(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "invalid", "节点不存在："+id)
		return nil
	}
	if err != nil {
		internalError(w, err)
		return nil
	}
	if !n.Info.Manage {
		writeError(w, http.StatusBadRequest, "not_managed", "该节点的 Agent 未开启远程管理（在节点上设置 RST_FABRIC_AGENT_MANAGE=1 后重启 agent）")
		return nil
	}
	if !n.Info.ModelFiles {
		writeError(w, http.StatusBadRequest, "agent_outdated", "该节点的 Agent 不支持模型文件管理（Kubernetes 集群或旧版 Agent，请先升级 Agent）："+n.Name)
		return nil
	}
	return n
}

// listModelFiles: GET /api/nodes/{id}/model-files.
func (s *Server) listModelFiles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	n, err := s.Store.GetNode(ctx, r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	cache, err := s.Store.GetModelCache(ctx, n.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	tasks, err := s.Store.ListModelTasks(ctx, n.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"supported": n.Info.Manage && n.Info.ModelFiles, "cache": cache, "tasks": tasks})
}

// downloadModelFiles: POST /api/model-files/downloads queues a download on
// each node. Nodes that already have an unfinished task for the model are
// skipped (409 if that is all of them).
func (s *Server) downloadModelFiles(w http.ResponseWriter, r *http.Request) {
	var in struct {
		NodeIDs    []string `json:"node_ids"`
		Source     string   `json:"source"`
		Model      string   `json:"model"`
		Revision   string   `json:"revision"`
		Image      string   `json:"image"`
		HFEndpoint string   `json:"hf_endpoint"`
		HFToken    string   `json:"hf_token"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Model, in.Revision, in.Image = strings.TrimSpace(in.Model), strings.TrimSpace(in.Revision), strings.TrimSpace(in.Image)
	in.HFEndpoint, in.HFToken = strings.TrimSpace(in.HFEndpoint), strings.TrimSpace(in.HFToken)
	if in.Source == "" {
		in.Source = store.ModelSourceHF
	}
	spec := store.ModelTaskSpec{ID: "x", Action: store.ModelTaskDownload, Source: in.Source, Model: in.Model, Revision: in.Revision,
		Image: in.Image, HFEndpoint: in.HFEndpoint, HFToken: in.HFToken}
	if msg := spec.Validate(); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	if len(in.NodeIDs) == 0 || len(in.NodeIDs) > 50 {
		writeError(w, http.StatusBadRequest, "invalid", "请选择 1–50 个节点")
		return
	}
	var nodes []*store.Node
	seen := map[string]bool{}
	for _, id := range in.NodeIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		n := s.modelFilesNode(w, r, id)
		if n == nil {
			return
		}
		nodes = append(nodes, n)
	}
	by := ""
	if u := currentUser(r); u != nil {
		by = u.Username
	}
	created, skipped := []*store.ModelFileTask{}, []string{}
	for _, n := range nodes {
		t := &store.ModelFileTask{ID: newID("mft_"), NodeID: n.ID, Action: store.ModelTaskDownload, Source: in.Source, Model: in.Model,
			Revision: in.Revision, Image: in.Image, HFEndpoint: in.HFEndpoint, HFToken: in.HFToken, CreatedBy: by}
		err := s.Store.CreateModelTask(r.Context(), t)
		if errors.Is(err, store.ErrModelTaskActive) {
			skipped = append(skipped, n.Name)
			continue
		}
		if err != nil {
			storeError(w, err)
			return
		}
		s.audit(r, "model_file.download", "node", n.ID, map[string]string{"task": t.ID, "source": t.Source, "model": t.Model, "revision": t.Revision, "hf_endpoint": t.HFEndpoint})
		created = append(created, t)
	}
	if len(created) == 0 {
		writeError(w, http.StatusConflict, "task_active", "该节点上已有这个模型的未完成任务")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"tasks": created, "skipped": skipped})
}

// deleteModelFiles: DELETE /api/nodes/{id}/model-files?source=&model= queues
// removing a model from the node's cache, unless a running deployment on the
// node uses it.
func (s *Server) deleteModelFiles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	source, model := q.Get("source"), q.Get("model")
	if source == "" {
		source = store.ModelSourceHF
	}
	if msg := store.ValidateModelRef(source, model); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	n := s.modelFilesNode(w, r, r.PathValue("id"))
	if n == nil {
		return
	}
	deps, err := s.Store.ListDeployments(ctx, n.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	for _, d := range deps {
		if d.DesiredState == "running" && strings.EqualFold(strings.TrimSpace(d.Model), model) {
			writeError(w, http.StatusConflict, "model_in_use", "该模型正被运行中的部署使用，请先停止或删除该部署："+d.Name)
			return
		}
	}
	by := ""
	if u := currentUser(r); u != nil {
		by = u.Username
	}
	t := &store.ModelFileTask{ID: newID("mft_"), NodeID: n.ID, Action: store.ModelTaskDelete, Source: source, Model: model, CreatedBy: by}
	if err := s.Store.CreateModelTask(ctx, t); errors.Is(err, store.ErrModelTaskActive) {
		writeError(w, http.StatusConflict, "task_active", "该节点上已有这个模型的未完成任务")
		return
	} else if err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "model_file.delete", "node", n.ID, map[string]string{"task": t.ID, "source": source, "model": model})
	writeJSON(w, http.StatusAccepted, map[string]any{"task": t})
}

// cancelModelTask: POST /api/model-files/tasks/{id}/cancel.
func (s *Server) cancelModelTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.Store.CancelModelTask(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrModelTaskFinal) {
		writeError(w, http.StatusConflict, "task_finished", "任务已结束")
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "model_file.cancel", "node", t.NodeID, map[string]string{"task": t.ID, "action": t.Action, "model": t.Model})
	writeJSON(w, http.StatusOK, map[string]any{"task": t})
}
