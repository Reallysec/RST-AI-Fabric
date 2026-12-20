// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

type deploymentInput struct {
	NodeID          *string           `json:"node_id"`
	Name            *string           `json:"name"`
	Image           *string           `json:"image"`
	Model           *string           `json:"model"`
	ServedModelName *string           `json:"served_model_name"`
	Port            *int              `json:"port"`
	GPUs            *string           `json:"gpus"`
	Args            []string          `json:"args"`
	Env             map[string]string `json:"env"`
	DesiredState    *string           `json:"desired_state"`
	Engine          *string           `json:"engine"`
	HealthPath      *string           `json:"health_path"`
	Loras           []store.Lora      `json:"loras"`
	GPUCount        *int              `json:"gpu_count"`
	GPUType         *string           `json:"gpu_type"`
	// Placement: with node_id "auto" on create, the gateway picks the node
	// and GPUs. On update it only changes what failover will do; null turns
	// it off for good, the deployment staying where it is.
	Placement    *store.Placement `json:"placement"`
	placementSet bool
}

func (in *deploymentInput) UnmarshalJSON(b []byte) error {
	type plain deploymentInput
	if err := json.Unmarshal(b, (*plain)(in)); err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	_, in.placementSet = raw["placement"]
	return nil
}

func (in *deploymentInput) apply(d *store.Deployment) {
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = strings.TrimSpace(*src)
		}
	}
	set(&d.Name, in.Name)
	set(&d.Image, in.Image)
	set(&d.Model, in.Model)
	set(&d.ServedModelName, in.ServedModelName)
	set(&d.GPUs, in.GPUs)
	set(&d.DesiredState, in.DesiredState)
	set(&d.Engine, in.Engine)
	set(&d.HealthPath, in.HealthPath)
	set(&d.GPUType, in.GPUType)
	if in.Port != nil {
		d.Port = *in.Port
	}
	if in.GPUCount != nil {
		d.GPUCount = *in.GPUCount
	}
	if in.Args != nil {
		d.Args = []string{}
		for _, a := range in.Args {
			if a = strings.TrimSpace(a); a != "" {
				d.Args = append(d.Args, a)
			}
		}
	}
	if in.Env != nil {
		d.Env = in.Env
	}
	if in.placementSet {
		// The replica group is set by the server only (replicas.go): an
		// edit keeps it, and turning placement off on a replica only turns
		// its failover off, so it stays in its group.
		var old *store.Placement
		if d.Placement != nil && d.Placement.Group != "" {
			c := *d.Placement
			old = &c
		}
		d.Placement = in.Placement
		switch {
		case d.Placement != nil && old != nil:
			d.Placement.Group = old.Group
		case d.Placement != nil:
			d.Placement.Group = ""
		case old != nil:
			old.Failover = false
			d.Placement = old
		}
	}
	if in.Loras != nil {
		d.Loras = nil
		for _, l := range in.Loras {
			d.Loras = append(d.Loras, store.Lora{Name: strings.TrimSpace(l.Name), Path: strings.TrimSpace(l.Path)})
		}
	}
}

const (
	msgOldAgent     = "该节点的 Agent 版本较旧，只能运行 vLLM，请先升级 Agent"
	msgOldAgentLora = "该节点的 Agent 版本较旧，不支持 LoRA 适配器，请先升级 Agent"
	msgNotCluster   = "该节点不是 K8s 集群，请选择 GPU 编号而不是数量"
)

// checkNode verifies the node can run d (agent management on, image allowed).
func (s *Server) checkNode(ctx context.Context, d *store.Deployment) (string, error) {
	nodes, err := s.Store.ListNodes(ctx)
	if err != nil {
		return "", err
	}
	for _, n := range nodes {
		if n.ID != d.NodeID {
			continue
		}
		if msg := refuseEngine(n.Info, d); msg != "" {
			return msg, nil
		}
		if n.Info.Cluster != nil && d.GPUCount == 0 {
			return "部署到 K8s 集群需要填写 GPU 数量", nil
		}
		return checkMIG(n.Info, d.GPUs), nil
	}
	return "节点不存在", nil
}

