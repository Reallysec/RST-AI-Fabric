// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func write(t *testing.T, root, rel string, size int) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The scan finds HuggingFace and ModelScope models (both ModelScope layouts),
// sizes them without counting snapshot links, and tells unfinished downloads.
func TestScanCache(t *testing.T) {
	root := t.TempDir()
	// Complete HuggingFace model: blob plus a snapshot entry.
	write(t, root, "hub/models--Qwen--Qwen2.5-0.5B-Instruct/blobs/aaa", 1000)
	write(t, root, "hub/models--Qwen--Qwen2.5-0.5B-Instruct/refs/main", 40)
	write(t, root, "hub/models--Qwen--Qwen2.5-0.5B-Instruct/snapshots/abc/config.json", 10)
	if err := os.Symlink("../../blobs/aaa", filepath.Join(root, "hub/models--Qwen--Qwen2.5-0.5B-Instruct/snapshots/abc/model.safetensors")); err != nil {
		t.Log("no symlinks here:", err)
	}
	// Interrupted HuggingFace download; an org-less model; and things that are not models.
	write(t, root, "hub/models--meta-llama--Llama-3.1-8B/blobs/bbb.incomplete", 500)
	write(t, root, "hub/models--gpt2/snapshots/x/config.json", 7)
	write(t, root, "hub/datasets--org--data/blobs/c", 9)
	write(t, root, "hub/.locks/models--gpt2/x.lock", 0)
	write(t, root, "hub/models--bad..name/snapshots/x/y", 1)
	// ModelScope, current layout (models/), finished; "." is written "___".
	write(t, root, "modelscope/models/Qwen/Qwen2___5-7B-Instruct/model.bin", 300)
	write(t, root, "modelscope/models/Qwen/Qwen2___5-7B-Instruct/.mv", 5)
	// ModelScope, downloading: files still in the temp directory.
	write(t, root, "modelscope/models/ZhipuAI/glm-4-9b/.msc", 5)
	write(t, root, "modelscope/models/"+msTemp+"/ZhipuAI/glm-4-9b/part", 200)
	// ModelScope, older layout directly under modelscope/.
	write(t, root, "modelscope/damo/nlp_model/.msc", 3)
	write(t, root, "modelscope/damo/nlp_model/weights", 30)

	got := scanCache(root)
	type row struct {
		src, model string
		bytes      int64
		complete   bool
	}
	var rows []row
	for _, m := range got {
		rows = append(rows, row{m.Source, m.Model, m.Bytes, m.Complete})
		if m.ModifiedAt == nil {
			t.Errorf("%s: no modified time", m.Model)
		}
	}
	want := []row{
		{"huggingface", "gpt2", 7, true},
		{"huggingface", "meta-llama/Llama-3.1-8B", 500, false},
		{"huggingface", "Qwen/Qwen2.5-0.5B-Instruct", 1050, true},
		{"modelscope", "damo/nlp_model", 33, true},
		{"modelscope", "Qwen/Qwen2.5-7B-Instruct", 305, true},
		{"modelscope", "ZhipuAI/glm-4-9b", 205, false},
	}
	if !slices.Equal(rows, want) {
		t.Fatalf("scan:\n got %+v\nwant %+v", rows, want)
	}
	// The signature changes when a model directory appears.
	sig := cacheSignature(root)
	write(t, root, "hub/models--new--model/blobs/x", 1)
	if cacheSignature(root) == sig {
		t.Fatal("signature did not change")
	}
	if len(scanCache(filepath.Join(root, "missing"))) != 0 {
		t.Fatal("missing cache")
	}
}

