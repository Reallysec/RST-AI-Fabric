// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// GetSetting unmarshals the setting into dst; it leaves dst untouched when unset.
func (s *Store) GetSetting(ctx context.Context, key string, dst any) error {
	var raw []byte
	err := s.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, key).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func (s *Store) PutSetting(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, now())
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, key, raw)
	return err
}

// ---------- MFA ----------

func (s *Store) SetMFA(ctx context.Context, userID, secret string, enabled bool) error {
	tag, err := s.DB.Exec(ctx, `UPDATE users SET mfa_secret=$2, mfa_enabled=$3 WHERE id=$1`, userID, secret, enabled)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ---------- alerts ----------

type AlertChannel struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Target    string    `json:"target"`
	Secret    string    `json:"secret"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

const channelCols = `id, name, type, target, secret, enabled, created_at`

func scanChannel(row pgx.Row) (*AlertChannel, error) {
	var c AlertChannel
	err := row.Scan(&c.ID, &c.Name, &c.Type, &c.Target, &c.Secret, &c.Enabled, &c.CreatedAt)
	return &c, notFound(err)
}

func (s *Store) ListChannels(ctx context.Context) ([]*AlertChannel, error) {
	rows, err := s.DB.Query(ctx, `SELECT `+channelCols+` FROM alert_channels ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AlertChannel{}
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetChannel(ctx context.Context, id string) (*AlertChannel, error) {
	return scanChannel(s.DB.QueryRow(ctx, `SELECT `+channelCols+` FROM alert_channels WHERE id=$1`, id))
}

func (s *Store) CreateChannel(ctx context.Context, c *AlertChannel) error {
	return s.DB.QueryRow(ctx, `INSERT INTO alert_channels (id, name, type, target, secret, enabled) VALUES ($1,$2,$3,$4,$5,$6) RETURNING created_at`,
		c.ID, c.Name, c.Type, c.Target, c.Secret, c.Enabled).Scan(&c.CreatedAt)
}

func (s *Store) UpdateChannel(ctx context.Context, c *AlertChannel) error {
	tag, err := s.DB.Exec(ctx, `UPDATE alert_channels SET name=$2, type=$3, target=$4, secret=$5, enabled=$6 WHERE id=$1`,
		c.ID, c.Name, c.Type, c.Target, c.Secret, c.Enabled)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) DeleteChannel(ctx context.Context, id string) error {
	tag, err := s.DB.Exec(ctx, `DELETE FROM alert_channels WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

type AlertEvent struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Kind      string    `json:"kind"`
	DedupeKey string    `json:"-"`
	Title     string    `json:"title"`
	Message   string    `json:"message"`
	Channels  []string  `json:"channels"`
	Error     *string   `json:"error"`
}

// ClaimAlert inserts the event unless its dedupe key already fired; it
// returns the new id, or 0 when it is a duplicate.
func (s *Store) ClaimAlert(ctx context.Context, e *AlertEvent) (int64, error) {
	var id int64
	err := s.DB.QueryRow(ctx, `INSERT INTO alert_events (kind, dedupe_key, title, message) VALUES ($1,$2,$3,$4)
		ON CONFLICT (dedupe_key) WHERE dedupe_key <> '' DO NOTHING RETURNING id`, e.Kind, e.DedupeKey, e.Title, e.Message).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func (s *Store) FinishAlert(ctx context.Context, id int64, channels []string, errMsg *string) error {
	_, err := s.DB.Exec(ctx, `UPDATE alert_events SET channels=$2, error=$3 WHERE id=$1`, id, channels, errMsg)
	return err
}

// ReleaseAlert frees an alert's dedupe key (the history row stays), so the
// next evaluation can claim and send it again.
func (s *Store) ReleaseAlert(ctx context.Context, id int64) error {
	_, err := s.DB.Exec(ctx, `UPDATE alert_events SET dedupe_key='' WHERE id=$1`, id)
	return err
}

// LastAlert returns the newest event of these kinds that was delivered or had
// no channel to go to; nil when there is none.
func (s *Store) LastAlert(ctx context.Context, kinds ...string) (*AlertEvent, error) {
	var e AlertEvent
	err := s.DB.QueryRow(ctx, `SELECT id, created_at, kind FROM alert_events WHERE kind = ANY($1) AND dedupe_key <> ''
		ORDER BY id DESC LIMIT 1`, kinds).Scan(&e.ID, &e.CreatedAt, &e.Kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &e, err
}

func (s *Store) ListAlertEvents(ctx context.Context, page, size int) ([]AlertEvent, int, error) {
	var total int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM alert_events`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id, created_at, kind, title, message, channels, error FROM alert_events
		ORDER BY id DESC LIMIT $1 OFFSET $2`, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AlertEvent{}
	for rows.Next() {
		var e AlertEvent
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.Kind, &e.Title, &e.Message, &e.Channels, &e.Error); err != nil {
			return nil, 0, err
		}
		if e.Channels == nil {
			e.Channels = []string{}
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// BudgetUsage is one budgeted key or project with its current usage.
type BudgetUsage struct {
	Kind, ID, Name               string
	DailyBudget, MonthlyBudget   int64
	TokensToday, TokensThisMonth int64
}

// BudgetedUsage returns every key and project that has a budget set.
func (s *Store) BudgetedUsage(ctx context.Context, per Period) ([]BudgetUsage, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT 'project', p.id, p.name, p.daily_token_budget, p.monthly_token_budget,
			COALESCE(sum(u.prompt_tokens + u.completion_tokens) FILTER (WHERE u.day = $1::date), 0),
			COALESCE(sum(u.prompt_tokens + u.completion_tokens), 0)
		FROM projects p LEFT JOIN usage_daily u ON u.project_id = p.id AND u.day >= $2::date
		WHERE p.daily_token_budget > 0 OR p.monthly_token_budget > 0 GROUP BY p.id
		UNION ALL
		SELECT 'key', k.id, k.name, k.daily_token_limit, k.monthly_token_limit,
			COALESCE(sum(u.prompt_tokens + u.completion_tokens) FILTER (WHERE u.day = $1::date), 0),
			COALESCE(sum(u.prompt_tokens + u.completion_tokens), 0)
		FROM api_keys k LEFT JOIN usage_daily u ON u.key_id = k.id AND u.day >= $2::date
		WHERE k.status = 'active' AND (k.daily_token_limit > 0 OR k.monthly_token_limit > 0) GROUP BY k.id`,
		per.Today, per.MonthStart)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BudgetUsage
	for rows.Next() {
		var b BudgetUsage
		if err := rows.Scan(&b.Kind, &b.ID, &b.Name, &b.DailyBudget, &b.MonthlyBudget, &b.TokensToday, &b.TokensThisMonth); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
