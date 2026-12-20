// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// AutoscaleHistoryRetention is how long autoscaling decisions are kept.
const AutoscaleHistoryRetention = 90 * 24 * time.Hour

// Outcomes of a decision.
const (
	OutcomePending   = "pending"
	OutcomeDone      = "done"
	OutcomeFailed    = "failed"
	OutcomeCancelled = "cancelled"
)

// Why a decision was cancelled by something else than another decision.
const (
	CancelledManual  = "manual"  // an admin started or stopped the deployment
	CancelledRemoved = "removed" // no longer scaled: unregistered or deleted
)

// AutoscaleDecision is one entry of a model's scaling history.
type AutoscaleDecision struct {
	ID           int64  `json:"id"`
	DeploymentID string `json:"deployment_id"`
	Deployment   string `json:"deployment"`
	Node         string `json:"node"`
	Action       string `json:"action"` // start | stop | restore
	Reason       string `json:"reason"`
	// Value is what was measured and Limit what it was compared with; nil
	// where the reason is not a comparison.
	Value         *float64   `json:"value"`
	Limit         *float64   `json:"limit"`
	Outcome       string     `json:"outcome"`
	OutcomeReason string     `json:"outcome_reason"`
	Message       string     `json:"message"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at"`
}

// DecisionEnd is how the deployment's pending decision ended.
type DecisionEnd struct {
	Outcome, Reason, Message string
}

// saveDecision ends the deployment's pending decision and records the new
// one. A failure is recorded even when no decision was pending (the start was
// not automatic, or an earlier version made it): then d describes that start.
func saveDecision(ctx context.Context, tx pgx.Tx, r *AutoscaleReplica, end DecisionEnd, d *AutoscaleDecision) error {
	tag, err := tx.Exec(ctx, `UPDATE autoscale_history SET outcome=$2, outcome_reason=$3, message=$4, finished_at=$5
		WHERE deployment_id=$1 AND outcome='pending'`, r.DeploymentID, end.Outcome, end.Reason, end.Message, r.StateSince)
	if err != nil || d == nil || end.Outcome == OutcomeFailed && tag.RowsAffected() > 0 {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO autoscale_history (model_id, deployment_id, deployment, node, action, reason, value, limit_value,
		outcome, outcome_reason, message, created_at, finished_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		r.ModelID, r.DeploymentID, d.Deployment, d.Node, d.Action, d.Reason, d.Value, d.Limit, d.Outcome, d.OutcomeReason, d.Message, d.CreatedAt, d.FinishedAt)
	return err
}

// AutoscaleHistory returns a page of the model's decisions, newest first, and
// their total number.
func (s *Store) AutoscaleHistory(ctx context.Context, modelID string, page, size int) ([]AutoscaleDecision, int, error) {
	var total int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM autoscale_history WHERE model_id=$1`, modelID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id, deployment_id, deployment, node, action, reason, value, limit_value, outcome, outcome_reason, message,
		created_at, finished_at FROM autoscale_history WHERE model_id=$1 ORDER BY id DESC LIMIT $2 OFFSET $3`, modelID, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AutoscaleDecision{}
	for rows.Next() {
		var d AutoscaleDecision
		if err := rows.Scan(&d.ID, &d.DeploymentID, &d.Deployment, &d.Node, &d.Action, &d.Reason, &d.Value, &d.Limit, &d.Outcome,
			&d.OutcomeReason, &d.Message, &d.CreatedAt, &d.FinishedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, d)
	}
	return out, total, rows.Err()
}

// SlowestStart returns the longest of the model's last five successful
// starts, 0 if there was none.
func (s *Store) SlowestStart(ctx context.Context, modelID string) (time.Duration, error) {
	var sec float64
	err := s.DB.QueryRow(ctx, `SELECT COALESCE(max(EXTRACT(EPOCH FROM finished_at - created_at)), 0)::float8 FROM (
		SELECT created_at, finished_at FROM autoscale_history WHERE model_id=$1 AND action='start' AND outcome='done' ORDER BY id DESC LIMIT 5) t`,
		modelID).Scan(&sec)
	return time.Duration(sec * float64(time.Second)), err
}

// CleanAutoscaleHistory deletes decisions from before t and ends those whose
// deployment is no longer scaled.
func (s *Store) CleanAutoscaleHistory(ctx context.Context, t, now time.Time) error {
	if _, err := s.DB.Exec(ctx, `UPDATE autoscale_history h SET outcome='cancelled', outcome_reason='`+CancelledRemoved+`', finished_at=$1
		WHERE outcome='pending' AND NOT EXISTS (SELECT 1 FROM autoscale_replicas r WHERE r.deployment_id=h.deployment_id)`, now); err != nil {
		return err
	}
	_, err := s.DB.Exec(ctx, `DELETE FROM autoscale_history WHERE created_at < $1`, t)
	return err
}
