// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

const DefaultProjectID = "prj_default"

var (
	ErrProjectNotEmpty = errors.New("project still has keys")
	ErrDefaultProject  = errors.New("default project cannot be deleted")
)

type Project struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Description        string    `json:"description"`
	IsDefault          bool      `json:"is_default"`
	DailyTokenBudget   int64     `json:"daily_token_budget"`
	MonthlyTokenBudget int64     `json:"monthly_token_budget"`
	RecordContent      bool      `json:"record_content"`
	BillingMode        string    `json:"billing_mode"` // none | prepaid
	Balance            float64   `json:"balance"`      // CNY, prepaid only
	KeyCount           int64     `json:"key_count"`
	TokensToday        int64     `json:"tokens_today"`
	TokensMonth        int64     `json:"tokens_month"`
	CostMonth          float64   `json:"cost_month"`
	CreatedAt          time.Time `json:"created_at"`
}

// Period is the local-time day and month a budget applies to.
type Period struct {
	Today      string // local date, YYYY-MM-DD
	MonthStart string // first day of the local month, YYYY-MM-DD
}

func PeriodAt(t time.Time) Period {
	l := t.Local()
	return Period{Today: l.Format("2006-01-02"), MonthStart: l.Format("2006-01") + "-01"}
}

const projectSelect = `SELECT p.id, p.name, p.description, p.daily_token_budget, p.monthly_token_budget, p.record_content, p.billing_mode, p.balance::float8, p.created_at,
	(SELECT count(*) FROM api_keys k WHERE k.project_id = p.id),
	COALESCE((SELECT sum(prompt_tokens + completion_tokens) FROM usage_daily u WHERE u.project_id = p.id AND u.day = $1::date), 0),
	COALESCE((SELECT sum(prompt_tokens + completion_tokens) FROM usage_daily u WHERE u.project_id = p.id AND u.day >= $2::date), 0),
	COALESCE((SELECT sum(cost) FROM usage_daily u WHERE u.project_id = p.id AND u.day >= $2::date), 0)
	FROM projects p`

func scanProject(row pgx.Row) (*Project, error) {
	var p Project
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.DailyTokenBudget, &p.MonthlyTokenBudget, &p.RecordContent, &p.BillingMode, &p.Balance, &p.CreatedAt,
		&p.KeyCount, &p.TokensToday, &p.TokensMonth, &p.CostMonth)
	p.IsDefault = p.ID == DefaultProjectID
	return &p, notFound(err)
}

// ListProjects lists projects; a non-nil scope restricts to those ids.
func (s *Store) ListProjects(ctx context.Context, per Period, scope []string) ([]*Project, error) {
	q, args := projectSelect, []any{per.Today, per.MonthStart}
	if scope != nil {
		q += ` WHERE p.id = ANY($3)`
		args = append(args, scope)
	}
	rows, err := s.DB.Query(ctx, q+` ORDER BY p.id = 'prj_default' DESC, p.created_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetProject(ctx context.Context, id string, per Period) (*Project, error) {
	return scanProject(s.DB.QueryRow(ctx, projectSelect+` WHERE p.id = $3`, per.Today, per.MonthStart, id))
}

func (s *Store) CreateProject(ctx context.Context, p *Project) error {
	return s.DB.QueryRow(ctx, `INSERT INTO projects (id, name, description, daily_token_budget, monthly_token_budget, record_content, billing_mode)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING created_at`,
		p.ID, p.Name, p.Description, p.DailyTokenBudget, p.MonthlyTokenBudget, p.RecordContent, p.BillingMode).Scan(&p.CreatedAt)
}

func (s *Store) UpdateProject(ctx context.Context, p *Project) error {
	tag, err := s.DB.Exec(ctx, `UPDATE projects SET name=$2, description=$3, daily_token_budget=$4, monthly_token_budget=$5, record_content=$6, billing_mode=$7 WHERE id=$1`,
		p.ID, p.Name, p.Description, p.DailyTokenBudget, p.MonthlyTokenBudget, p.RecordContent, p.BillingMode)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) DeleteProject(ctx context.Context, id string) error {
	if id == DefaultProjectID {
		return ErrDefaultProject
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM api_keys WHERE project_id=$1`, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrProjectNotEmpty
		}
		tag, err := tx.Exec(ctx, `DELETE FROM projects WHERE id=$1`, id)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	})
}

// ProjectBudget is what the gateway needs to enforce a project budget.
type ProjectBudget struct {
	Daily, Monthly int64
	RecordContent  bool
	Prepaid        bool
}

func (s *Store) ProjectBudgets(ctx context.Context) (map[string]ProjectBudget, error) {
	rows, err := s.DB.Query(ctx, `SELECT id, daily_token_budget, monthly_token_budget, record_content, billing_mode = 'prepaid' FROM projects`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ProjectBudget{}
	for rows.Next() {
		var id string
		var b ProjectBudget
		if err := rows.Scan(&id, &b.Daily, &b.Monthly, &b.RecordContent, &b.Prepaid); err != nil {
			return nil, err
		}
		out[id] = b
	}
	return out, rows.Err()
}