// Cache directories come from validated ids only and stay inside the cache.
func TestModelDirs(t *testing.T) {
	if d := modelDirs(store.ModelSourceHF, "Qwen/Qwen2.5-7B"); !slices.Equal(d, []string{"hub/models--Qwen--Qwen2.5-7B", "hub/.locks/models--Qwen--Qwen2.5-7B"}) {
		t.Fatalf("hf: %v", d)
	}
	ms := modelDirs(store.ModelSourceMS, "Qwen/Qwen2.5-7B")
	if !slices.Contains(ms, "modelscope/models/Qwen/Qwen2___5-7B") || !slices.Contains(ms, "modelscope/models/"+msTemp+"/Qwen/Qwen2___5-7B") ||
		!slices.Contains(ms, "modelscope/Qwen/Qwen2.5-7B") {
		t.Fatalf("ms: %v", ms)
	}
	for _, bad := range []string{"../etc", "a/../../b", "/etc/passwd", "a/b/c", "..", "a/.", "-rf/x", "a/b c", ""} {
		if store.ValidateModelRef(store.ModelSourceHF, bad) == "" || store.ValidateModelRef(store.ModelSourceMS, bad) == "" {
			t.Errorf("%q accepted", bad)
		}
	}
	if store.ValidateModelRef(store.ModelSourceHF, "a--b/c") == "" || store.ValidateModelRef(store.ModelSourceMS, "a/b___c") == "" || store.ValidateModelRef(store.ModelSourceMS, "models/Qwen") == "" || store.ValidateModelRef(store.ModelSourceMS, "Hub/x") == "" {
		t.Error("ids the cache layout cannot encode")
	}
	if store.ValidateModelRef(store.ModelSourceMS, "gpt2") == "" || store.ValidateModelRef(store.ModelSourceHF, "gpt2") != "" {
		t.Error("org-less ids: HuggingFace only")
	}
}

// taskDocker fakes docker for model tasks and deployments together.
type taskDocker struct {
	mu      sync.Mutex
	tasks   map[string]string // task id -> "running" | "exited:N"
	deps    map[string]string // deployment id -> container id
	images  string
	calls   []string
	runArgs [][]string
}

func (f *taskDocker) run(_ context.Context, _ time.Duration, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join(args, " "))
	switch args[0] {
	case "ps":
		var lines []string
		if slices.Contains(args, "label="+labelTask) {
			for id, st := range f.tasks {
				state, status := "running", "Up 3 minutes"
				if code, ok := strings.CutPrefix(st, "exited:"); ok {
					state, status = "exited", "Exited ("+code+") 2 seconds ago"
				}
				lines = append(lines, "c-"+id+"\t"+id+"\t"+state+"\t"+status)
			}
		} else if slices.Contains(args, "label="+labelID) {
			for dep, id := range f.deps {
				lines = append(lines, id+"\t"+dep+"\tspec\trunning")
			}
		}
		return strings.Join(lines, "\n"), nil
	case "images":
		return f.images, nil
	case "image":
		return "sha256:x", nil
	case "rm":
		id := args[2]
		for k, c := range f.deps {
			if c == id {
				delete(f.deps, k)
			}
		}
		delete(f.tasks, strings.TrimPrefix(id, "c-"))
		return "", nil
	case "run":
		f.runArgs = append(f.runArgs, args)
		for i, a := range args {
			if a == "--label" && strings.HasPrefix(args[i+1], labelTask+"=") {
				f.tasks[strings.TrimPrefix(args[i+1], labelTask+"=")] = "running"
			}
		}
		return "abcdef0123456789", nil
	case "logs":
		return "OSError: 401 for token hf_secret_token", nil
	}
	return "", errors.New("unexpected docker " + strings.Join(args, " "))
}

func (f *taskDocker) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func taskStates(m *manager) map[string]store.ModelTaskStatus {
	out := map[string]store.ModelTaskStatus{}
	for _, s := range m.modelTaskSnapshot() {
		out[s.ID] = s
	}
	return out
}

