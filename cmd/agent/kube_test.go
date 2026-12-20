// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// fakeKube answers lists from works and pods and records what is written.
type fakeKube struct {
	works, pods, events []obj
	fail                map[string]int // "METHOD path" -> status
	wrote               []string       // "METHOD path"
	body                map[string]obj // last body by path
}

func (f *fakeKube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	call := r.Method + " " + r.URL.Path
	if code := f.fail[call]; code != 0 {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(obj{"message": "denied by test"})
		return
	}
	if r.Method != http.MethodGet {
		f.wrote = append(f.wrote, call)
		var b obj
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		f.body[r.URL.Path] = b
		_ = json.NewEncoder(w).Encode(obj{"metadata": obj{"uid": "u1"}})
		return
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/log"):
		_, _ = io.WriteString(w, "key=sk-dep-secret previous="+r.URL.Query().Get("previous"))
	case strings.HasSuffix(r.URL.Path, "/deployments"):
		_ = json.NewEncoder(w).Encode(obj{"items": f.works})
	case strings.HasSuffix(r.URL.Path, "/pods"):
		_ = json.NewEncoder(w).Encode(obj{"items": f.pods})
	case strings.HasSuffix(r.URL.Path, "/events"):
		_ = json.NewEncoder(w).Encode(obj{"items": f.events})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func kubeTest(t *testing.T) (*manager, *fakeKube) {
	f := &fakeKube{body: map[string]obj{}, fail: map[string]int{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := &cluster{cfg: clusterConfig{Instance: "rel", StartupMinutes: 60}, ns: "ns", now: time.Now,
		api: &kubeAPI{base: srv.URL, token: func() (string, error) { return "t", nil }, hc: srv.Client()}}
	return &manager{enabled: true, kube: c, allowedImages: []string{"vllm/vllm-openai", "lmsysorg/sglang"},
		statuses: map[string]store.DeploymentStatus{}, changed: make(chan struct{}, 1)}, f
}

func kubeSpec() store.DeploymentSpec {
	sp := spec()
	sp.ID, sp.GPUCount, sp.DesiredState = "dep_1", 2, "running"
	sp.Env = map[string]string{store.DeploymentKeyEnv: "sk-dep-secret", "HF_TOKEN": "hf-secret"}
	return sp
}

// asWork is the workload the agent made for sp, as the API lists it.
func asWork(m *manager, sp store.DeploymentSpec, replicas int) obj {
	b, _ := json.Marshal(m.kube.manifest(sp, replicas))
	var w obj
	_ = json.Unmarshal(b, &w)
	w["metadata"].(obj)["uid"] = "u1"
	return w
}

func asPod(sp store.DeploymentSpec, status obj) obj {
	return obj{"metadata": obj{"name": "pod-1", "uid": "p1", "labels": obj{labelID: sp.ID}, "annotations": obj{labelSpec: sp.Hash()},
		"creationTimestamp": time.Now().Add(-time.Minute)}, "status": status}
}

const (
	workPath   = "/apis/apps/v1/namespaces/ns/deployments/rst-fabric-dep-1"
	secretPath = "/api/v1/namespaces/ns/secrets/rst-fabric-dep-1"
	svcPath    = "/api/v1/namespaces/ns/services/rst-fabric-dep-1"
)

func TestKubeManifest(t *testing.T) {
	m, _ := kubeTest(t)
	m.kube.cfg.CacheClaim, m.kube.cfg.ModelsClaim = "hf", "own"
	sp := kubeSpec()
	sp.Engine, sp.Image, sp.GPUType = store.EngineSGLang, "lmsysorg/sglang:v1", "A100"
	sp.Args = []string{"--note", "$(HF_TOKEN)"}
	b, _ := json.Marshal(m.kube.manifest(sp, 1))
	s := string(b)
	for _, want := range []string{`"$(VLLM_API_KEY)"`, `"$$(HF_TOKEN)"`, `"nvidia.com/gpu":"2"`, `"nvidia.com/gpu.product":"A100"`,
		`"claimName":"hf"`, `"mountPath":"/models"`, `"type":"Recreate"`, `"automountServiceAccountToken":false`, `"enableServiceLinks":false`, `"failureThreshold":720`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, secret := range []string{"sk-dep-secret", "hf-secret"} {
		if strings.Contains(s, secret) {
			t.Errorf("%s is in the workload", secret)
		}
	}
	if strings.Contains(s, "livenessProbe") || strings.Contains(s, "readinessProbe") {
		t.Error("a busy engine must not be restarted or taken out of the service")
	}
}

func TestKubeReconcileWrites(t *testing.T) {
	sp := kubeSpec()
	create := []string{"PATCH " + workPath, "PATCH " + secretPath, "PATCH " + svcPath, "PATCH " + workPath}
	for name, tc := range map[string]struct {
		works func(m *manager) []obj
		specs func() []store.DeploymentSpec
		want  []string
	}{
		"new": {func(*manager) []obj { return nil }, func() []store.DeploymentSpec { return []store.DeploymentSpec{sp} }, create},
		"unchanged": {func(m *manager) []obj { return []obj{asWork(m, sp, 1)} },
			func() []store.DeploymentSpec { return []store.DeploymentSpec{sp} }, nil},
		"changed variable": {func(m *manager) []obj { return []obj{asWork(m, sp, 1)} }, func() []store.DeploymentSpec {
			c := sp
			c.Env = map[string]string{store.DeploymentKeyEnv: "sk-dep-secret", "HF_TOKEN": "other"}
			return []store.DeploymentSpec{c}
		}, create[1:]},
		"interrupted creation": {func(m *manager) []obj { return []obj{asWork(m, sp, 0)} },
			func() []store.DeploymentSpec { return []store.DeploymentSpec{sp} }, create[1:]},
		"stop": {func(m *manager) []obj { return []obj{asWork(m, sp, 1)} }, func() []store.DeploymentSpec {
			c := sp
			c.DesiredState, c.Image = "stopped", "no/longer:allowed"
			return []store.DeploymentSpec{c}
		}, create[:1]},
		"refused image leaves the workload": {func(m *manager) []obj { return []obj{asWork(m, sp, 1)} }, func() []store.DeploymentSpec {
			c := sp
			c.Image = "evil/image:1"
			return []store.DeploymentSpec{c}
		}, nil},
		"deleted in the console": {func(m *manager) []obj { return []obj{asWork(m, sp, 1)} },
			func() []store.DeploymentSpec { return []store.DeploymentSpec{} }, []string{"DELETE " + workPath}},
	} {
		t.Run(name, func(t *testing.T) {
			m, f := kubeTest(t)
			f.works = tc.works(m)
			m.Reconcile(tc.specs())
			if !slices.Equal(f.wrote, tc.want) {
				t.Errorf("wrote %q", f.wrote)
			}
			if name == "new" {
				if f.body[secretPath]["stringData"].(obj)["HF_TOKEN"] != "hf-secret" {
					t.Errorf("secret %v", f.body[secretPath])
				}
				if o := f.body[svcPath]["metadata"].(obj)["ownerReferences"].([]any)[0].(obj); o["uid"] != "u1" {
					t.Errorf("owner %v", o)
				}
			}
		})
	}
}

// Without a view of the cluster nothing may be created or deleted.
func TestKubeListFailure(t *testing.T) {
	m, f := kubeTest(t)
	f.works = []obj{asWork(m, kubeSpec(), 1)}
	f.fail["GET /api/v1/namespaces/ns/pods"] = http.StatusForbidden
	m.Reconcile(nil)
	m.Reconcile([]store.DeploymentSpec{})
	if len(f.wrote) != 0 {
		t.Errorf("wrote %q", f.wrote)
	}
	if info := m.kube.collect(context.Background(), m); !strings.Contains(info.Error, "denied by test") {
		t.Errorf("error %q", info.Error)
	}
}

func TestKubeStatus(t *testing.T) {
	sp := kubeSpec()
	waiting := func(reason string, restarts int) obj {
		return obj{"phase": "Pending", "containerStatuses": []obj{{"name": "engine", "restartCount": restarts,
			"state": obj{"waiting": obj{"reason": reason, "message": "why"}}}}}
	}
	for name, tc := range map[string]struct {
		status        obj
		want, message string
		logs          string
	}{
		"ready": {obj{"conditions": []obj{{"type": "Ready", "status": "True"}}}, "running", "", ""},
		"no GPU": {obj{"conditions": []obj{{"type": "PodScheduled", "status": "False", "message": "Insufficient nvidia.com/gpu"}}},
			"starting", "Insufficient nvidia.com/gpu", ""},
		"loading":         {obj{"containerStatuses": []obj{{"state": obj{"running": obj{}}}}}, "starting", "正在加载模型", "key=*** previous="},
		"crash loop":      {waiting("CrashLoopBackOff", 3), "error", "反复退出", "key=*** previous=true"},
		"pull error":      {waiting("ErrImagePull", 0), "starting", "why", ""},
		"pull back-off":   {waiting("ImagePullBackOff", 0), "error", "why", ""},
		"mount":           {waiting("ContainerCreating", 0), "starting", "newer event", ""},
		"missing config":  {waiting("CreateContainerError", 0), "error", "why", ""},
		"evicted":         {obj{"phase": "Failed", "reason": "Evicted", "message": "disk"}, "error", "Evicted", ""},
		"nothing started": {obj{"phase": "Pending"}, "starting", "正在启动容器", ""},
	} {
		t.Run(name, func(t *testing.T) {
			m, f := kubeTest(t)
			f.works, f.pods = []obj{asWork(m, sp, 1)}, []obj{asPod(sp, tc.status)}
			f.events = []obj{{"message": "newer event", "lastTimestamp": "2026-01-02T00:00:00Z"}, {"message": "older", "lastTimestamp": "2026-01-01T00:00:00Z"}}
			m.Reconcile([]store.DeploymentSpec{sp})
			st := m.statuses[sp.ID]
			if st.Status != tc.want || !strings.Contains(st.Message, tc.message) || st.LogsTail != tc.logs {
				t.Errorf("got %+v", st)
			}
		})
	}

	// The pod from before a change says nothing about the new configuration.
	m, f := kubeTest(t)
	old := sp
	old.Port++
	f.works, f.pods = []obj{asWork(m, sp, 1)}, []obj{asPod(old, obj{"conditions": []obj{{"type": "Ready", "status": "True"}}})}
	m.Reconcile([]store.DeploymentSpec{sp})
	if st := m.statuses[sp.ID]; st.Status != "starting" {
		t.Errorf("old pod: %+v", st)
	}
}

// Changed chart settings reach a pod that does not start, and leave one that serves alone.
func TestKubeSettingsChange(t *testing.T) {
	sp := kubeSpec()
	for ready, writes := range map[string]int{"True": 0, "False": 3} {
		m, f := kubeTest(t)
		f.works, f.pods = []obj{asWork(m, sp, 1)}, []obj{asPod(sp, obj{"conditions": []obj{{"type": "Ready", "status": ready}}})}
		m.kube.cfg.CacheClaim = "new"
		m.Reconcile([]store.DeploymentSpec{sp})
		if len(f.wrote) != writes {
			t.Errorf("ready %s: wrote %q", ready, f.wrote)
		}
	}
}
