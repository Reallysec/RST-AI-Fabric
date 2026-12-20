// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrNotPrepaid = errors.New("project is not in prepaid mode")

type WalletTx struct {
	ID           int64     `json:"id"`
	ProjectID    string    `json:"project_id"`
	Amount       float64   `json:"amount"`
	BalanceAfter float64   `json:"balance_after"`
	Note         string    `json:"note"`
	CreatedBy    string    `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
}

// Recharge credits (or, with a negative amount, debits) a prepaid project.
func (s *Store) Recharge(ctx context.Context, projectID string, amount float64, note, by string) (*WalletTx, error) {
	tx := &WalletTx{ProjectID: projectID, Amount: amount, Note: note, CreatedBy: by}
	err := pgx.BeginFunc(ctx, s.DB, func(t pgx.Tx) error {
		var mode string
		err := t.QueryRow(ctx, `UPDATE projects SET balance = balance + $2 WHERE id=$1 RETURNING billing_mode, balance::float8`,
			projectID, amount).Scan(&mode, &tx.BalanceAfter)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if mode != "prepaid" {
			return ErrNotPrepaid
		}
		return t.QueryRow(ctx, `INSERT INTO wallet_transactions (project_id, amount, balance_after, note, created_by)
			VALUES ($1,$2,$3,$4,$5) RETURNING id, created_at`, projectID, amount, tx.BalanceAfter, note, by).Scan(&tx.ID, &tx.CreatedAt)
	})
	return tx, err
}

func (s *Store) ListWalletTx(ctx context.Context, projectID string, page, size int) ([]WalletTx, int, error) {
	var total int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM wallet_transactions WHERE project_id=$1`, projectID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id, project_id, amount::float8, balance_after::float8, note, created_by, created_at
		FROM wallet_transactions WHERE project_id=$1 ORDER BY id DESC LIMIT $2 OFFSET $3`, projectID, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []WalletTx{}
	for rows.Next() {
		var t WalletTx
		if err := rows.Scan(&t.ID, &t.ProjectID, &t.Amount, &t.BalanceAfter, &t.Note, &t.CreatedBy, &t.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

// Balances returns the balance of every prepaid project.
func (s *Store) Balances(ctx context.Context) (map[string]float64, error) {
	rows, err := s.DB.Query(ctx, `SELECT id, balance::float8 FROM projects WHERE billing_mode='prepaid'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var id string
		var b float64
		if err := rows.Scan(&id, &b); err != nil {
			return nil, err
		}
		out[id] = b
	}
	return out, rows.Err()
}

// Statement is a monthly bill for one project.
type Statement struct {
	Project      *Project   `json:"project"`
	Month        string     `json:"month"`
	From, To     string     `json:"-"`
	ByModel      []UsageRow `json:"by_model"`
	ByDay        []UsageRow `json:"by_day"`
	ByKey        []UsageRow `json:"by_key"`
	Transactions []WalletTx `json:"transactions"`
	TotalCost    float64    `json:"total_cost"`
	Recharged    float64    `json:"recharged"`
}

func (s *Store) MonthTransactions(ctx context.Context, projectID, from, toExclusive string) ([]WalletTx, error) {
	rows, err := s.DB.Query(ctx, `SELECT id, project_id, amount::float8, balance_after::float8, note, created_by, created_at
		FROM wallet_transactions WHERE project_id=$1 AND created_at >= $2::date AND created_at < $3::date ORDER BY id`,
		projectID, from, toExclusive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WalletTx{}
	for rows.Next() {
		var t WalletTx
		if err := rows.Scan(&t.ID, &t.ProjectID, &t.Amount, &t.BalanceAfter, &t.Note, &t.CreatedBy, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) ProjectBalance(ctx context.Context, projectID string) (float64, error) {
	var b float64
	err := s.DB.QueryRow(ctx, `SELECT balance::float8 FROM projects WHERE id=$1`, projectID).Scan(&b)
	return b, notFound(err)
}
