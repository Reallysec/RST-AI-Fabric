// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// An agent from before engines existed must not replace an SGLang container
// with a vLLM one.
func TestSpecsForAgent(t *testing.T) {
	specs := func() []store.DeploymentSpec {
		return []store.DeploymentSpec{
			{ID: "v", Image: "vllm/vllm-openai:latest", Engine: "vllm", DesiredState: "running"},
			{ID: "s", Image: "lmsysorg/sglang:latest", Engine: "sglang", DesiredState: "running"},
			{ID: "x", Image: "lmsysorg/sglang:latest", Engine: "sglang", DesiredState: "stopped"},
		}
	}
	out, blocked := specsForAgent(specs(), store.NodeInfo{})
	if out[0].Image != "vllm/vllm-openai:latest" || out[1].Image == "lmsysorg/sglang:latest" || out[2].DesiredState != "stopped" {
		t.Fatalf("old agent got %+v", out)
	}
	if blocked["v"] != "" || blocked["s"] != msgOldAgent || blocked["x"] != "" {
		t.Fatalf("blocked = %v", blocked)
	}
	out, blocked = specsForAgent(specs(), store.NodeInfo{Engines: []string{"vllm", "sglang"}})
	if out[1].Image != "lmsysorg/sglang:latest" || len(blocked) != 0 {
		t.Fatalf("current agent got %+v %v", out, blocked)
	}

	lora := []store.DeploymentSpec{{ID: "l", Image: "vllm/vllm-openai:latest", DesiredState: "running", Loras: []store.Lora{{Name: "a", Path: "org/a"}}}}
	if out, blocked := specsForAgent(lora, store.NodeInfo{Engines: []string{"vllm"}}); out[0].Image == "vllm/vllm-openai:latest" || blocked["l"] != msgOldAgentLora {
		t.Fatalf("agent without adapters got %+v %v", out, blocked)
	}
}

func TestCheckMIG(t *testing.T) {
	info := store.NodeInfo{GPUs: []store.GPU{
		{Index: 0, MIG: []store.MIGDevice{{ID: "0:0"}, {ID: "0:1"}}},
		{Index: 1},
	}}
	for _, ok := range []string{"all", "1", "0:1", "0:0,0:1,1"} {
		if msg := checkMIG(info, ok); msg != "" {
			t.Errorf("%s: %s", ok, msg)
		}
	}
	for _, bad := range []string{"0", "0:2", "1:0", "0,1"} {
		if checkMIG(info, bad) == "" {
			t.Errorf("%s accepted", bad)
		}
	}
	if msg := translate(checkMIG(info, "0")); msg != "GPU 0 has MIG enabled: choose its slices" {
		t.Errorf("english: %s", msg)
	}
	if msg := translate(checkMIG(store.NodeInfo{}, "0:1")); msg != "The node has no MIG slice 0:1 (agents report MIG slices from 1.2.24)" {
		t.Errorf("english: %s", msg)
	}
	if checkMIG(store.NodeInfo{Cluster: &store.ClusterInfo{}}, "0:1") != "" {
		t.Error("a cluster does not use GPU indexes")
	}
}