// refuseEngine says why the node cannot run d's engine, image and adapters,
// "" if it can (checkNode and automatic placement).
func refuseEngine(info store.NodeInfo, d *store.Deployment) string {
	if !info.Manage && info.Pending != nil {
		return "该节点的远程管理还没有获得允许，请在节点详情页确认"
	}
	if !info.Manage {
		return "该节点的 Agent 未开启远程管理（在节点上设置 RST_FABRIC_AGENT_MANAGE=1 后重启 agent）"
	}
	if !info.Runs(d.EngineName()) {
		if len(info.Engines) == 0 {
			return msgOldAgent
		}
		return "该节点未允许自定义引擎（在节点上设置 RST_FABRIC_ALLOW_CUSTOM_ENGINE=1 后重启 agent）"
	}
	if len(d.Loras) > 0 && !info.Loras {
		return msgOldAgentLora
	}
	if info.Cluster == nil && d.GPUCount > 0 {
		return msgNotCluster
	}
	if len(info.AllowedImages) > 0 && !slices.ContainsFunc(info.AllowedImages, func(p string) bool {
		return d.Image == p || strings.HasPrefix(d.Image, p+":") || strings.HasPrefix(d.Image, p+"@")
	}) {
		return "该节点只允许运行这些镜像：" + strings.Join(info.AllowedImages, "、")
	}
	return ""
}

// checkMIG says why the node cannot run a selection with MIG slices ("0:1")
// or whole GPUs that have MIG enabled, "" if it can.
func checkMIG(info store.NodeInfo, gpus string) string {
	if info.Cluster != nil || gpus == "all" {
		return ""
	}
	ids, enabled := map[string]bool{}, map[string]bool{}
	for _, g := range info.GPUs {
		for _, m := range g.MIG {
			ids[m.ID] = true
			enabled[strconv.Itoa(g.Index)] = true
		}
	}
	for _, id := range strings.Split(gpus, ",") {
		if strings.Contains(id, ":") && !ids[id] {
			return "该节点没有 MIG 切片 " + id + "（Agent 1.2.24 起上报 MIG 切片）"
		}
		if enabled[id] {
			return "GPU " + id + " 已开启 MIG，请选择它的切片"
		}
	}
	return ""
}

