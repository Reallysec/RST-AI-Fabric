// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// AutoscaleConfig is a model's scaling setting: how many of its prepared
// deployments run, and when to start or stop one (see internal/autoscale).
type AutoscaleConfig struct {
	Enabled     bool `json:"enabled"`
	MinReplicas int  `json:"min_replicas"`
	MaxReplicas int  `json:"max_replicas"`
	// ScaleUpLoad is the number of running + queued requests per replica that
	// counts as pressure once it has lasted ScaleUpSeconds.
	ScaleUpLoad      int `json:"scale_up_load"`
	ScaleUpSeconds   int `json:"scale_up_seconds"`
	ScaleDownSeconds int `json:"scale_down_seconds"`
	// What users wait for (see gateway.Signals); 0 = not used.
	ScaleUpQueueMS int `json:"scale_up_queue_ms"`
	ScaleUpTTFTMS  int `json:"scale_up_ttft_ms"`
	// Schedule raises MinReplicas in time windows, from ScheduleLeadMinutes
	// before each one, so that the replicas have loaded when it begins.
	Schedule            []AutoscaleWindow `json:"schedule"`
	ScheduleLeadMinutes int               `json:"schedule_lead_minutes"`
}

// AutoscaleWindow is a weekly time window in the server's time zone.
type AutoscaleWindow struct {
	Days []int  `json:"days"` // on which it begins: 1 = Monday ... 7 = Sunday
	From string `json:"from"` // "08:30"
	// To not after From: it ends on the next day (the same time: 24 hours).
	To          string `json:"to"`
	MinReplicas int    `json:"min_replicas"`
}

// contains reports whether now is in the window or at most lead before it.
func (w AutoscaleWindow) contains(now time.Time, lead time.Duration) bool {
	from, err1 := time.Parse("15:04", w.From)
	to, err2 := time.Parse("15:04", w.To)
	if err1 != nil || err2 != nil {
		return false
	}
	now = now.In(time.Local)
	y, m, d := now.Date()
	// Yesterday's window may still run, and tomorrow's lead may have begun.
	for day := d - 1; day <= d+1; day++ {
		start := time.Date(y, m, day, from.Hour(), from.Minute(), 0, 0, time.Local)
		last := day
		if !to.After(from) {
			last++
		}
		end := time.Date(y, m, last, to.Hour(), to.Minute(), 0, 0, time.Local)
		weekday := (int(time.Date(y, m, day, 12, 0, 0, 0, time.Local).Weekday())+6)%7 + 1
		if slices.Contains(w.Days, weekday) && !now.Before(start.Add(-lead)) && now.Before(end) {
			return true
		}
	}
	return false
}

// MinAt is the minimum number of replicas at now: MinReplicas, or more in a
// time window, but never more than MaxReplicas.
func (c AutoscaleConfig) MinAt(now time.Time) int {
	n := c.MinReplicas
	for _, w := range c.Schedule {
		if w.MinReplicas > n && w.contains(now, time.Duration(c.ScheduleLeadMinutes)*time.Minute) {
			n = w.MinReplicas
		}
	}
	return min(n, max(c.MaxReplicas, c.MinReplicas))
}

// DefaultAutoscale is the setting of a model with the given number of
// deployments that can be scaled. All of them may run: a lower maximum would
// stop some as soon as scaling is turned on, whatever the load.
func DefaultAutoscale(deployments int) AutoscaleConfig {
	return AutoscaleConfig{MinReplicas: 1, MaxReplicas: min(max(2, deployments), maxReplicas), ScaleUpLoad: 16, ScaleUpSeconds: 60, ScaleDownSeconds: 600,
		Schedule: []AutoscaleWindow{}, ScheduleLeadMinutes: 10}
}

const (
	maxReplicas = 64
	maxWindows  = 20
)

var clockRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Validate returns a message for the console, or "".
func (c AutoscaleConfig) Validate() string {
	switch {
	case c.MinReplicas < 1:
		return "最少副本数至少为 1"
	case c.MaxReplicas < c.MinReplicas || c.MaxReplicas > maxReplicas:
		return "最多副本数不能小于最少副本数，且不超过 64"
	case c.ScaleUpLoad < 1 || c.ScaleUpLoad > 10000:
		return "每副本请求数需在 1–10000 之间"
	case c.ScaleUpSeconds < 10 || c.ScaleUpSeconds > 3600:
		return "扩容持续时间需在 10–3600 秒之间"
	case c.ScaleDownSeconds < 60 || c.ScaleDownSeconds > 86400:
		return "缩容空闲时间需在 60–86400 秒之间"
	case c.ScaleUpQueueMS != 0 && (c.ScaleUpQueueMS < 100 || c.ScaleUpQueueMS > 600000), c.ScaleUpTTFTMS != 0 && (c.ScaleUpTTFTMS < 100 || c.ScaleUpTTFTMS > 600000):
		return "排队等待和首 Token 时间需在 100–600000 毫秒之间，0 表示不使用"
	case c.ScheduleLeadMinutes < 0 || c.ScheduleLeadMinutes > 120:
		return "提前启动时间需在 0–120 分钟之间"
	case len(c.Schedule) > maxWindows:
		return "时段最多 20 个"
	}
	for _, w := range c.Schedule {
		if !clockRE.MatchString(w.From) || !clockRE.MatchString(w.To) {
			return "时段的开始和结束时间需为 HH:MM"
		}
		if len(w.Days) == 0 || len(w.Days) > 7 || slices.Min(w.Days) < 1 || slices.Max(w.Days) > 7 {
			return "每个时段至少选择一天（1 为周一，7 为周日）"
		}
		if w.MinReplicas < 1 || w.MinReplicas > c.MaxReplicas {
			return "时段的副本数需在 1 和最多副本数之间"
		}
	}
	return ""
}

