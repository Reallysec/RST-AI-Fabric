// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func spec() store.DeploymentSpec {
	return store.DeploymentSpec{ID: "dep_1", Name: "qwen", Image: "vllm/vllm-openai:v0.32.0", Model: "Qwen/Qwen2.5-0.5B-Instruct",
		ServedModelName: "qwen-0.5b", Port: 18002, GPUs: "0,1", Args: []string{"--max-model-len", "4096", "--privileged"},
		Env: map[string]string{"HF_ENDPOINT": "https://hf-mirror.com"}, DesiredState: "running"}
}

func TestRunArgsKeepUserArgsAfterImage(t *testing.T) {
	m := &manager{hfCache: "/data/hf", allowedImages: []string{"vllm/vllm-openai"}}
	args := m.runArgs(spec())
	img := slices.Index(args, "vllm/vllm-openai:v0.32.0")
	if img < 0 {
		t.Fatal("image missing")
	}
	// "--privileged" is a user arg: it must come after the image (goes to vLLM, which rejects it), never before.
	if p := slices.Index(args, "--privileged"); p < img {
		t.Fatalf("user arg reached docker: %v", args)
	}
	if !slices.Contains(args[:img], `"device=0,1"`) || !slices.Contains(args[:img], "HF_ENDPOINT=https://hf-mirror.com") {
		t.Fatalf("gpu/env flags missing: %v", args[:img])
	}
	if !m.imageAllowed("vllm/vllm-openai:latest") || m.imageAllowed("vllm/vllm-openai-evil:1") || m.imageAllowed("alpine") {
		t.Fatal("image allowlist")
	}
}

func TestRunArgsPublishOnAdvertiseHost(t *testing.T) {
	for host, want := range map[string]string{
		"":              "18002:8000",
		"10.0.0.5":      "10.0.0.5:18002:8000",
		"fd00::5":       "[fd00::5]:18002:8000",
		"gpu1.internal": "18002:8000", // not an IP: docker cannot bind a name
		"0.0.0.0":       "18002:8000",
	} {
		m := &manager{hfCache: "/data/hf", advertiseHost: host}
		args := m.runArgs(spec())
		p := slices.Index(args, "-p")
		if p < 0 || args[p+1] != want {
			t.Errorf("advertise host %q: -p %v, want %s", host, args[p+1], want)
		}
	}
}

// fakeDocker answers the docker commands Reconcile runs; "pull" blocks
// until release is closed.
type fakeDocker struct {
	mu      sync.Mutex
	present map[string]bool   // local images
	ps      map[string]string // deployment id -> container id
	calls   []string
	release chan struct{}
	pulled  chan string
}

func (f *fakeDocker) run(_ context.Context, _ time.Duration, args ...string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, strings.Join(args, " "))
	f.mu.Unlock()
	switch args[0] {
	case "ps":
		f.mu.Lock()
		defer f.mu.Unlock()
		var lines []string
		for dep, id := range f.ps {
			lines = append(lines, id+"\t"+dep+"\tspec\trunning")
		}
		return strings.Join(lines, "\n"), nil
	case "image":
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.present[args[len(args)-1]] {
			return "", errors.New("no such image")
		}
		return "sha256:x", nil
	case "pull":
		<-f.release
		f.mu.Lock()
		f.present[args[1]] = true
		f.mu.Unlock()
		f.pulled <- args[1]
		return "pulled", nil
	case "rm":
		f.mu.Lock()
		defer f.mu.Unlock()
		for dep, id := range f.ps {
			if id == args[2] {
				delete(f.ps, dep)
			}
		}
		return "", nil
	case "run":
		return "abcdef0123456789", nil
	case "logs":
		return "", nil
	}
	return "", errors.New("unexpected docker " + strings.Join(args, " "))
}