func (s *Server) listDeployments(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListDeployments(r.Context(), r.URL.Query().Get("node_id"))
	if err != nil {
		internalError(w, err)
		return
	}
	for _, d := range list {
		hideDeploymentKey(d)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

// specsForAgent returns the node's deployments as its agent can handle them.
// An agent from before engines or adapters existed ignores them and would
// replace the container with a plain vLLM one, for example after it was
// downgraded. It gets an image no node allows instead: it then reports an
// error and leaves the container alone, and can still stop it. blocked has the
// reason for those deployments.
func specsForAgent(specs []store.DeploymentSpec, info store.NodeInfo) (out []store.DeploymentSpec, blocked map[string]string) {
	blocked = map[string]string{}
	for i, sp := range specs {
		msg := ""
		switch {
		case len(info.Engines) == 0 && sp.EngineName() != store.EngineVLLM:
			msg = msgOldAgent
		case !info.Loras && len(sp.Loras) > 0:
			msg = msgOldAgentLora
		case info.Cluster == nil && sp.GPUCount > 0: // the token of a cluster moved to a Docker host
			msg = msgNotCluster
		default:
			continue
		}
		specs[i].Image = "agent-upgrade-required"
		if sp.DesiredState == "running" {
			blocked[sp.ID] = msg
		}
	}
	return specs, blocked
}

// newDeploymentKey returns a random API key for a new deployment.
func newDeploymentKey() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "sk-dep-" + hex.EncodeToString(b)
}

// hideDeploymentKey removes the API key from a deployment shown in the
// console (the agent receives it through Store.Specs).
func hideDeploymentKey(d *store.Deployment) {
	delete(d.Env, store.DeploymentKeyEnv)
}

func (s *Server) saveDeployment(w http.ResponseWriter, r *http.Request, d *store.Deployment, in *deploymentInput, create bool) {
	prevKey := d.Env[store.DeploymentKeyEnv]
	in.apply(d)
	if saved := s.storeDeployment(w, r, d, prevKey, create, in.DesiredState != nil); saved != nil {
		status := http.StatusOK
		if create {
			status = http.StatusCreated
		}
		writeJSON(w, status, map[string]any{"deployment": saved})
	}
}

// storeDeployment checks and saves d and returns it as the console may see
// it, or answers the request with the error and returns nil. setState: see
// Store.UpdateDeployment.
func (s *Server) storeDeployment(w http.ResponseWriter, r *http.Request, d *store.Deployment, prevKey string, create, setState bool) *store.Deployment {
	// The console never sees the key, so it cannot send it back: new
	// deployments get one, existing ones keep theirs. Deployments created
	// before keys existed stay keyless (their upstreams have no key).
	if d.Env == nil {
		d.Env = map[string]string{}
	}
	if create {
		d.Env[store.DeploymentKeyEnv] = newDeploymentKey()
	} else if prevKey != "" {
		d.Env[store.DeploymentKeyEnv] = prevKey
	}
	code, msg, err := s.checkDeployment(r.Context(), d, create)
	if err != nil {
		internalError(w, err)
		return nil
	}
	if msg != "" {
		writeError(w, http.StatusBadRequest, code, msg)
		return nil
	}
	if u := currentUser(r); u != nil {
		d.ChangedBy = u.Username
	}
	action := "deployment.update"
	if create {
		err, action = s.Store.CreateDeployment(r.Context(), d), "deployment.create"
	} else {
		err = s.Store.UpdateDeployment(r.Context(), d, setState)
	}
	if err != nil {
		storeError(w, err)
		return nil
	}
	if !create {
		// UpdateDeployment may have repointed registered upstreams (port or
		// served model name changed).
		s.Catalog.Invalidate()
	}
	saved, err := s.Store.GetDeployment(r.Context(), d.ID)
	if err != nil {
		internalError(w, err)
		return nil
	}
	hideDeploymentKey(saved)
	detail := map[string]any{"node_id": d.NodeID, "name": d.Name, "engine": saved.Engine, "image": d.Image,
		"model": d.Model, "port": d.Port, "gpus": d.GPUs, "desired_state": saved.DesiredState}
	if d.GPUCount > 0 {
		detail["gpus"] = strings.TrimSpace(fmt.Sprintf("%d %s", d.GPUCount, d.GPUType))
	}
	if d.RestoredFrom > 0 {
		detail["restored_from"] = d.RestoredFrom
	}
	s.audit(r, action, "deployment", d.ID, detail)
	return saved
}

// checkDeployment reports why d cannot be saved; msg is "" when it can.
func (s *Server) checkDeployment(ctx context.Context, d *store.Deployment, create bool) (code, msg string, err error) {
	if msg := d.DeploymentSpec.Validate(); msg != "" {
		return "invalid", msg, nil
	}
	if msg := d.Placement.Validate(); msg != "" {
		return "invalid", msg, nil
	}
	// Stopping must always work, also when the node can no longer run d; it is
	// checked again when it is started.
	if create || d.DesiredState == "running" {
		msg, err := s.checkNode(ctx, d)
		return "node_not_ready", msg, err
	}
	return "", "", nil
}

func (s *Server) createDeployment(w http.ResponseWriter, r *http.Request) {
	var in deploymentInput
	if !decode(w, r, &in) {
		return
	}
	d := &store.Deployment{DeploymentSpec: store.DeploymentSpec{ID: newID("dep_"), Image: "vllm/vllm-openai:latest", GPUs: "all",
		DesiredState: "running", Args: []string{}, Env: map[string]string{}}}
	if in.NodeID == nil {
		writeError(w, http.StatusBadRequest, "invalid", "请选择节点")
		return
	}
	d.NodeID = *in.NodeID
	if d.NodeID != nodeAuto {
		s.saveDeployment(w, r, d, &in, true)
		return
	}
	// Automatic: the node, GPUs and port come from place. The lock keeps a
	// concurrent placement (or failover) from taking the same GPUs.
	in.apply(d)
	if d.Placement == nil || !d.Placement.Auto {
		writeError(w, http.StatusBadRequest, "invalid", "自动选择节点需要填写放置设置（GPU 数量）")
		return
	}
	if msg := d.Placement.Validate(); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	s.placeMu.Lock()
	defer s.placeMu.Unlock()
	nodes, err := s.Store.ListNodes(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	deps, err := s.Store.ListDeployments(r.Context(), "")
	if err != nil {
		internalError(w, err)
		return
	}
	at, msg := place(d, nodes, deps, "")
	if at == nil {
		writeError(w, http.StatusBadRequest, "node_not_ready", msg)
		return
	}
	d.NodeID, d.GPUs, d.Port = at.node.ID, at.gpus, at.port
	in.NodeID, in.GPUs, in.Port = nil, nil, nil // already applied, not to be overwritten
	s.saveDeployment(w, r, d, &in, true)
}

// nodeAuto as node_id asks the gateway to place a new deployment.
const nodeAuto = "auto"

func (s *Server) updateDeployment(w http.ResponseWriter, r *http.Request) {
	var in deploymentInput
	if !decode(w, r, &in) {
		return
	}
	d, err := s.Store.GetDeployment(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	in.NodeID = nil // moving a deployment between nodes = delete + create
	s.saveDeployment(w, r, d, &in, false)
}

func (s *Server) deleteDeployment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteDeployment(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	s.Catalog.Invalidate() // its registered upstreams were removed too
	s.audit(r, "deployment.delete", "deployment", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

// registerDeployment adds the deployment as an upstream of a model (creating
// the model when model_name doesn't exist yet).
func (s *Server) registerDeployment(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ModelName string `json:"model_name"`
		Host      string `json:"host"` // optional override of the node address
		Lora      string `json:"lora"` // register this adapter instead of the base model
	}
	if !decode(w, r, &in) {
		return
	}
	d, err := s.Store.GetDeployment(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	served := d.ServedModelName
	if in.Lora != "" {
		if served = in.Lora; !slices.ContainsFunc(d.Loras, func(l store.Lora) bool { return l.Name == in.Lora }) {
			writeError(w, http.StatusBadRequest, "invalid", "该部署没有这个 LoRA 适配器")
			return
		}
	}
	host := strings.TrimSpace(in.Host)
	if host == "" {
		nodes, err := s.Store.ListNodes(r.Context())
		if err != nil {
			internalError(w, err)
			return
		}
		for _, n := range nodes {
			if n.ID == d.NodeID {
				host = n.HostOf(d)
			}
		}
	}
	if host == "" || strings.ContainsAny(host, "/?#@ ") {
		writeError(w, http.StatusBadRequest, "invalid", "无法确定节点地址，请填写 host")
		return
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") { // bare IPv6
		host = "[" + host + "]"
	}
	upURL := fmt.Sprintf("http://%s:%d/v1", host, d.Port)
	name := strings.TrimSpace(in.ModelName)
	if name == "" {
		name = served
	}
	models, err := s.Store.ListModels(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	var m *store.Model
	for _, x := range models {
		if x.Name == name {
			m = x
		}
	}
	in2 := &modelInput{}
	ups := []upstreamInput{}
	create := m == nil
	if create {
		m = &store.Model{ID: newID("mdl_"), Enabled: true, Aliases: []string{}}
		in2.Name = &name
	} else {
		for _, u := range m.Upstreams {
			if u.URL == upURL {
				writeError(w, http.StatusConflict, "conflict", "该部署已是模型 "+name+" 的上游")
				return
			}
			key, weight, enabled := maskedSecret, u.Weight, u.Enabled
			ups = append(ups, upstreamInput{ID: u.ID, URL: u.URL, UpstreamModel: u.UpstreamModel, APIKey: &key, Weight: &weight, Enabled: &enabled})
		}
	}
	if scaled, err := s.scaledDown(r.Context(), d.ID, models); err != nil {
		internalError(w, err)
		return
	} else if scaled != "" {
		writeError(w, http.StatusConflict, "conflict", "该部署已被模型 "+scaled+" 的自动伸缩停止，或正在启停。请先启动它，恢复服务后再登记")
		return
	}
	up := upstreamInput{URL: upURL, UpstreamModel: served}
	if key := d.Env[store.DeploymentKeyEnv]; key != "" {
		up.APIKey = &key
	}
	ups = append(ups, up)
	in2.Upstreams = ups
	s.saveModel(w, r, m, in2, create)
}