// Rotation states of a managed deployment. Only an active one gets new
// requests; an admin's disabled upstream is a separate flag (Upstream.Enabled).
const (
	ReplicaActive   = "active"
	ReplicaStarting = "starting" // container starting or model loading
	ReplicaDraining = "draining" // finishing its requests before it is stopped
	ReplicaStopped  = "stopped"
)

// AutoscaleReplica is the controller's record of one deployment.
type AutoscaleReplica struct {
	DeploymentID string
	ModelID      string
	UpstreamID   string
	State        string
	Manual       bool
	StateSince   time.Time
	Failures     int
	RetryAt      *time.Time
	Note         string
}

// DesiredFor is the deployment desired_state that goes with a replica state;
// any other value was written by an admin.
func DesiredFor(state string) string {
	if state == ReplicaStopped {
		return "stopped"
	}
	return "running"
}

// Parked reports that autoscaling keeps the upstream's container stopped or
// is still starting it: there is no server to probe, and its absence is no fault.
func (u Upstream) Parked() bool {
	return u.AutoState == ReplicaStarting || u.AutoState == ReplicaStopped
}

// Live reports whether a server is expected to answer (it may be draining).
func (u Upstream) Live() bool { return u.Enabled && !u.Parked() }

// Routable reports whether the upstream may receive new requests.
func (u Upstream) Routable() bool { return u.Enabled && u.AutoState == "" }

// RegisteredOn reports whether u is the upstream registered for d, which runs
// on node n (nil if unknown).
func RegisteredOn(d *Deployment, n *Node, u Upstream) bool {
	var hosts []string
	if n != nil {
		hosts = []string{n.Address, n.Info.AdvertiseHost, n.AgentIP}
	}
	return registeredUpstream(d, hosts, u)
}

const autoscaleCols = `enabled, min_replicas, max_replicas, scale_up_load, scale_up_seconds, scale_down_seconds,
	scale_up_queue_ms, scale_up_ttft_ms, schedule, schedule_lead_minutes`

// fields are the scan destinations of autoscaleCols.
func (c *AutoscaleConfig) fields() []any {
	return []any{&c.Enabled, &c.MinReplicas, &c.MaxReplicas, &c.ScaleUpLoad, &c.ScaleUpSeconds, &c.ScaleDownSeconds,
		&c.ScaleUpQueueMS, &c.ScaleUpTTFTMS, &c.Schedule, &c.ScheduleLeadMinutes}
}

