// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// failoverAfter is how long a node must have been offline before its
// deployments move. Agents report every 15 s and a node counts as offline
// after 60 s; a short network outage or an agent restart must not move models.
const failoverAfter = 5 * time.Minute

// RunFailover moves running deployments with Placement.Failover off nodes
// that have been offline for failoverAfter. It runs on the active instance
// only (like everything started after the HA wait in cmd/server).
func (s *Server) RunFailover(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	stuck := map[string]string{} // deployment → why it could not move, logged once
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.failover(ctx, time.Now(), stuck); err != nil && ctx.Err() == nil {
			slog.Warn("failover", "err", err)
		}
	}
}

func (s *Server) failover(ctx context.Context, now time.Time, stuck map[string]string) error {
	s.placeMu.Lock()
	defer s.placeMu.Unlock()
	nodes, err := s.Store.ListNodes(ctx)
	if err != nil {
		return err
	}
	deps, err := s.Store.ListDeployments(ctx, "")
	if err != nil {
		return err
	}
	byID := map[string]*store.Node{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	for _, d := range deps {
		from := byID[d.NodeID]
		if d.Placement == nil || !d.Placement.Failover || d.DesiredState != "running" || !down(from, now) {
			delete(stuck, d.ID)
			continue
		}
		to, msg := place(d, nodes, deps, from.ID)
		if to == nil {
			if stuck[d.ID] != msg {
				stuck[d.ID] = msg
				slog.Warn("failover: no node for deployment", "deployment", d.Name, "node", from.Name, "reason", msg)
			}
			continue
		}
		host := to.node.HostOf(d)
		if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
			host = "[" + host + "]"
		}
		if err := s.Store.MoveDeployment(ctx, d.ID, from.ID, to.node.ID, to.gpus, to.port, host, "failover"); err != nil {
			if errors.Is(err, store.ErrMoved) || errors.Is(err, store.ErrNotFound) {
				continue
			}
			return err
		}
		delete(stuck, d.ID)
		s.Catalog.Invalidate()
		// The next ones see where this one went.
		d.NodeID, d.GPUs, d.Port = to.node.ID, to.gpus, to.port
		slog.Info("failover: moved deployment", "deployment", d.Name, "from", from.Name, "to", to.node.Name, "gpus", to.gpus, "port", to.port)
		detail, _ := json.Marshal(map[string]any{"name": d.Name, "from": from.Name, "to": to.node.Name, "gpus": to.gpus, "port": to.port})
		if err := s.Store.InsertAudit(ctx, &store.Audit{Username: "system", Action: "deployment.failover", TargetType: "deployment", TargetID: d.ID, Detail: detail}); err != nil {
			slog.Warn("failover: audit", "err", err)
		}
		s.alertMoved(ctx, d, from, to, now)
	}
	return nil
}

// down: the node has not reported for failoverAfter. A node that never
// reported has nothing running to move.
func down(n *store.Node, now time.Time) bool {
	return n != nil && n.LastSeenAt != nil && now.Sub(*n.LastSeenAt) >= failoverAfter
}

// alertMoved reports a move under the node offline rule. Delivery can be
// slow, so it does not hold up the loop.
func (s *Server) alertMoved(ctx context.Context, d *store.Deployment, from *store.Node, to *placement, now time.Time) {
	if s.Alerts == nil {
		return
	}
	if rules, err := s.Alerts.Rules(ctx); err != nil || !rules.NodeOffline {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		s.Alerts.Fire(ctx, "deployment_moved", "deployment_moved:"+d.ID+":"+now.Format(time.RFC3339),
			fmt.Sprintf("部署已迁移：%s", d.Name),
			fmt.Sprintf("节点 %s 离线超过 %d 分钟，部署 %s 已迁移到节点 %s（GPU %s，端口 %d）。", from.Name, int(failoverAfter.Minutes()), d.Name, to.node.Name, to.gpus, to.port), now)
	}()
}
