// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func gpuNode(id string, mib ...float64) *store.Node {
	n := &store.Node{ID: id, Name: id, Online: true, Labels: map[string]string{},
		Info: store.NodeInfo{Manage: true, Engines: []string{"vllm"}}}
	for i, m := range mib {
		n.Info.GPUs = append(n.Info.GPUs, store.GPU{Index: i, MemoryTotal: m})
	}
	return n
}

func autoDep(gpus, memMiB int, strategy string) *store.Deployment {
	return &store.Deployment{DeploymentSpec: store.DeploymentSpec{ID: "new", Name: "qwen", Image: "vllm/vllm-openai:latest", Port: 8000},
		Placement: &store.Placement{Auto: true, GPUs: gpus, MemoryMiB: memMiB, Strategy: strategy}}
}

func onNode(id, node, gpus string, port int) *store.Deployment {
	return &store.Deployment{DeploymentSpec: store.DeploymentSpec{ID: id, Name: id, GPUs: gpus, Port: port}, NodeID: node}
}

func TestPlaceStrategies(t *testing.T) {
	a := gpuNode("a", 24576, 24576, 24576, 24576)
	b := gpuNode("b", 24576, 24576, 24576, 24576)
	others := []*store.Deployment{onNode("x", "a", "0,1", 8000)}

	at, msg := place(autoDep(1, 0, ""), []*store.Node{a, b}, others, "")
	if at == nil || at.node.ID != "a" || at.gpus != "2" || at.port != 8001 {
		t.Fatalf("binpack: got %+v %q, want a, GPU 2, port 8001 (8000 taken)", at, msg)
	}
	at, _ = place(autoDep(1, 0, store.StrategySpread), []*store.Node{a, b}, others, "")
	if at == nil || at.node.ID != "b" || at.gpus != "0" || at.port != 8000 {
		t.Fatalf("spread: got %+v, want b, GPU 0, port 8000", at)
	}
	at, _ = place(autoDep(2, 0, ""), []*store.Node{a, b}, others, "a")
	if at == nil || at.node.ID != "b" || at.gpus != "0,1" {
		t.Fatalf("excluded node: got %+v", at)
	}
}

func TestPlaceMemoryAndSlices(t *testing.T) {
	small := gpuNode("small", 16384, 16384)
	big := gpuNode("big", 81920)
	big.Info.GPUs[0].MIG = []store.MIGDevice{{ID: "0:0", MemoryMiB: 40960}, {ID: "0:1", MemoryMiB: 20480}}

	// 30 GiB: no 16 GiB card, the smallest slice that holds it.
	at, msg := place(autoDep(1, 30*1024, ""), []*store.Node{small, big}, nil, "")
	if at == nil || at.node.ID != "big" || at.gpus != "0:0" {
		t.Fatalf("got %+v %q, want slice 0:0 on big", at, msg)
	}
	// Two GPUs cannot be MIG slices; 2 × 16 GiB holds 30 GiB.
	at, _ = place(autoDep(2, 30*1024, ""), []*store.Node{small, big}, nil, "")
	if at == nil || at.node.ID != "small" || at.gpus != "0,1" {
		t.Fatalf("got %+v, want both GPUs of small", at)
	}
	// "all" holds every GPU of a node.
	at, msg = place(autoDep(1, 0, ""), []*store.Node{small}, []*store.Deployment{onNode("x", "small", "all", 8000)}, "")
	if at != nil || !strings.Contains(msg, "small：空闲 GPU 不足（需要 1 块）") {
		t.Fatalf("got %+v %q", at, msg)
	}
}

