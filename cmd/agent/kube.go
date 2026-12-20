// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	gpuResource     = "nvidia.com/gpu"
	gpuProductLabel = "nvidia.com/gpu.product" // set by NVIDIA's GPU feature discovery
	gpuMemoryLabel  = "nvidia.com/gpu.memory"  // MiB
	instanceLabel   = "app.kubernetes.io/instance"
	engineContainer = "engine"
	// nodesEvery is how often the cluster's GPUs are counted again.
	nodesEvery = time.Minute
	// slowStart: a container that is still being created after this long
	// probably has a problem that only the events tell.
	slowStart = 20 * time.Second
)

// clusterConfig comes from the Helm chart (RST_FABRIC_CLUSTER, JSON).
type clusterConfig struct {
	// Instance keeps several agents in one namespace apart.
	Instance       string            `json:"instance"`
	NodePort       bool              `json:"nodePort"`
	ListNodes      bool              `json:"listNodes"`
	CacheClaim     string            `json:"cacheClaim"`
	CacheHostPath  string            `json:"cacheHostPath"`
	ModelsClaim    string            `json:"modelsClaim"`
	NodeSelector   map[string]string `json:"nodeSelector"`
	Tolerations    []any             `json:"tolerations"`
	RuntimeClass   string            `json:"runtimeClassName"`
	PullSecrets    []any             `json:"imagePullSecrets"`
	StartupMinutes int               `json:"startupTimeoutMinutes"`
}

// cluster runs deployments as workloads of the Kubernetes cluster the agent
// is in. Like the Docker side it only touches what carries its own labels.
type cluster struct {
	cfg clusterConfig
	ns  string
	api *kubeAPI
	now func() time.Time

	mu      sync.Mutex // guards the rest
	err     string     // why the last reconcile could not look at the cluster
	version string
	gpus    []store.GPUPool
	gpusAt  time.Time
}

func newCluster(raw string) (*cluster, error) {
	c := &cluster{now: time.Now}
	if err := json.Unmarshal([]byte(raw), &c.cfg); err != nil {
		return nil, fmt.Errorf("RST_FABRIC_CLUSTER: %w", err)
	}
	if c.cfg.Instance == "" {
		return nil, fmt.Errorf("RST_FABRIC_CLUSTER: instance is missing")
	}
	if c.cfg.StartupMinutes <= 0 {
		c.cfg.StartupMinutes = 60
	}
	var err error
	c.api, c.ns, err = inCluster()
	return c, err
}

// obj is a Kubernetes object or a part of one.
type obj = map[string]any

func (c *cluster) path(group, kind, name string) string {
	p := group + "/namespaces/" + c.ns + "/" + kind
	if name != "" {
		p += "/" + name
	}
	return p
}

func (c *cluster) workload(id string) string {
	return c.path("/apis/apps/v1", "deployments", store.WorkloadName(id))
}

func (c *cluster) labels(id string) map[string]string {
	return map[string]string{labelID: id, instanceLabel: c.cfg.Instance, "app.kubernetes.io/managed-by": "rst-ai-fabric"}
}

// selector matches the pods of one deployment. It cannot be changed later.
func (c *cluster) selector(id string) map[string]string {
	return map[string]string{labelID: id, instanceLabel: c.cfg.Instance}
}