// Downloads start at most maxDownloads at a time, finish and fail by exit
// code, report until the gateway drops them, and a task the gateway no longer
// lists (canceled) loses its container. Deployment reconciles never touch task
// containers, and task reconciles never touch deployment containers.
func TestModelTaskLifecycle(t *testing.T) {
	fd := &taskDocker{tasks: map[string]string{}, deps: map[string]string{"dep_1": "dc1"},
		images: "vllm/vllm-openai:v0.11.0\nalpine:latest\nlmsysorg/sglang:<none>"}
	m := &manager{enabled: true, allowedImages: []string{"lmsysorg/sglang", "vllm/vllm-openai"}, hfCache: t.TempDir(), run: fd.run,
		statuses: map[string]store.DeploymentStatus{}, changed: make(chan struct{}, 1), hc: &http.Client{Timeout: time.Millisecond}}
	dl := func(id, model string) store.ModelTaskSpec {
		return store.ModelTaskSpec{ID: id, Action: store.ModelTaskDownload, Source: store.ModelSourceHF, Model: model, HFToken: "hf_secret_token"}
	}
	a, b, c := dl("mft_a", "Qwen/A"), dl("mft_b", "Qwen/B"), dl("mft_c", "Qwen/C")

	m.ReconcileModelTasks([]store.ModelTaskSpec{a, b, c})
	st := taskStates(m)
	if st["mft_a"].State != "downloading" || st["mft_b"].State != "downloading" || st["mft_c"].State != "queued" || fd.count("run") != 2 {
		t.Fatalf("start: %+v %v", st, fd.calls)
	}
	// The local allowed vLLM image is used, and the container is not a deployment's.
	args := fd.runArgs[0]
	img := slices.Index(args, "vllm/vllm-openai:v0.11.0")
	if img < 0 || slices.Contains(args, labelID+"=mft_a") || !slices.Contains(args[:img], "HF_TOKEN=hf_secret_token") ||
		!slices.Contains(args[:img], labelTask+"=mft_a") || !slices.Contains(args[:img], m.hfCache+":"+cacheMount) || args[len(args)-2] != "Qwen/A" {
		t.Fatalf("run args: %v", args)
	}

	// A deployment reconcile leaves task containers alone (only labelID ones are orphans).
	m.Reconcile(nil)
	if len(fd.tasks) != 2 || fd.count("rm -f c-") != 0 || fd.count("rm -f dc1") != 1 {
		t.Fatalf("deployment reconcile touched tasks: %v", fd.calls)
	}

	// a finishes, b fails: c starts in the freed slot.
	fd.mu.Lock()
	fd.tasks["mft_a"], fd.tasks["mft_b"] = "exited:0", "exited:1"
	fd.mu.Unlock()
	m.ReconcileModelTasks([]store.ModelTaskSpec{a, b, c})
	st = taskStates(m)
	if st["mft_a"].State != "done" || st["mft_b"].State != "failed" || st["mft_c"].State != "downloading" {
		t.Fatalf("finish: %+v", st)
	}
	if strings.Contains(st["mft_b"].Message, "hf_secret_token") || !strings.Contains(st["mft_b"].Message, "401") {
		t.Fatalf("error tail: %q", st["mft_b"].Message)
	}
	if _, ok := fd.tasks["mft_a"]; ok {
		t.Fatal("finished container kept")
	}
	// Results are reported until the gateway drops the tasks; c is canceled.
	m.ReconcileModelTasks([]store.ModelTaskSpec{a, b, c})
	if st = taskStates(m); st["mft_a"].State != "done" || fd.count("run") != 3 {
		t.Fatalf("again: %+v %v", st, fd.calls)
	}
	m.ReconcileModelTasks([]store.ModelTaskSpec{})
	if st = taskStates(m); len(st) != 0 || len(fd.tasks) != 0 || fd.count("rm -f c-mft_c") != 1 {
		t.Fatalf("cancel: %+v %v", st, fd.calls)
	}
}

