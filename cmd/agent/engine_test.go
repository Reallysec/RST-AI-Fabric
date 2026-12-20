// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Containers started before engines existed carry this hash in their label.
// A change here recreates every running container on upgrade.
func TestHashOfExistingDeploymentsIsStable(t *testing.T) {
	const before = "b77c0ebd7894fe74"
	sp := spec()
	if got := sp.Hash(); got != before {
		t.Fatalf("hash changed: %s", got)
	}
	sp.Engine = store.EngineVLLM
	if got := sp.Hash(); got != before {
		t.Fatalf("naming the default engine changed the hash: %s", got)
	}
	sp.Engine = store.EngineSGLang
	if sp.Hash() == before {
		t.Fatal("another engine must recreate the container")
	}
}

func TestEngineArgs(t *testing.T) {
	for _, tc := range []struct {
		engine string
		args   []string
		want   string
	}{
		{"", []string{"--max-model-len", "4096"},
			"--host 0.0.0.0 --port 8000 --model org/m --served-model-name m --max-model-len 4096"},
		{store.EngineSGLang, []string{"--tp-size", "2"},
			"python3 -m sglang.launch_server --host 0.0.0.0 --port 8000 --model-path org/m --served-model-name m --enable-metrics --api-key k1 --tp-size 2"},
		{store.EngineTRTLLM, []string{"--max_seq_len", "4096"},
			"trtllm-serve org/m --host 0.0.0.0 --port 8000 --served_model_name m --max_seq_len 4096"},
		{store.EngineCustom, []string{"serve", "{model}", "--alias={name}", "--port", "{port}", "--key", "{key}", `{"a": 1}`},
			`serve org/m --alias=m --port 8000 --key k1 {"a": 1}`},
	} {
		sp := store.DeploymentSpec{Engine: tc.engine, Model: "org/m", ServedModelName: "m", Args: tc.args,
			Env: map[string]string{store.DeploymentKeyEnv: "k1"}}
		if got := strings.Join(engineArgs(sp), " "); got != tc.want {
			t.Errorf("%q:\n got %s\nwant %s", tc.engine, got, tc.want)
		}
	}
}

func TestLoraArgs(t *testing.T) {
	sp := store.DeploymentSpec{Model: "org/m", ServedModelName: "m", Args: []string{"--max-lora-rank", "8"},
		Loras: []store.Lora{{Name: "a", Path: "org/a"}, {Name: "b", Path: "/models/b"}}}
	want := "--host 0.0.0.0 --port 8000 --model org/m --served-model-name m --enable-lora --max-lora-rank 64 --max-loras 2" +
		" --lora-modules a=org/a b=/models/b --max-lora-rank 8"
	if got := strings.Join(engineArgs(sp), " "); got != want {
		t.Errorf("got %s", got)
	}
	plain := sp
	plain.Loras = nil
	if sp.Hash() == plain.Hash() {
		t.Error("an adapter must recreate the container")
	}
	for i := range 4 {
		sp.Loras = append(sp.Loras, store.Lora{Name: string(rune('c' + i)), Path: "org/x"})
	}
	if got := strings.Join(engineArgs(sp), " "); !strings.Contains(got, "--max-loras 4 --max-cpu-loras 6 ") {
		t.Errorf("got %s", got)
	}
}

func TestCustomEngineNeedsOptIn(t *testing.T) {
	sp := spec()
	sp.Engine, sp.Args = store.EngineCustom, []string{"serve"}
	fd := &fakeDocker{present: map[string]bool{sp.Image: true}, ps: map[string]string{}}
	m := &manager{allowedImages: []string{"vllm/vllm-openai"}, statuses: map[string]store.DeploymentStatus{}, run: fd.run}
	m.Reconcile([]store.DeploymentSpec{sp})
	if fd.called("run") || m.snapshot()[0].Status != "error" {
		t.Fatalf("custom engine ran without opt-in: %+v", m.snapshot())
	}
	m.allowCustom = true
	m.Reconcile([]store.DeploymentSpec{sp})
	if !fd.called("run") {
		t.Fatalf("custom engine did not run: %+v", m.snapshot())
	}
	if !slices.Contains(m.engines(), store.EngineCustom) {
		t.Fatal("custom engine not reported")
	}
}

func TestStatusChangeIsReportedAtOnce(t *testing.T) {
	m := &manager{statuses: map[string]store.DeploymentStatus{}, changed: make(chan struct{}, 1)}
	signalled := func() bool {
		select {
		case <-m.changed:
			return true
		default:
			return false
		}
	}
	for i, tc := range []struct {
		status string
		want   bool
	}{{"running", true}, {"running", false}, {"starting", true}} {
		m.setStatus(store.DeploymentStatus{ID: "d", Status: tc.status})
		if got := signalled(); got != tc.want {
			t.Errorf("step %d: signalled %v", i, got)
		}
	}
}

func TestLogsHideDeploymentKey(t *testing.T) {
	sp := spec()
	sp.Env[store.DeploymentKeyEnv] = "sk-dep-secret"
	m := &manager{run: func(context.Context, time.Duration, ...string) (string, error) {
		return "api_key='sk-dep-secret' ready", nil
	}}
	if got := m.logsTail(context.Background(), sp, "c1"); got != "api_key='***' ready" {
		t.Fatalf("log = %q", got)
	}
}