// podSettings identifies the chart's settings for pods.
func (c *cluster) podSettings() string {
	b, _ := json.Marshal(c.cfg)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

const annotationSettings = "rst-fabric.settings"

// manifest is the workload of a deployment.
func (c *cluster) manifest(sp store.DeploymentSpec, replicas int) obj {
	name := store.WorkloadName(sp.ID)
	// The key stays in the Secret: SGLang gets it as an argument, where
	// Kubernetes puts in the variable. Nothing else in the arguments may be
	// taken for a variable.
	const keyRef = "$(" + store.DeploymentKeyEnv + ")"
	keyed := sp
	keyed.Env = map[string]string{}
	if sp.Env[store.DeploymentKeyEnv] != "" {
		keyed.Env[store.DeploymentKeyEnv] = keyRef
	}
	args := engineArgs(keyed)
	for i, a := range args {
		args[i] = strings.ReplaceAll(strings.ReplaceAll(a, "$(", "$$("), "$"+keyRef, keyRef)
	}

	cache := obj{"name": "cache", "emptyDir": obj{}}
	switch {
	case c.cfg.CacheClaim != "":
		cache = obj{"name": "cache", "persistentVolumeClaim": obj{"claimName": c.cfg.CacheClaim}}
	case c.cfg.CacheHostPath != "":
		cache = obj{"name": "cache", "hostPath": obj{"path": c.cfg.CacheHostPath, "type": "DirectoryOrCreate"}}
	}
	volumes := []any{obj{"name": "shm", "emptyDir": obj{"medium": "Memory"}}, cache} // engines share tensors between GPUs through /dev/shm
	mounts := []any{obj{"name": "shm", "mountPath": "/dev/shm"}, obj{"name": "cache", "mountPath": "/root/.cache/huggingface"}}
	if c.cfg.ModelsClaim != "" {
		volumes = append(volumes, obj{"name": "models", "persistentVolumeClaim": obj{"claimName": c.cfg.ModelsClaim, "readOnly": true}})
		mounts = append(mounts, obj{"name": "models", "mountPath": "/models", "readOnly": true})
	}
	port, _ := strconv.Atoi(containerPort)
	pod := obj{
		"automountServiceAccountToken": false,
		"enableServiceLinks":           false, // variables named after services could be taken for the engine's own
		"securityContext":              obj{"seccompProfile": obj{"type": "RuntimeDefault"}},
		"tolerations":                  append([]any{obj{"key": gpuResource, "operator": "Exists"}}, c.cfg.Tolerations...),
		"volumes":                      volumes,
		"containers": []any{obj{
			"name": engineContainer, "image": sp.Image, "imagePullPolicy": "IfNotPresent", "args": args,
			"envFrom":         []any{obj{"secretRef": obj{"name": name}}},
			"ports":           []any{obj{"name": "http", "containerPort": port}},
			"resources":       obj{"limits": obj{gpuResource: strconv.Itoa(sp.GPUCount)}},
			"securityContext": obj{"allowPrivilegeEscalation": false},
			"volumeMounts":    mounts,
			// Ready once it has answered. There is no probe after that: a busy
			// engine answers late, and the gateway decides itself whom to send to.
			"startupProbe": obj{"httpGet": obj{"path": sp.Health(), "port": port}, "periodSeconds": 5, "timeoutSeconds": 3,
				"failureThreshold": c.cfg.StartupMinutes * 12},
		}},
	}
	selector := map[string]string{}
	for k, v := range c.cfg.NodeSelector {
		selector[k] = v
	}
	if sp.GPUType != "" {
		selector[gpuProductLabel] = sp.GPUType
	}
	if len(selector) > 0 {
		pod["nodeSelector"] = selector
	}
	if c.cfg.RuntimeClass != "" {
		pod["runtimeClassName"] = c.cfg.RuntimeClass
	}
	if len(c.cfg.PullSecrets) > 0 {
		pod["imagePullSecrets"] = c.cfg.PullSecrets
	}
	return obj{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": obj{"name": name, "labels": c.labels(sp.ID),
			"annotations": map[string]string{labelSpec: sp.Hash(), annotationSettings: c.podSettings(), "rst-fabric.name": sp.Name}},
		"spec": obj{
			"replicas": replicas, "revisionHistoryLimit": 0,
			"strategy": obj{"type": "Recreate"}, // there is rarely a free GPU for a second pod
			"selector": obj{"matchLabels": c.selector(sp.ID)},
			"template": obj{
				// The hash also replaces the pod when only the Secret changed.
				"metadata": obj{"labels": c.labels(sp.ID), "annotations": map[string]string{labelSpec: sp.Hash()}},
				"spec":     pod,
			},
		},
	}
}

