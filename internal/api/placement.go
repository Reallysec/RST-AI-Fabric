// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// gpuUnit is something a deployment can be given: a whole GPU, or one MIG
// slice of a GPU that has MIG enabled.
type gpuUnit struct {
	id        string // as written in DeploymentSpec.GPUs: "1" or "0:2"
	gpu       int
	memoryMiB float64
	slice     bool
}

// freeUnits returns the node's GPUs and MIG slices no other deployment on it
// holds. Stopped deployments hold theirs too: autoscaling starts them again.
func freeUnits(n *store.Node, others []*store.Deployment) []gpuUnit {
	held := map[string]bool{}
	for _, d := range others {
		if d.NodeID != n.ID {
			continue
		}
		if d.GPUs == "all" {
			return nil
		}
		for _, id := range strings.Split(d.GPUs, ",") {
			held[id] = true
		}
	}
	var out []gpuUnit
	for _, g := range n.Info.GPUs {
		id := strconv.Itoa(g.Index)
		if len(g.MIG) == 0 {
			if !held[id] {
				out = append(out, gpuUnit{id: id, gpu: g.Index, memoryMiB: g.MemoryTotal})
			}
			continue
		}
		for _, m := range g.MIG {
			if !held[m.ID] {
				out = append(out, gpuUnit{id: m.ID, gpu: g.Index, memoryMiB: m.MemoryMiB, slice: true})
			}
		}
	}
	return out
}

// pickUnits chooses count units each holding at least need MiB, the smallest
// that do, so larger GPUs stay free for larger models. Tensor parallelism
// cannot span MIG slices, so more than one unit means whole GPUs.
func pickUnits(free []gpuUnit, count int, need float64) []gpuUnit {
	var fit []gpuUnit
	for _, u := range free {
		if u.memoryMiB >= need && (count == 1 || !u.slice) {
			fit = append(fit, u)
		}
	}
	if len(fit) < count {
		return nil
	}
	slices.SortStableFunc(fit, func(a, b gpuUnit) int {
		return cmp.Or(cmp.Compare(a.memoryMiB, b.memoryMiB), cmp.Compare(a.gpu, b.gpu))
	})
	picked := fit[:count]
	slices.SortFunc(picked, func(a, b gpuUnit) int { return compareGPUIDs(a.id, b.id) })
	return picked
}

func compareGPUIDs(a, b string) int {
	ga, sa, _ := strings.Cut(a, ":")
	gb, sb, _ := strings.Cut(b, ":")
	na, _ := strconv.Atoi(ga)
	nb, _ := strconv.Atoi(gb)
	ia, _ := strconv.Atoi(sa)
	ib, _ := strconv.Atoi(sb)
	return cmp.Or(cmp.Compare(na, nb), cmp.Compare(ia, ib))
}

// placement is where place puts a deployment.
type placement struct {
	node *store.Node
	gpus string
	port int
}

// place picks a node, GPUs and port for d by its Placement among nodes;
// others are all deployments (d itself is skipped), exclude is a node not to
// use. msg says why no node fits.
func place(d *store.Deployment, nodes []*store.Node, others []*store.Deployment, exclude string) (*placement, string) {
	p := d.Placement
	need := 0.0
	if p.MemoryMiB > 0 {
		need = float64(p.MemoryMiB) / float64(p.GPUs)
	}
	type candidate struct {
		placement
		peers int // members of d's replica group already on the node
		left  int // free units after placing
	}
	group := store.GroupOf(d)
	var best *candidate
	var why []string
	note := func(n *store.Node, msg string) { why = append(why, n.Name+"："+msg) }
	rest := slices.DeleteFunc(slices.Clone(others), func(o *store.Deployment) bool { return o.ID == d.ID })
	for _, n := range nodes {
		switch {
		case n.ID == exclude:
			continue
		case n.Info.Cluster != nil: // a cluster places pods itself
			continue
		case !hasLabels(n.Labels, p.Labels):
			continue
		case !n.Online:
			note(n, "离线")
			continue
		}
		if msg := refuseEngine(n.Info, d); msg != "" {
			note(n, msg)
			continue
		}
		// AMD GPUs need a ROCm build of the engine, NVIDIA ones a CUDA build.
		if rocm := strings.Contains(strings.ToLower(d.Image), "rocm"); rocm != (n.Info.GPUVendor == "amd") {
			note(n, "镜像与该节点的 GPU 厂商不符")
			continue
		}
		if slices.ContainsFunc(rest, func(o *store.Deployment) bool { return o.NodeID == n.ID && o.Name == d.Name }) {
			note(n, "已有同名部署")
			continue
		}
		free := freeUnits(n, rest)
		units := pickUnits(free, p.GPUs, need)
		if units == nil {
			note(n, fmt.Sprintf("空闲 GPU 不足（需要 %d 块%s）", p.GPUs, perGPU(need)))
			continue
		}
		ids := make([]string, len(units))
		for i, u := range units {
			ids[i] = u.id
		}
		peers := 0
		for _, o := range rest {
			if o.NodeID == n.ID && store.GroupOf(o) == group {
				peers++
			}
		}
		c := &candidate{placement{n, strings.Join(ids, ","), freePort(n, rest, d.Port)}, peers, len(free) - len(units)}
		// Replicas go to nodes without one first, so one node going down
		// takes as few of them as possible.
		if best == nil || c.peers < best.peers || c.peers == best.peers && better(c.left, best.left, p.Strategy) {
			best = c
		}
	}
	if best == nil {
		msg := "没有可以自动部署的节点"
		if len(p.Labels) > 0 {
			msg += "（只考虑带有标签 " + formatLabels(p.Labels) + " 的节点）"
		}
		if len(why) > 0 {
			msg += "：" + strings.Join(why, "；")
		}
		return nil, msg
	}
	return &best.placement, ""
}

// better: binpack fills the fullest node that fits, spread the emptiest.
// Nodes come sorted by name, so ties go to the first.
func better(left, bestLeft int, strategy string) bool {
	if strategy == store.StrategySpread {
		return left > bestLeft
	}
	return left < bestLeft
}

func perGPU(need float64) string {
	if need <= 0 {
		return ""
	}
	return fmt.Sprintf("，每块至少 %.0f GiB 显存", need/1024)
}

func hasLabels(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

func formatLabels(l map[string]string) string {
	out := make([]string, 0, len(l))
	for k, v := range l {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// freePort is want when no other deployment on the node uses it, else the
// first free port from 8000.
func freePort(n *store.Node, others []*store.Deployment, want int) int {
	used := map[int]bool{}
	for _, o := range others {
		if o.NodeID == n.ID {
			used[o.Port] = true
		}
	}
	if want != 0 && !used[want] {
		return want
	}
	p := 8000
	for used[p] {
		p++
	}
	return p
}
