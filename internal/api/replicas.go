// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const maxReplicas = 8 // also in its error message

// setReplicas changes how many copies of a deployment run: new replicas are
// placed automatically (on nodes without a member of the group first) and
// registered with the models the deployment serves; removing takes the
// newest replicas first and never the deployment itself.
func (s *Server) setReplicas(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Replicas int `json:"replicas"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Replicas < 1 || in.Replicas > maxReplicas {
		writeError(w, http.StatusBadRequest, "invalid", "副本数需在 1–8 之间")
		return
	}
	s.placeMu.Lock()
	defer s.placeMu.Unlock()
	ctx := r.Context()
	d, err := s.Store.GetDeployment(ctx, r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	nodes, err := s.Store.ListNodes(ctx)
	if err != nil {
		internalError(w, err)
		return
	}
	deps, err := s.Store.ListDeployments(ctx, "")
	if err != nil {
		internalError(w, err)
		return
	}
	group := store.GroupOf(d)
	members := groupMembers(deps, group) // the copied deployment first, then oldest first
	root := members[0]                   // the copied deployment, or the oldest replica once it was deleted
	if root.GPUCount > 0 {
		writeError(w, http.StatusBadRequest, "invalid", "K8s 集群上的部署不能设置副本数")
		return
	}
	added, removed := []string{}, []string{}
	registered := -1 // upstreams each new replica got; -1 = none added
	for len(members) > in.Replicas {
		last := members[len(members)-1]
		if err := s.Store.DeleteDeployment(ctx, last.ID); err != nil {
			storeError(w, err)
			return
		}
		removed = append(removed, last.Name)
		members = members[:len(members)-1]
	}
	for len(members) < in.Replicas {
		c := replicaOf(root, group, nodes, deps)
		at, msg := place(c, nodes, deps, "")
		if at == nil {
			s.replicasChanged(r, root, added, removed)
			writeError(w, http.StatusBadRequest, "node_not_ready", "已有 "+strconv.Itoa(len(members))+" 个副本，无法再增加："+msg)
			return
		}
		c.NodeID, c.GPUs, c.Port = at.node.ID, at.gpus, at.port
		if code, msg, err := s.checkDeployment(ctx, c, true); err != nil || msg != "" {
			s.replicasChanged(r, root, added, removed)
			if err != nil {
				internalError(w, err)
			} else {
				writeError(w, http.StatusBadRequest, code, msg)
			}
			return
		}
		host := at.node.HostOf(c)
		if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
			host = "[" + host + "]"
		}
		if u := currentUser(r); u != nil {
			c.ChangedBy = u.Username
		}
		n, err := s.Store.AddReplica(ctx, c, root.ID, host)
		if err != nil {
			s.replicasChanged(r, root, added, removed)
			storeError(w, err)
			return
		}
		registered = n
		added = append(added, c.Name)
		deps = append(deps, c)
		members = append(members, c)
	}
	s.replicasChanged(r, root, added, removed)
	out, err := s.Store.ListDeployments(ctx, "")
	if err != nil {
		internalError(w, err)
		return
	}
	items := groupMembers(out, group)
	for _, d := range items {
		hideDeploymentKey(d)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "registered": registered})
}

// replicasChanged audits what setReplicas did, also when it stopped halfway.
func (s *Server) replicasChanged(r *http.Request, root *store.Deployment, added, removed []string) {
	if len(added) == 0 && len(removed) == 0 {
		return
	}
	s.Catalog.Invalidate() // upstreams were added or removed
	s.audit(r, "deployment.replicas", "deployment", root.ID, map[string]any{"name": root.Name, "added": added, "removed": removed})
}

// groupMembers returns the deployments of a replica group, oldest first.
func groupMembers(deps []*store.Deployment, group string) []*store.Deployment {
	var out []*store.Deployment
	for _, d := range deps {
		if store.GroupOf(d) == group {
			out = append(out, d)
		}
	}
	slices.SortStableFunc(out, func(a, b *store.Deployment) int {
		switch {
		case a.ID == group: // the copied deployment stays first
			return -1
		case b.ID == group:
			return 1
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	return out
}

// replicaOf is a new, unplaced copy of root in group: same spec under a free
// name, its own key, and root's placement with the group set (failover on
// unless root turned it off).
func replicaOf(root *store.Deployment, group string, nodes []*store.Node, deps []*store.Deployment) *store.Deployment {
	c := &store.Deployment{DeploymentSpec: root.DeploymentSpec}
	c.ID = newID("dep_")
	c.DesiredState = "running" // also when autoscaling keeps root stopped
	c.Args = slices.Clone(root.Args)
	c.Loras = slices.Clone(root.Loras)
	c.Env = maps.Clone(root.Env)
	if c.Env == nil {
		c.Env = map[string]string{}
	}
	if root.Env[store.DeploymentKeyEnv] != "" {
		c.Env[store.DeploymentKeyEnv] = newDeploymentKey()
	}
	taken := map[string]bool{}
	for _, d := range deps {
		taken[d.Name] = true
	}
	base := root.Name
	if len(base) > 58 {
		base = strings.TrimRight(base[:58], "-")
	}
	for k := 2; ; k++ {
		if name := base + "-r" + strconv.Itoa(k); !taken[name] {
			c.Name = name
			break
		}
	}
	p := store.Placement{Auto: true, GPUs: rootGPUs(root, nodes), Strategy: store.StrategySpread, Failover: true, Group: group}
	if rp := root.Placement; rp != nil {
		p.MemoryMiB, p.Labels, p.Failover = rp.MemoryMiB, rp.Labels, rp.Failover
		if rp.Strategy != "" {
			p.Strategy = rp.Strategy
		}
	}
	c.Placement = &p
	return c
}

// rootGPUs is how many GPUs (or MIG slices) the copied deployment holds.
func rootGPUs(root *store.Deployment, nodes []*store.Node) int {
	if root.Placement != nil {
		return root.Placement.GPUs
	}
	if root.GPUs != "all" {
		return len(strings.Split(root.GPUs, ","))
	}
	for _, n := range nodes {
		if n.ID == root.NodeID && len(n.Info.GPUs) > 0 {
			return min(len(n.Info.GPUs), 16)
		}
	}
	return 1
}