// apply creates or updates a deployment's objects. The Secret and the Service
// belong to the workload, so that Kubernetes deletes them with it; a new
// workload therefore comes first, without pods.
func (c *cluster) apply(ctx context.Context, sp store.DeploymentSpec, uid string) error {
	if uid == "" {
		var created workload
		if err := c.api.apply(ctx, c.workload(sp.ID), c.manifest(sp, 0), &created); err != nil {
			return err
		}
		uid = created.Metadata.UID
	}
	name := store.WorkloadName(sp.ID)
	meta := obj{"name": name, "labels": c.labels(sp.ID),
		"ownerReferences": []any{obj{"apiVersion": "apps/v1", "kind": "Deployment", "name": name, "uid": uid}}}
	if err := c.api.apply(ctx, c.path("/api/v1", "secrets", name), obj{"apiVersion": "v1", "kind": "Secret", "metadata": meta,
		"type": "Opaque", "stringData": sp.Env}, nil); err != nil {
		return err
	}
	port := obj{"name": "http", "port": sp.Port, "targetPort": "http", "protocol": "TCP"}
	kind := "ClusterIP"
	if c.cfg.NodePort {
		kind, port["nodePort"] = "NodePort", sp.Port
	}
	if err := c.api.apply(ctx, c.path("/api/v1", "services", name), obj{"apiVersion": "v1", "kind": "Service", "metadata": meta,
		"spec": obj{"type": kind, "selector": c.selector(sp.ID), "ports": []any{port}}}, nil); err != nil {
		return err
	}
	return c.api.apply(ctx, c.workload(sp.ID), c.manifest(sp, 1), nil)
}