// A delete task runs offline in a container with the model's cache paths, and
// a task that fails validation never reaches docker.
func TestModelTaskDeleteAndValidation(t *testing.T) {
	fd := &taskDocker{tasks: map[string]string{}, deps: map[string]string{}, images: "vllm/vllm-openai:latest"}
	m := &manager{enabled: true, allowedImages: []string{"vllm/vllm-openai"}, hfCache: "/data/hf", run: fd.run, changed: make(chan struct{}, 1)}
	del := store.ModelTaskSpec{ID: "mft_d", Action: store.ModelTaskDelete, Source: store.ModelSourceHF, Model: "Qwen/Qwen2.5-7B"}
	bad := store.ModelTaskSpec{ID: "mft_x", Action: store.ModelTaskDelete, Source: store.ModelSourceHF, Model: "../../etc"}
	img := store.ModelTaskSpec{ID: "mft_i", Action: store.ModelTaskDownload, Source: store.ModelSourceHF, Model: "a/b", Image: "evil/image:1"}
	m.ReconcileModelTasks([]store.ModelTaskSpec{del, bad, img})
	st := taskStates(m)
	if st["mft_d"].State != "deleting" || st["mft_x"].State != "failed" || st["mft_i"].State != "failed" || fd.count("run") != 1 {
		t.Fatalf("%+v %v", st, fd.calls)
	}
	args := fd.runArgs[0]
	if !slices.Contains(args, "--network") || !slices.Contains(args, cacheMount+"/hub/models--Qwen--Qwen2.5-7B") || slices.Contains(args, "HF_TOKEN=") {
		t.Fatalf("delete args: %v", args)
	}
	for _, a := range args[slices.Index(args, "-c")+2:] {
		if !strings.HasPrefix(a, cacheMount+"/") || strings.Contains(a, "..") {
			t.Fatalf("path outside the cache: %q", a)
		}
	}
}

// The heartbeat protocol stays compatible: a gateway without model files
// sends no model_tasks (nil: the agent changes nothing), one with them sends
// a list, possibly empty (the agent cancels what is not in it).
func TestModelTasksResponseCompat(t *testing.T) {
	var out struct {
		ModelTasks []store.ModelTaskSpec `json:"model_tasks"`
	}
	_ = json.Unmarshal([]byte(`{"ok":true,"interval_seconds":15,"deployments":[]}`), &out)
	if out.ModelTasks != nil {
		t.Fatal("old gateway: want nil")
	}
	_ = json.Unmarshal([]byte(`{"ok":true,"model_tasks":[]}`), &out)
	if out.ModelTasks == nil {
		t.Fatal("empty list must stay non-nil")
	}
	// A new agent's heartbeat decodes into an old gateway's struct (unknown fields ignored).
	var old struct {
		Hostname string `json:"hostname"`
	}
	body, _ := json.Marshal(map[string]any{"hostname": "h", "model_cache": store.ModelCache{}, "model_tasks": []store.ModelTaskStatus{{ID: "x"}}})
	if err := json.Unmarshal(body, &old); err != nil || old.Hostname != "h" {
		t.Fatal(err)
	}
}

// The cache scan runs in the background and is reused until stale or dirty.
func TestModelCacheRescan(t *testing.T) {
	var mu sync.Mutex
	scans := 0
	m := &manager{enabled: true, hfCache: t.TempDir()}
	m.files.scan = func(string) []store.CachedModel {
		mu.Lock()
		scans++
		mu.Unlock()
		return []store.CachedModel{{Source: "huggingface", Model: "a/b"}}
	}
	wait := func() *store.ModelCache {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			m.files.mu.Lock()
			c, busy := m.files.cache, m.files.scanning
			m.files.mu.Unlock()
			if c != nil && !busy {
				return c
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("scan did not finish")
		return nil
	}
	if m.modelCache() != nil {
		t.Fatal("first call returns before the scan")
	}
	wait()
	if c := m.modelCache(); c == nil || len(c.Models) != 1 || scans != 1 {
		t.Fatalf("cached: %+v %d", c, scans)
	}
	m.setTaskStatus(store.ModelTaskStatus{ID: "t", State: store.ModelTaskDone})
	m.modelCache()
	wait()
	mu.Lock()
	defer mu.Unlock()
	if scans != 2 {
		t.Fatalf("dirty cache not rescanned: %d", scans)
	}
}