func TestPlaceFilters(t *testing.T) {
	off := gpuNode("off", 24576)
	off.Online = false
	noManage := gpuNode("nomanage", 24576)
	noManage.Info.Manage = false
	cluster := gpuNode("cluster", 24576)
	cluster.Info.Cluster = &store.ClusterInfo{}
	zoneB := gpuNode("zoneb", 24576)
	zoneB.Labels["zone"] = "b"
	same := gpuNode("same", 24576)
	zoneA := gpuNode("zonea", 24576)
	zoneA.Labels["zone"] = "a"
	nodes := []*store.Node{off, noManage, cluster, zoneB, same, zoneA}
	others := []*store.Deployment{onNode("qwen", "same", "", 9000)} // its name is "qwen" too
	others[0].Name = "qwen"

	d := autoDep(1, 0, "")
	at, msg := place(d, nodes, others, "")
	if at == nil || at.node.ID != "zoneb" { // zonea also fits; binpack ties go to the first by name order given
		t.Fatalf("got %+v %q", at, msg)
	}
	d.Placement.Labels = map[string]string{"zone": "a"}
	if at, _ = place(d, nodes, others, ""); at == nil || at.node.ID != "zonea" {
		t.Fatalf("labels: got %+v", at)
	}
	d.Placement.Labels = map[string]string{"zone": "c"}
	at, msg = place(d, nodes, others, "")
	if at != nil || !strings.Contains(msg, "zone=c") || strings.Contains(msg, "off") { // nodes without the labels are not listed
		t.Fatalf("got %+v %q", at, msg)
	}
	d.Placement.Labels = nil
	if at, msg = place(d, []*store.Node{off}, nil, ""); at != nil || !strings.Contains(msg, "off：离线") {
		t.Fatalf("got %+v %q", at, msg)
	}
	if got := translate(msg); got != "No node can take this deployment: off: offline" {
		t.Errorf("English: %q", got)
	}
	d.Placement.Labels = nil
	at, msg = place(d, []*store.Node{same, noManage}, others, "")
	if at != nil || !strings.Contains(msg, "same：已有同名部署") || !strings.Contains(msg, "未开启远程管理") {
		t.Fatalf("got %+v %q", at, msg)
	}
	amd := gpuNode("amd", 196608)
	amd.Info.GPUVendor = "amd"
	if at, _ = place(d, []*store.Node{amd, zoneA}, others, ""); at == nil || at.node.ID != "zonea" {
		t.Fatalf("a CUDA image on an AMD node: got %+v", at)
	}
	rocm := autoDep(1, 0, "")
	rocm.Image = "vllm/vllm-openai-rocm:latest"
	if at, _ = place(rocm, []*store.Node{zoneA, amd}, others, ""); at == nil || at.node.ID != "amd" {
		t.Fatalf("a ROCm image: got %+v", at)
	}
	if got := translate(msg); cjk.MatchString(got) {
		t.Errorf("no English: %q", got)
	}
}

func TestPlacementValidate(t *testing.T) {
	var none *store.Placement
	if none.Validate() != "" {
		t.Error("nil is valid")
	}
	for _, p := range []store.Placement{
		{Auto: false, GPUs: 1},
		{Auto: true, GPUs: 0},
		{Auto: true, GPUs: 1, Strategy: "random"},
		{Auto: true, GPUs: 1, Labels: map[string]string{"bad key": "x"}},
	} {
		if p.Validate() == "" {
			t.Errorf("%+v should be invalid", p)
		}
	}
}

func TestDown(t *testing.T) {
	now := time.Now()
	seen := now.Add(-failoverAfter - time.Second)
	recent := now.Add(-time.Minute)
	if !down(&store.Node{LastSeenAt: &seen}, now) || down(&store.Node{LastSeenAt: &recent}, now) || down(&store.Node{}, now) || down(nil, now) {
		t.Error("down")
	}
}

func TestPlaceReplicaSpreads(t *testing.T) {
	a := gpuNode("a", 24576, 24576, 24576, 24576)
	b := gpuNode("b", 24576, 24576)
	root := onNode("root", "a", "0", 8000)
	d := autoDep(1, 0, "") // binpack alone would pick a, the fuller node
	d.Placement.Group = "root"
	at, msg := place(d, []*store.Node{a, b}, []*store.Deployment{root}, "")
	if at == nil || at.node.ID != "b" {
		t.Fatalf("got %+v %q, want b: a already runs a member of the group", at, msg)
	}
	// Every node has a member: the strategy decides again.
	peer := onNode("r2", "b", "0", 8000)
	peer.Placement = &store.Placement{Auto: true, GPUs: 1, Group: "root"}
	at, _ = place(d, []*store.Node{a, b}, []*store.Deployment{root, peer}, "")
	if at == nil || at.node.ID != "b" || at.gpus != "1" {
		t.Fatalf("got %+v, want b GPU 1 (binpack: fewest units left)", at)
	}
}