// GetAutoscale returns the model's setting, nil when it was never saved.
func (s *Store) GetAutoscale(ctx context.Context, modelID string) (*AutoscaleConfig, error) {
	c := &AutoscaleConfig{}
	err := s.DB.QueryRow(ctx, `SELECT `+autoscaleCols+` FROM model_autoscale WHERE model_id=$1`, modelID).Scan(c.fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

func (s *Store) PutAutoscale(ctx context.Context, modelID string, c AutoscaleConfig) error {
	if c.Schedule == nil {
		c.Schedule = []AutoscaleWindow{}
	}
	schedule, err := json.Marshal(c.Schedule)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `INSERT INTO model_autoscale (model_id, `+autoscaleCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (model_id) DO UPDATE SET enabled=EXCLUDED.enabled, min_replicas=EXCLUDED.min_replicas, max_replicas=EXCLUDED.max_replicas,
		scale_up_load=EXCLUDED.scale_up_load, scale_up_seconds=EXCLUDED.scale_up_seconds, scale_down_seconds=EXCLUDED.scale_down_seconds,
		scale_up_queue_ms=EXCLUDED.scale_up_queue_ms, scale_up_ttft_ms=EXCLUDED.scale_up_ttft_ms, schedule=EXCLUDED.schedule,
		schedule_lead_minutes=EXCLUDED.schedule_lead_minutes, updated_at=now()`,
		modelID, c.Enabled, c.MinReplicas, c.MaxReplicas, c.ScaleUpLoad, c.ScaleUpSeconds, c.ScaleDownSeconds,
		c.ScaleUpQueueMS, c.ScaleUpTTFTMS, schedule, c.ScheduleLeadMinutes)
	return err
}

// EnabledAutoscale returns the settings of every model that is scaled, by model id.
func (s *Store) EnabledAutoscale(ctx context.Context) (map[string]AutoscaleConfig, error) {
	rows, err := s.DB.Query(ctx, `SELECT model_id, `+autoscaleCols+` FROM model_autoscale WHERE enabled`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]AutoscaleConfig{}
	for rows.Next() {
		var id string
		var c AutoscaleConfig
		if err := rows.Scan(append([]any{&id}, c.fields()...)...); err != nil {
			return nil, err
		}
		out[id] = c
	}
	return out, rows.Err()
}

// ListReplicas returns every managed deployment, by deployment id.
func (s *Store) ListReplicas(ctx context.Context) (map[string]*AutoscaleReplica, error) {
	rows, err := s.DB.Query(ctx, `SELECT deployment_id, model_id, upstream_id, state, manual, state_since, failures, retry_at, note FROM autoscale_replicas`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*AutoscaleReplica{}
	for rows.Next() {
		var r AutoscaleReplica
		if err := rows.Scan(&r.DeploymentID, &r.ModelID, &r.UpstreamID, &r.State, &r.Manual, &r.StateSince, &r.Failures, &r.RetryAt, &r.Note); err != nil {
			return nil, err
		}
		out[r.DeploymentID] = &r
	}
	return out, rows.Err()
}

func (s *Store) CreateReplica(ctx context.Context, r *AutoscaleReplica) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO autoscale_replicas (deployment_id, model_id, upstream_id, state, manual, state_since) VALUES ($1,$2,$3,$4,$5,$6)`,
		r.DeploymentID, r.ModelID, r.UpstreamID, r.State, r.Manual, r.StateSince)
	return err
}

func (s *Store) DeleteReplica(ctx context.Context, deploymentID string) error {
	_, err := s.DB.Exec(ctx, `DELETE FROM autoscale_replicas WHERE deployment_id=$1`, deploymentID)
	return err
}

// ErrReplicaChanged: the deployment or its record changed since it was read
// (an admin started or stopped it); nothing was written.
var ErrReplicaChanged = errors.New("replica changed concurrently")

// MoveReplica saves r, whose state was from, and switches the deployment's
// desired state with it in one transaction. It writes nothing if an admin
// changed the desired state in the meantime. The same transaction ends the
// deployment's pending decision and records the new one, if any.
func (s *Store) MoveReplica(ctx context.Context, r *AutoscaleReplica, from string, end DecisionEnd, d *AutoscaleDecision) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// The deployment row first, like DeleteDeployment (which cascades here).
		tag, err := tx.Exec(ctx, `UPDATE deployments SET desired_state=$2, status = CASE WHEN desired_state <> $2 THEN 'pending' ELSE status END
			WHERE id=$1 AND desired_state=$3`, r.DeploymentID, DesiredFor(r.State), DesiredFor(from))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrReplicaChanged
		}
		if err := saveReplica(ctx, tx, r, from); err != nil {
			return err
		}
		return saveDecision(ctx, tx, r, end, d)
	})
}

// FollowManual records that an admin started or stopped the deployment: r
// already carries the new state, the deployment is left as it is.
func (s *Store) FollowManual(ctx context.Context, r *AutoscaleReplica, from string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := saveReplica(ctx, tx, r, from); err != nil {
			return err
		}
		return saveDecision(ctx, tx, r, DecisionEnd{OutcomeCancelled, CancelledManual, ""}, nil)
	})
}

func saveReplica(ctx context.Context, tx pgx.Tx, r *AutoscaleReplica, from string) error {
	tag, err := tx.Exec(ctx, `UPDATE autoscale_replicas SET state=$2, manual=$3, state_since=$4, failures=$5, retry_at=$6, note=$7
		WHERE deployment_id=$1 AND state=$8`, r.DeploymentID, r.State, r.Manual, r.StateSince, r.Failures, r.RetryAt, r.Note, from)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrReplicaChanged
	}
	return err
}

// ResumeReplicas hands the model's manually started or stopped deployments
// back to the controller and clears the wait after failed starts.
func (s *Store) ResumeReplicas(ctx context.Context, modelID string) error {
	_, err := s.DB.Exec(ctx, `UPDATE autoscale_replicas SET manual=false, failures=0, retry_at=NULL, note='' WHERE model_id=$1`, modelID)
	return err
}

// AutoscaleEvents returns the model's latest automatic actions, newest first.
func (s *Store) AutoscaleEvents(ctx context.Context, modelID string, limit int) ([]Audit, error) {
	out := []Audit{}
	err := s.eachAudit(ctx, auditSelect+`WHERE target_id=$1 AND action LIKE 'autoscale.%' ORDER BY id DESC LIMIT $2`,
		[]any{modelID, limit}, func(a Audit) error { out = append(out, a); return nil })
	return out, err
}