func (f *fakeDocker) called(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func TestImagePullDoesNotBlockOtherDeployments(t *testing.T) {
	fd := &fakeDocker{present: map[string]bool{}, ps: map[string]string{"dep_2": "c2"},
		release: make(chan struct{}), pulled: make(chan string, 1)}
	m := &manager{allowedImages: []string{"vllm/vllm-openai"}, hfCache: "/data/hf", run: fd.run,
		statuses: map[string]store.DeploymentStatus{}, hc: &http.Client{Timeout: time.Millisecond}}
	a := spec()
	b := spec()
	b.ID, b.Name, b.Port = "dep_2", "other", 18003

	reconcile := func(specs ...store.DeploymentSpec) {
		t.Helper()
		done := make(chan struct{})
		go func() { m.Reconcile(specs); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Reconcile blocked")
		}
	}
	status := func(id string) store.DeploymentStatus {
		for _, s := range m.snapshot() {
			if s.ID == id {
				return s
			}
		}
		return store.DeploymentStatus{}
	}

	reconcile(a, b) // starts the pull of a's image in the background
	if st := status("dep_1"); st.Status != "starting" || !strings.Contains(st.Message, "拉取") {
		t.Fatalf("dep_1 = %+v", st)
	}
	b.DesiredState = "stopped" // stopped in the console while the pull runs
	reconcile(a, b)
	if !fd.called("rm -f c2") || status("dep_2").Status != "stopped" {
		t.Fatalf("stop waited for the pull: %v", fd.calls)
	}
	if fd.called("run") {
		t.Fatal("container started before its image was pulled")
	}

	close(fd.release)
	<-fd.pulled
	// The pull goroutine marks it done right after; Reconcile then runs it.
	deadline := time.Now().Add(5 * time.Second)
	for !fd.called("run") && time.Now().Before(deadline) {
		reconcile(a, b)
		time.Sleep(5 * time.Millisecond)
	}
	if st := status("dep_1"); !fd.called("run") || st.ContainerID != "abcdef012345" {
		t.Fatalf("not started after the pull: %+v %v", st, fd.calls)
	}
}

func TestSpecValidation(t *testing.T) {
	ok := spec()
	if msg := ok.Validate(); msg != "" {
		t.Fatalf("valid spec rejected: %s", msg)
	}
	bad := map[string]func(*store.DeploymentSpec){
		"reserved --port":   func(s *store.DeploymentSpec) { s.Args = []string{"--port=9000"} },
		"reserved --host":   func(s *store.DeploymentSpec) { s.Args = []string{"--host", "1.2.3.4"} },
		"newline in arg":    func(s *store.DeploymentSpec) { s.Args = []string{"--x\n-v /:/host"} },
		"model starts dash": func(s *store.DeploymentSpec) { s.Model = "--help" },
		"path traversal":    func(s *store.DeploymentSpec) { s.Model = "/models/../etc" },
		"bad env key":       func(s *store.DeploymentSpec) { s.Env = map[string]string{"bad key": "x"} },
		"bad gpus":          func(s *store.DeploymentSpec) { s.GPUs = "0;rm -rf" },
		"low port":          func(s *store.DeploymentSpec) { s.Port = 80 },
		"image with space":  func(s *store.DeploymentSpec) { s.Image = "vllm/vllm-openai --privileged" },
	}
	for name, mut := range bad {
		s := spec()
		mut(&s)
		if s.Validate() == "" {
			t.Errorf("%s accepted", name)
		}
	}
	a, b := spec(), spec()
	b.Args = append(b.Args, "--enable-prefix-caching")
	if a.Hash() == b.Hash() || a.Hash() != spec().Hash() || !strings.HasPrefix(a.Hash(), "") {
		t.Fatal("hash should change with config and be stable otherwise")
	}
}

// A deployment whose spec no longer validates on this node (image dropped
// from RST_FABRIC_ALLOWED_IMAGES, a newly reserved argument) can still be
// stopped; running it is still refused.
func TestStopDoesNotRequireValidSpec(t *testing.T) {
	for name, mut := range map[string]func(*store.DeploymentSpec){
		"image not allowed": func(s *store.DeploymentSpec) { s.Image = "other/vllm:1" },
		"reserved arg":      func(s *store.DeploymentSpec) { s.Args = []string{"--port=9000"} },
	} {
		fd := &fakeDocker{present: map[string]bool{}, ps: map[string]string{"dep_1": "c1"}}
		m := &manager{allowedImages: []string{"vllm/vllm-openai"}, hfCache: "/data/hf", run: fd.run,
			statuses: map[string]store.DeploymentStatus{}, hc: &http.Client{Timeout: time.Millisecond}}
		sp := spec()
		mut(&sp)

		m.Reconcile([]store.DeploymentSpec{sp})
		if st := m.snapshot(); len(st) != 1 || st[0].Status != "error" || fd.called("rm") {
			t.Fatalf("%s: running an invalid spec: %+v %v", name, st, fd.calls)
		}
		sp.DesiredState = "stopped"
		m.Reconcile([]store.DeploymentSpec{sp})
		if st := m.snapshot(); !fd.called("rm -f c1") || len(st) != 1 || st[0].Status != "stopped" {
			t.Fatalf("%s: not stopped: %+v %v", name, st, fd.calls)
		}
	}
}

func TestHideSecrets(t *testing.T) {
	in := []string{"run", "-d", "--name", "x", "--ipc=host", "--gpus", `"device=0"`, "-e", "HF_TOKEN=hf_1", "-e", "A=b", "-e", "DOCKER_AUTH_TOKEN=x",
		"-e", "LD_PRELOAD=/evil.so", "-e", "VLLM_API_KEY=k=1", "img", "-e", "OTHER_KEY=2"}
	out, env := hideSecrets(in)
	want := []string{"run", "-d", "--name", "x", "--ipc=host", "--gpus", `"device=0"`, "-e", "HF_TOKEN", "-e", "A=b", "-e", "DOCKER_AUTH_TOKEN=x",
		"-e", "LD_PRELOAD=/evil.so", "-e", "VLLM_API_KEY", "img", "-e", "OTHER_KEY=2"}
	if !slices.Equal(out, want) || !slices.Equal(env, []string{"HF_TOKEN=hf_1", "VLLM_API_KEY=k=1"}) {
		t.Fatalf("args %v\nenv %v", out, env)
	}
	if in[8] != "HF_TOKEN=hf_1" {
		t.Fatal("input changed")
	}
}

// The node's own token is not sent to an endpoint a task names.
func TestTaskTokenStaysWithEndpoint(t *testing.T) {
	t.Setenv("HF_TOKEN", "node-token")
	t.Setenv("HF_ENDPOINT", "https://hub.internal")
	for _, c := range []struct{ endpoint, token, want string }{
		{"", "", "node-token"},
		{"https://hub.internal", "", "node-token"},
		{"https://evil.example", "", ""},
		{"https://hf-mirror.com", "own", "own"},
	} {
		if got := taskToken(store.ModelTaskSpec{HFEndpoint: c.endpoint, HFToken: c.token}); got != c.want {
			t.Errorf("%+v: token %q", c, got)
		}
	}
}
