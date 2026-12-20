// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const nodeTokenPrefix = "fnd_"

func (s *Server) listNodes(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListNodes(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Server) createNode(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || charsExceeds(in.Name, 100) {
		writeError(w, http.StatusBadRequest, "invalid", "节点名称不能为空且不超过 100 字符")
		return
	}
	secret := newNodeToken()
	n := &store.Node{ID: newID("node_"), Name: in.Name, TokenHash: gateway.HashKey(secret), Info: store.NodeInfo{GPUs: []store.GPU{}}}
	if err := s.Store.CreateNode(r.Context(), n); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "node.create", "node", n.ID, map[string]string{"name": n.Name})
	writeJSON(w, http.StatusCreated, map[string]any{"node": n, "token": secret})
}

func newNodeToken() string {
	b := make([]byte, 30)
	_, _ = rand.Read(b)
	return nodeTokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}

// regenerateNodeToken: POST /api/nodes/{id}/token. The agent is refused until
// it is given the new token; the models it runs keep running.
func (s *Server) regenerateNodeToken(w http.ResponseWriter, r *http.Request) {
	secret := newNodeToken()
	id := r.PathValue("id")
	if err := s.Store.SetNodeToken(r.Context(), id, gateway.HashKey(secret)); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "node.token", "node", id, nil)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"token": secret})
}

// approveNode: POST /api/nodes/{id}/approve accepts what the node's agent is
// waiting for. The address is sent back, so that nothing else is accepted than
// what the administrator was shown.
func (s *Server) approveNode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address string `json:"address"`
	}
	if !decode(w, r, &in) {
		return
	}
	n, err := s.Store.ApproveNode(r.Context(), r.PathValue("id"), in.Address)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusConflict, "nothing_pending", "节点的上报内容已变化，请刷新后重试")
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "node.approve", "node", n.ID, map[string]string{"name": n.Name, "address": in.Address})
	writeJSON(w, http.StatusOK, map[string]any{"node": n})
}

func (s *Server) deleteNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteNode(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "node.delete", "node", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

// updateNode changes a node's labels (automatic placement only uses nodes
// carrying all labels a deployment asks for).
func (s *Server) updateNode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Labels map[string]string `json:"labels"`
	}
	if !decode(w, r, &in) {
		return
	}
	if msg := store.ValidateLabels(in.Labels); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	id := r.PathValue("id")
	if err := s.Store.SetNodeLabels(r.Context(), id, in.Labels); err != nil {
		storeError(w, err)
		return
	}
	n, err := s.Store.GetNode(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "node.update", "node", id, map[string]any{"labels": n.Labels})
	writeJSON(w, http.StatusOK, map[string]any{"node": n})
}

