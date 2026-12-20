// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// MovedUsage is what MoveKeyUsage moved into the key's current project.
type MovedUsage struct {
	FromProjects []string `json:"from_projects"`
	DailyRows    int64    `json:"daily_rows"`
	Logs         int64    `json:"logs"`
	Tokens       int64    `json:"tokens"`
	Cost         float64  `json:"cost"`
}

// MoveKeyUsage reassigns the usage history a key made while it belonged to
// other projects (usage_daily and request_logs) to project to. Budgets,
// statements and reports of those projects then no longer include it; wallet
// transactions (money already charged) stay where they are. It is
// idempotent: after a partial failure, running it again moves the rest.
func (s *Store) MoveKeyUsage(ctx context.Context, keyID, to string) (MovedUsage, error) {
	var m MovedUsage
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(DISTINCT project_id ORDER BY project_id), '{}'), count(*),
			COALESCE(sum(prompt_tokens + completion_tokens), 0)::bigint, COALESCE(sum(cost), 0)::float8
			FROM usage_daily WHERE key_id=$1 AND project_id<>$2`, keyID, to).Scan(&m.FromProjects, &m.DailyRows, &m.Tokens, &m.Cost); err != nil {
			return err
		}
		if m.DailyRows == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO usage_daily (day, key_id, project_id, model, requests, errors, prompt_tokens, completion_tokens, cost)
			SELECT day, key_id, $2, model, sum(requests), sum(errors), sum(prompt_tokens), sum(completion_tokens), sum(cost)
			FROM usage_daily WHERE key_id=$1 AND project_id<>$2 GROUP BY day, key_id, model
			ON CONFLICT (day, key_id, project_id, model) DO UPDATE SET
			requests=usage_daily.requests+EXCLUDED.requests, errors=usage_daily.errors+EXCLUDED.errors,
			prompt_tokens=usage_daily.prompt_tokens+EXCLUDED.prompt_tokens,
			completion_tokens=usage_daily.completion_tokens+EXCLUDED.completion_tokens, cost=usage_daily.cost+EXCLUDED.cost`,
			keyID, to); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM usage_daily WHERE key_id=$1 AND project_id<>$2`, keyID, to)
		return err
	})
	if err != nil {
		return MovedUsage{}, err
	}
	// Request logs can be many: short batches instead of one statement that
	// could hit statement_timeout.
	for {
		tag, err := s.DB.Exec(ctx, `UPDATE request_logs SET project_id=$2 WHERE id IN
			(SELECT id FROM request_logs WHERE key_id=$1 AND project_id<>$2 LIMIT $3)`, keyID, to, deleteBatch)
		if err != nil {
			return m, err
		}
		m.Logs += tag.RowsAffected()
		if tag.RowsAffected() < int64(deleteBatch) {
			return m, nil
		}
	}
}
