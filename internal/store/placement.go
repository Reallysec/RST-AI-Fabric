// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Placement is set on a deployment the gateway placed itself: it picked the
// node and GPUs. The agent never sees it, so it does not change the spec hash.
type Placement struct {
	Auto      bool              `json:"auto"`
	GPUs      int               `json:"gpus"`                 // how many GPUs (or one MIG slice when 1)
	MemoryMiB int               `json:"memory_mib,omitempty"` // GPU memory the model needs in all, 0 = any GPU
	Labels    map[string]string `json:"labels,omitempty"`     // only nodes with all these labels
	Strategy  string            `json:"strategy,omitempty"`   // see Placement strategies; "" = binpack
	// Failover moves the deployment to another node when its node has been
	// offline for a while.
	Failover bool `json:"failover,omitempty"`
	// Group is the id of the deployment this one is a replica of (see
	// AddReplica); placement keeps a group's members on different nodes.
	Group string `json:"group,omitempty"`
}

// GroupOf is the replica group of d: its own id unless it is a replica.
func GroupOf(d *Deployment) string {
	if d.Placement != nil && d.Placement.Group != "" {
		return d.Placement.Group
	}
	return d.ID
}

// AddReplica creates d, a copy of the deployment of, and registers it with
// every model of's registered upstreams, under the same names, its own key
// and the address host:port, in one transaction: a replica serves the same
// models as the deployment it copies. It returns how many upstreams it added.
func (s *Store) AddReplica(ctx context.Context, d *Deployment, of, host string) (int, error) {
	env, _ := json.Marshal(d.Env)
	added := 0
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		src, hosts, err := lockDeployment(ctx, tx, of)
		if err != nil {
			return err
		}
		ups, err := registeredUpstreams(ctx, tx, src, hosts)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO deployments (id, node_id, name, image, model, served_model_name, port, gpus, args, env, desired_state, engine, health_path, loras, gpu_count, gpu_type, placement)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING created_at`,
			d.ID, d.NodeID, d.Name, d.Image, d.Model, d.ServedModelName, d.Port, d.GPUs, d.Args, env, d.DesiredState, d.EngineName(), d.HealthPath, lorasJSON(d.Loras), d.GPUCount, d.GPUType, placementJSON(d.Placement)).Scan(&d.CreatedAt); err != nil {
			return err
		}
		if err := saveRevision(ctx, tx, nil, d); err != nil {
			return err
		}
		for i, u := range ups {
			if _, err := tx.Exec(ctx, `INSERT INTO model_upstreams (id, model_id, position, url, upstream_model, api_key, weight, enabled, provider)
				SELECT $1, o.model_id, (SELECT COALESCE(max(position), 0) + 1 FROM model_upstreams WHERE model_id = o.model_id), $2, o.upstream_model, $3, o.weight, o.enabled, o.provider
				FROM model_upstreams o WHERE o.id = $4`,
				fmt.Sprintf("ups_%s%d", strings.TrimPrefix(d.ID, "dep_"), i), fmt.Sprintf("http://%s:%d/v1", host, d.Port), d.Env[DeploymentKeyEnv], u.ID); err != nil {
				return err
			}
		}
		added = len(ups)
		return nil
	})
	return added, err
}

// Placement strategies: fill nodes one after another, or spread deployments
// over as many nodes as possible.
const (
	StrategyBinpack = "binpack"
	StrategySpread  = "spread"
)

var reLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,62}$`)

// ValidateLabels checks node labels and placement label selectors.
func ValidateLabels(l map[string]string) string {
	if len(l) > 20 {
		return "标签最多 20 个"
	}
	for k, v := range l {
		if !reLabel.MatchString(k) || !reLabel.MatchString(v) {
			return "标签格式不正确：" + k + "=" + v + "（字母、数字和 . _ / -，最长 63 个字符）"
		}
	}
	return ""
}

// Validate checks a placement; nil (chosen by hand) is valid.
func (p *Placement) Validate() string {
	switch {
	case p == nil:
		return ""
	case !p.Auto:
		return "放置设置只用于自动选择节点的部署"
	case p.GPUs < 1 || p.GPUs > 16:
		return "GPU 数量需在 1–16 之间"
	case p.MemoryMiB < 0:
		return "显存需求不能为负数"
	case p.Strategy != "" && p.Strategy != StrategyBinpack && p.Strategy != StrategySpread:
		return "放置策略只能是 binpack 或 spread"
	}
	return ValidateLabels(p.Labels)
}

// placementJSON stores "chosen by hand" as {}.
func placementJSON(p *Placement) []byte {
	if p == nil {
		return []byte(`{}`)
	}
	b, _ := json.Marshal(p)
	return b
}

func scanPlacement(raw []byte) *Placement {
	var p Placement
	if json.Unmarshal(raw, &p) != nil || !p.Auto {
		return nil
	}
	return &p
}

// SetNodeLabels replaces a node's labels.
func (s *Store) SetNodeLabels(ctx context.Context, id string, labels map[string]string) error {
	if labels == nil {
		labels = map[string]string{}
	}
	raw, _ := json.Marshal(labels)
	tag, err := s.DB.Exec(ctx, `UPDATE nodes SET labels=$2 WHERE id=$1`, id, raw)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ErrMoved: the deployment was no longer on the node a move started from.
var ErrMoved = errors.New("deployment moved meanwhile")

// MoveDeployment puts a deployment on another node, on the given GPUs and
// port, and repoints the model upstreams registered for it to host:port, in
// one transaction. The old node's agent then removes the container (it is no
// longer in its specs) and the new one starts it.
func (s *Store) MoveDeployment(ctx context.Context, id, from, to, gpus string, port int, host, by string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		old, hosts, err := lockDeployment(ctx, tx, id)
		if err != nil {
			return err
		}
		if old.NodeID != from {
			return ErrMoved
		}
		ups, err := registeredUpstreams(ctx, tx, old, hosts)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE deployments SET node_id=$2, gpus=$3, port=$4, status='pending', status_message='',
			container_id='', logs_tail='', status_at=NULL WHERE id=$1`, id, to, gpus, port); err != nil {
			return err
		}
		d := *old
		d.GPUs, d.Port, d.ChangedBy = gpus, port, by
		if err := saveRevision(ctx, tx, old, &d); err != nil {
			return err
		}
		for _, u := range ups {
			if _, err := tx.Exec(ctx, `UPDATE model_upstreams SET url=$2 WHERE id=$1`, u.ID, fmt.Sprintf("http://%s:%d/v1", host, port)); err != nil {
				return err
			}
		}
		return nil
	})
}