// agentHeartbeat receives telemetry from rst-ai-fabric-agent (node token auth).
func (s *Server) agentHeartbeat(w http.ResponseWriter, r *http.Request) {
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(secret, nodeTokenPrefix) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "missing node token")
		return
	}
	var in struct {
		Hostname    string                   `json:"hostname"`
		Info        store.NodeInfo           `json:"info"`
		Deployments []store.DeploymentStatus `json:"deployments"`
		ModelCache  *store.ModelCache        `json:"model_cache"` // agents with info.model_files, see modelfiles.go
		ModelTasks  []store.ModelTaskStatus  `json:"model_tasks"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)) // logs tails plus up to 500 cached models
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON")
		return
	}
	if len(in.Info.GPUs) > 64 {
		in.Info.GPUs = in.Info.GPUs[:64]
	}
	for i := range in.Info.GPUs {
		if p := in.Info.GPUs[i].Processes; len(p) > 32 {
			in.Info.GPUs[i].Processes = p[:32]
		}
		if m := in.Info.GPUs[i].MIG; len(m) > 7 { // an A100/H100 has at most 7
			in.Info.GPUs[i].MIG = m[:7]
		}
	}
	if len(in.Info.Disks) > 8 {
		in.Info.Disks = in.Info.Disks[:8]
	}
	n, err := s.Store.ReportNode(r.Context(), gateway.HashKey(strings.TrimSpace(secret)), truncateStr(in.Hostname, 255), s.ip(r), in.Info)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "unknown node token")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	in.Info = n.Info // without what an administrator has not accepted yet
	if err := s.Store.RecordNodeMetrics(r.Context(), n.ID, in.Info); err != nil {
		slog.Warn("record node metrics", "node", n.ID, "err", err)
	}
	var specs []store.DeploymentSpec
	if in.Info.Manage {
		if specs, err = s.Store.Specs(r.Context(), n.ID); err != nil {
			internalError(w, err)
			return
		}
		var blocked map[string]string
		specs, blocked = specsForAgent(specs, in.Info)
		for i, st := range in.Deployments {
			if msg := blocked[st.ID]; msg != "" && st.Status == "error" {
				in.Deployments[i].Message = msg
			}
		}
	}
	if len(in.Deployments) > 0 {
		if err := s.Store.ReportDeployments(r.Context(), n.ID, in.Deployments); err != nil {
			internalError(w, err)
			return
		}
	}
	resp := map[string]any{"ok": true, "node_id": n.ID, "interval_seconds": 15}
	if u := agentUpdateFor(s.Agents, in.Info); u != nil {
		resp["agent_update"] = u
	}
	if in.Info.Manage {
		resp["deployments"] = specs
		// Poll faster while something is converging.
		for _, st := range in.Deployments {
			if st.Status == "starting" {
				resp["interval_seconds"] = 5
			}
		}
	}
	if in.Info.Manage && in.Info.ModelFiles {
		tasks, err := s.agentModelFiles(r.Context(), n.ID, in.ModelCache, in.ModelTasks)
		if err != nil {
			internalError(w, err)
			return
		}
		resp["model_tasks"] = tasks
	}
	writeJSON(w, http.StatusOK, resp)
}

func truncateStr(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// nodeWindows: range for the node detail charts and traffic (samples are
// kept 7 days, so no 30d).
var nodeWindows = map[string]struct {
	span, step time.Duration
}{
	"1h":  {time.Hour, time.Minute},
	"24h": {24 * time.Hour, 10 * time.Minute},
	"7d":  {7 * 24 * time.Hour, time.Hour},
}

type servedUpstream struct {
	ModelID   string         `json:"model_id"`
	ModelName string         `json:"model_name"`
	Upstream  store.Upstream `json:"upstream"`
	Host      string         `json:"host"`
	Requests  int64          `json:"requests"`
	Errors    int64          `json:"errors"`
	Tokens    int64          `json:"tokens"`
	AvgLatMS  float64        `json:"avg_latency_ms"`
}

// nodeAddrs is every name the gateway may use to reach the node; for a cluster
// host:port of its deployments, as others may share the host.
func nodeAddrs(n *store.Node, deps []*store.Deployment) map[string]bool {
	out := map[string]bool{}
	if n.Info.Cluster != nil { // the agent's own address is that of a pod or a shared gateway
		for _, d := range deps {
			if h := n.HostOf(d); h != "" {
				out[strings.ToLower(net.JoinHostPort(h, strconv.Itoa(d.Port)))] = true
			}
		}
		return out
	}
	for _, a := range []string{n.Address, n.AgentIP, n.Info.AdvertiseHost, n.Hostname} {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
			out[a] = true
		}
	}
	return out
}

// nodeDetail: GET /api/nodes/{id}?range=1h|24h|7d. The node, its chart
// history, deployments, and the model upstreams that point at it with
// their traffic in the window.
func (s *Server) nodeDetail(w http.ResponseWriter, r *http.Request) {
	rng := r.URL.Query().Get("range")
	if rng == "" {
		rng = "24h"
	}
	win, ok := nodeWindows[rng]
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid", "range 只能是 1h、24h 或 7d")
		return
	}
	ctx := r.Context()
	n, err := s.Store.GetNode(ctx, r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	since := time.Now().Add(-win.span)
	metrics, err := s.Store.NodeMetrics(ctx, n.ID, since, win.step)
	if err != nil {
		internalError(w, err)
		return
	}
	deps, err := s.Store.ListDeployments(ctx, n.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	for _, d := range deps {
		d.LogsTail = "" // shown on the deployments tab
		hideDeploymentKey(d)
	}
	models, err := s.Store.ListModels(ctx)
	if err != nil {
		internalError(w, err)
		return
	}
	addrs := nodeAddrs(n, deps)
	served := []servedUpstream{}
	hosts := map[string]bool{}
	for _, m := range models {
		pm := s.present(m)
		for _, u := range pm.Upstreams {
			pu, err := url.Parse(u.URL)
			if err != nil || !addrs[strings.ToLower(pu.Hostname())] && !addrs[strings.ToLower(pu.Host)] {
				continue
			}
			served = append(served, servedUpstream{ModelID: m.ID, ModelName: m.Name, Upstream: u, Host: pu.Host})
			hosts[pu.Host] = true
		}
	}
	list := make([]string, 0, len(hosts))
	for h := range hosts {
		list = append(list, h)
	}
	traffic, err := s.Store.TrafficByUpstream(ctx, list, since)
	if err != nil {
		internalError(w, err)
		return
	}
	var totals struct {
		Requests int64   `json:"requests"`
		Errors   int64   `json:"errors"`
		Tokens   int64   `json:"tokens"`
		AvgLatMS float64 `json:"avg_latency_ms"`
	}
	var latSum float64
	var okReqs int64
	for _, t := range traffic {
		totals.Requests += t.Requests
		totals.Errors += t.Errors
		totals.Tokens += t.Tokens
		latSum += t.AvgLatencyMS * float64(t.Requests-t.Errors)
		okReqs += t.Requests - t.Errors
	}
	if okReqs > 0 {
		totals.AvgLatMS = latSum / float64(okReqs)
	}
	byModel := map[string]*store.Model{}
	for _, m := range models {
		byModel[m.ID] = m
	}
	for i := range served {
		names := map[string]bool{}
		for _, nm := range byModel[served[i].ModelID].LogNames() {
			names[nm] = true
		}
		for _, t := range traffic {
			if t.Upstream == served[i].Host && names[t.Model] {
				su := &served[i]
				if ok := su.Requests - su.Errors + t.Requests - t.Errors; ok > 0 {
					su.AvgLatMS = (su.AvgLatMS*float64(su.Requests-su.Errors) + t.AvgLatencyMS*float64(t.Requests-t.Errors)) / float64(ok)
				}
				su.Requests += t.Requests
				su.Errors += t.Errors
				su.Tokens += t.Tokens
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"node": n, "metrics": metrics, "deployments": deps,
		"upstreams": served, "traffic": totals})
}