type kubeMeta struct {
	Name        string            `json:"name"`
	UID         string            `json:"uid"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	Created     time.Time         `json:"creationTimestamp"`
	Deleted     *time.Time        `json:"deletionTimestamp"`
}

type kubeCondition struct{ Type, Status, Reason, Message string }

type workload struct {
	Metadata kubeMeta `json:"metadata"`
	Spec     struct {
		Replicas int `json:"replicas"`
	} `json:"spec"`
	Status struct {
		Conditions []kubeCondition `json:"conditions"`
	} `json:"status"`
}

type pod struct {
	Metadata kubeMeta `json:"metadata"`
	Status   struct {
		Phase      string          `json:"phase"`
		Reason     string          `json:"reason"`
		Message    string          `json:"message"`
		Conditions []kubeCondition `json:"conditions"`
		Containers []struct {
			Name     string `json:"name"`
			Restarts int    `json:"restartCount"`
			State    struct {
				Waiting    *struct{ Reason, Message string } `json:"waiting"`
				Terminated *struct {
					Reason string `json:"reason"`
					Exit   int    `json:"exitCode"`
				} `json:"terminated"`
			} `json:"state"`
		} `json:"containerStatuses"`
	} `json:"status"`
}

func condition(list []kubeCondition, kind string) kubeCondition {
	for _, c := range list {
		if c.Type == kind {
			return c
		}
	}
	return kubeCondition{}
}

// reconcile converges the cluster to specs.
func (c *cluster) reconcile(ctx context.Context, m *manager, specs []store.DeploymentSpec) {
	sel := url.Values{"labelSelector": {labelID + "," + instanceLabel + "=" + c.cfg.Instance}}
	var works struct{ Items []workload }
	var pods struct{ Items []pod }
	err := c.api.get(ctx, c.path("/apis/apps/v1", "deployments", ""), sel, &works)
	if err == nil {
		err = c.api.get(ctx, c.path("/api/v1", "pods", ""), sel, &pods)
	}
	c.mu.Lock()
	c.err = ""
	if err != nil {
		c.err = err.Error()
	}
	c.mu.Unlock()
	if err != nil {
		slog.Warn("reconcile", "err", err)
		return
	}
	have, newest := map[string]*workload{}, map[string]*pod{}
	for i, w := range works.Items {
		if w.Metadata.Deleted == nil {
			have[w.Metadata.Labels[labelID]] = &works.Items[i]
		}
	}
	for i, p := range pods.Items {
		id := p.Metadata.Labels[labelID]
		if old := newest[id]; p.Metadata.Deleted == nil && (old == nil || p.Metadata.Created.After(old.Metadata.Created)) {
			newest[id] = &pods.Items[i]
		}
	}
	want := map[string]bool{}
	for _, sp := range specs {
		want[sp.ID] = true
		m.setStatus(c.reconcileOne(ctx, m, sp, have[sp.ID], newest[sp.ID]))
	}
	for id := range have { // deleted in the console
		if want[id] {
			continue
		}
		if err := c.api.delete(ctx, c.workload(id)); err != nil {
			slog.Warn("remove orphan workload", "deployment", id, "err", err)
			continue
		}
		m.forget(id)
	}
	for _, st := range m.snapshot() { // deleted before it had a workload
		if !want[st.ID] && have[st.ID] == nil {
			m.forget(st.ID)
		}
	}
}

func (c *cluster) reconcileOne(ctx context.Context, m *manager, sp store.DeploymentSpec, w *workload, p *pod) store.DeploymentStatus {
	st := store.DeploymentStatus{ID: sp.ID}
	if sp.DesiredState == "stopped" { // before validation, see manager.reconcileOne
		if w != nil && w.Spec.Replicas != 0 {
			if err := c.api.merge(ctx, c.workload(sp.ID), obj{"spec": obj{"replicas": 0}}); err != nil {
				st.Status, st.Message = "error", "停止失败："+err.Error()
				return st
			}
		}
		st.Status = "stopped"
		return st
	}
	if st.Message = m.refuse(sp); st.Message == "" && sp.GPUCount < 1 {
		st.Message = "配置无效：请填写 GPU 数量"
	}
	if st.Message != "" {
		st.Status = "error"
		return st
	}
	ready := p != nil && condition(p.Status.Conditions, "Ready").Status == "True"
	if w == nil || w.Spec.Replicas != 1 || w.Metadata.Annotations[labelSpec] != sp.Hash() ||
		// Changed chart settings (a pull secret, a claim) may be what a pod that
		// does not start waits for. One that serves gets them with its next change.
		!ready && w.Metadata.Annotations[annotationSettings] != c.podSettings() {
		uid := ""
		if w != nil {
			uid = w.Metadata.UID
		}
		if err := c.apply(ctx, sp, uid); err != nil {
			st.Status, st.Message = "error", "启动失败："+err.Error()
			return st
		}
		st.Status, st.Message = "starting", "正在启动容器"
		return st
	}
	if p == nil || p.Metadata.Annotations[labelSpec] != sp.Hash() { // none yet, or still the one from before the change
		st.Status, st.Message = "starting", "正在启动容器"
		if f := condition(w.Status.Conditions, "ReplicaFailure"); f.Status == "True" { // a quota or admission policy
			st.Status, st.Message = "error", "启动失败："+f.Message
		}
		return st
	}
	st.ContainerID = p.Metadata.Name
	if ready {
		st.Status = "running"
		return st
	}
	st.Status, st.Message = c.explain(ctx, p)
	if len(p.Status.Containers) > 0 {
		st.LogsTail = c.logs(ctx, sp, p)
	}
	return st
}

// explain says why a pod is not ready yet.
func (c *cluster) explain(ctx context.Context, p *pod) (status, msg string) {
	if p.Status.Phase == "Failed" { // evicted; Kubernetes creates another one
		return "error", "容器已退出（" + cmp.Or(p.Status.Reason, "Failed") + "）：" + p.Status.Message
	}
	if s := condition(p.Status.Conditions, "PodScheduled"); s.Status == "False" {
		return "starting", "等待可用的节点：" + s.Message
	}
	if len(p.Status.Containers) == 0 {
		return "starting", "正在启动容器"
	}
	s := p.Status.Containers[0].State
	switch {
	case s.Terminated != nil:
		return "starting", "容器重启中"
	case s.Waiting == nil:
		return "starting", "正在加载模型"
	}
	switch s.Waiting.Reason {
	case "CrashLoopBackOff":
		return "error", "容器反复退出，见日志"
	case "ImagePullBackOff", "InvalidImageName", "ErrImageNeverPull":
		return "error", "拉取镜像失败：" + s.Waiting.Message
	case "ErrImagePull": // Kubernetes tries again
		return "starting", "拉取镜像失败，正在重试：" + s.Waiting.Message
	case "ContainerCreating", "PodInitializing":
		if c.now().Sub(p.Metadata.Created) > slowStart {
			if w := c.warning(ctx, p); w != "" {
				return "starting", "正在启动容器：" + w
			}
		}
		return "starting", "正在拉取镜像或挂载存储"
	}
	return "error", "启动失败（" + s.Waiting.Reason + "）：" + s.Waiting.Message
}

// warning is the pod's latest warning event, such as a volume that cannot be mounted.
func (c *cluster) warning(ctx context.Context, p *pod) string {
	var events struct {
		Items []struct {
			Message string    `json:"message"`
			Last    time.Time `json:"lastTimestamp"`
		}
	}
	q := url.Values{"fieldSelector": {"type=Warning,involvedObject.uid=" + p.Metadata.UID}}
	if err := c.api.get(ctx, c.path("/api/v1", "events", ""), q, &events); err != nil || len(events.Items) == 0 {
		return ""
	}
	last := events.Items[0]
	for _, e := range events.Items[1:] {
		if e.Last.After(last.Last) {
			last = e
		}
	}
	return last.Message
}

func (c *cluster) logs(ctx context.Context, sp store.DeploymentSpec, p *pod) string {
	q := url.Values{"container": {engineContainer}, "tailLines": {"30"}}
	s := p.Status.Containers[0]
	if s.State.Waiting != nil {
		if s.Restarts == 0 {
			return "" // it has not run yet
		}
		q.Set("previous", "true")
	}
	var out string
	if err := c.api.get(ctx, c.path("/api/v1", "pods", p.Metadata.Name)+"/log", q, &out); err != nil {
		return ""
	}
	return hideKey(sp, out)
}

// collect describes the cluster for the heartbeat.
func (c *cluster) collect(ctx context.Context, m *manager) store.NodeInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := c.now(); now.Sub(c.gpusAt) >= nodesEvery {
		c.gpusAt = now
		var v struct {
			GitVersion string `json:"gitVersion"`
		}
		if err := c.api.get(ctx, "/version", nil, &v); err == nil {
			c.version = v.GitVersion
		}
		if c.cfg.ListNodes {
			if gpus, err := c.pools(ctx); err != nil {
				slog.Warn("list cluster nodes", "err", err)
			} else {
				c.gpus = gpus
			}
		}
	}
	cache := "none"
	if c.cfg.CacheClaim != "" {
		cache = "pvc"
	} else if c.cfg.CacheHostPath != "" {
		cache = "host"
	}
	return store.NodeInfo{OS: runtime.GOOS, Arch: runtime.GOARCH, AgentVersion: Version, GPUs: []store.GPU{}, Error: c.err,
		Manage: true, AllowedImages: m.allowedImages, AdvertiseHost: m.advertiseHost, Engines: m.engines(), Loras: true,
		Cluster: &store.ClusterInfo{Version: c.version, Namespace: c.ns, NodePort: c.cfg.NodePort, Cache: cache, GPUs: append([]store.GPUPool{}, c.gpus...)}}
}

// pools counts the GPUs of the nodes that models may run on.
func (c *cluster) pools(ctx context.Context) ([]store.GPUPool, error) {
	var nodes struct {
		Items []struct {
			Metadata kubeMeta `json:"metadata"`
			Spec     struct {
				Unschedulable bool `json:"unschedulable"`
			} `json:"spec"`
			Status struct {
				Allocatable map[string]string `json:"allocatable"`
				Conditions  []kubeCondition   `json:"conditions"`
			} `json:"status"`
		}
	}
	q := url.Values{}
	if len(c.cfg.NodeSelector) > 0 {
		var sel []string
		for k, v := range c.cfg.NodeSelector {
			sel = append(sel, k+"="+v)
		}
		q.Set("labelSelector", strings.Join(sel, ","))
	}
	if err := c.api.do(ctx, http.MethodGet, "/api/v1/nodes", q, "", nil, &nodes); err != nil {
		return nil, err
	}
	byType := map[string]*store.GPUPool{}
	for _, n := range nodes.Items {
		count, _ := strconv.Atoi(n.Status.Allocatable[gpuResource])
		if count < 1 || n.Spec.Unschedulable || condition(n.Status.Conditions, "Ready").Status != "True" {
			continue
		}
		kind := n.Metadata.Labels[gpuProductLabel]
		p := byType[kind]
		if p == nil {
			p = &store.GPUPool{Type: kind}
			byType[kind] = p
		}
		p.Nodes++
		p.Count += count
		p.PerNode = max(p.PerNode, count)
		if mem, _ := strconv.Atoi(n.Metadata.Labels[gpuMemoryLabel]); mem > 0 && (p.MemoryMiB == 0 || mem < p.MemoryMiB) {
			p.MemoryMiB = mem
		}
	}
	out := make([]store.GPUPool, 0, len(byType))
	for _, p := range byType {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b store.GPUPool) int { return strings.Compare(a.Type, b.Type) })
	return out, nil
}

// clusterFromEnv is nil on an ordinary node. In a cluster the agent has
// nothing else to do, so it stops when it cannot work.
func clusterFromEnv() *cluster {
	raw := os.Getenv("RST_FABRIC_CLUSTER")
	if raw == "" {
		return nil
	}
	c, err := newCluster(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	return c
}
