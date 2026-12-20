// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type APIKey struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Group             string     `json:"group"`
	Note              string     `json:"note"`
	KeyHash           string     `json:"-"`
	Prefix            string     `json:"prefix"`
	CreatedBy         string     `json:"created_by"`
	ProjectID         string     `json:"project_id"`
	ProjectName       string     `json:"project_name"`
	Status            string     `json:"status"`
	Models            []string   `json:"models"`
	Priority          string     `json:"priority"`
	IPAllowlist       []string   `json:"ip_allowlist"`
	MaxTokensCap      int        `json:"max_tokens_cap"`
	RPMLimit          int        `json:"rpm_limit"`
	TPMLimit          int        `json:"tpm_limit"`
	MaxConcurrency    int        `json:"max_concurrency"`
	DailyTokenLimit   int64      `json:"daily_token_limit"`
	MonthlyTokenLimit int64      `json:"monthly_token_limit"`
	TokenQuota        int64      `json:"token_quota"`
	TokensUsed        int64      `json:"tokens_used"`
	TokensToday       int64      `json:"tokens_today"`
	TokensMonth       int64      `json:"tokens_month"`
	ExpiresAt         *time.Time `json:"expires_at"`
	LastUsedAt        *time.Time `json:"last_used_at"`
	CreatedAt         time.Time  `json:"created_at"`
	// Revealable: an encrypted copy of the secret is stored.
	Revealable bool `json:"revealable"`
	// SecretEnc is the encrypted secret, written on create only (read it
	// with KeySecretEnc; the key queries never load it).
	SecretEnc string `json:"-"`
}

// keySelect takes $1 = today, $2 = month start.
const keySelect = `SELECT k.id, k.name, k.group_name, k.note, k.key_hash, k.prefix, k.created_by, k.project_id, COALESCE(p.name, ''), k.status, k.models, k.priority, k.ip_allowlist, k.max_tokens_cap,
	k.rpm_limit, k.tpm_limit, k.max_concurrency, k.daily_token_limit, k.monthly_token_limit,
	k.token_quota, k.tokens_used,
	COALESCE((SELECT sum(prompt_tokens + completion_tokens) FROM usage_daily u WHERE u.key_id = k.id AND u.day = $1::date), 0),
	COALESCE((SELECT sum(prompt_tokens + completion_tokens) FROM usage_daily u WHERE u.key_id = k.id AND u.day >= $2::date), 0),
	k.expires_at, k.last_used_at, k.created_at, k.secret_enc IS NOT NULL
	FROM api_keys k LEFT JOIN projects p ON p.id = k.project_id`

func scanKey(row pgx.Row) (*APIKey, error) {
	var k APIKey
	err := row.Scan(&k.ID, &k.Name, &k.Group, &k.Note, &k.KeyHash, &k.Prefix, &k.CreatedBy, &k.ProjectID, &k.ProjectName, &k.Status, &k.Models, &k.Priority, &k.IPAllowlist, &k.MaxTokensCap,
		&k.RPMLimit, &k.TPMLimit, &k.MaxConcurrency, &k.DailyTokenLimit, &k.MonthlyTokenLimit,
		&k.TokenQuota, &k.TokensUsed, &k.TokensToday, &k.TokensMonth, &k.ExpiresAt, &k.LastUsedAt, &k.CreatedAt, &k.Revealable)
	if k.Models == nil {
		k.Models = []string{}
	}
	if k.IPAllowlist == nil {
		k.IPAllowlist = []string{}
	}
	return &k, notFound(err)
}

// ListKeys lists keys, optionally for one project; a non-nil scope restricts projects.
func (s *Store) ListKeys(ctx context.Context, projectID string, scope []string, per Period) ([]*APIKey, error) {
	q, args := keySelect+` WHERE true`, []any{per.Today, per.MonthStart}
	if projectID != "" {
		args = append(args, projectID)
		q += fmt.Sprintf(` AND k.project_id = $%d`, len(args))
	}
	if scope != nil {
		args = append(args, scope)
		q += fmt.Sprintf(` AND k.project_id = ANY($%d)`, len(args))
	}
	rows, err := s.DB.Query(ctx, q+` ORDER BY k.created_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*APIKey{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) GetKey(ctx context.Context, id string, per Period) (*APIKey, error) {
	return scanKey(s.DB.QueryRow(ctx, keySelect+` WHERE k.id = $3`, per.Today, per.MonthStart, id))
}

// KeyByHash is the gateway lookup (usage columns are not needed there).
func (s *Store) KeyByHash(ctx context.Context, hash string) (*APIKey, error) {
	per := PeriodAt(time.Now())
	return scanKey(s.DB.QueryRow(ctx, keySelect+` WHERE k.key_hash = $3`, per.Today, per.MonthStart, hash))
}

func (s *Store) CreateKey(ctx context.Context, k *APIKey) error {
	return s.DB.QueryRow(ctx, `INSERT INTO api_keys (id, name, key_hash, prefix, created_by, project_id, status, models, priority,
		rpm_limit, tpm_limit, max_concurrency, daily_token_limit, monthly_token_limit, token_quota, expires_at, ip_allowlist, max_tokens_cap, secret_enc, group_name, note)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,NULLIF($19, ''),$20,$21) RETURNING created_at`,
		k.ID, k.Name, k.KeyHash, k.Prefix, k.CreatedBy, k.ProjectID, k.Status, k.Models, k.Priority,
		k.RPMLimit, k.TPMLimit, k.MaxConcurrency, k.DailyTokenLimit, k.MonthlyTokenLimit, k.TokenQuota, k.ExpiresAt, k.IPAllowlist, k.MaxTokensCap, k.SecretEnc, k.Group, k.Note).Scan(&k.CreatedAt)
}

func (s *Store) UpdateKey(ctx context.Context, k *APIKey) error {
	tag, err := s.DB.Exec(ctx, `UPDATE api_keys SET name=$2, project_id=$3, status=$4, models=$5, priority=$6, rpm_limit=$7,
		tpm_limit=$8, max_concurrency=$9, daily_token_limit=$10, monthly_token_limit=$11, token_quota=$12, expires_at=$13, ip_allowlist=$14, max_tokens_cap=$15, group_name=$16, note=$17 WHERE id=$1`,
		k.ID, k.Name, k.ProjectID, k.Status, k.Models, k.Priority, k.RPMLimit,
		k.TPMLimit, k.MaxConcurrency, k.DailyTokenLimit, k.MonthlyTokenLimit, k.TokenQuota, k.ExpiresAt, k.IPAllowlist, k.MaxTokensCap, k.Group, k.Note)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) DeleteKey(ctx context.Context, id string) error {
	tag, err := s.DB.Exec(ctx, `DELETE FROM api_keys WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// SetKeySecret replaces a key's secret (hash, prefix and encrypted copy;
// enc "" stores none). Everything else about the key stays.
func (s *Store) SetKeySecret(ctx context.Context, id, hash, prefix, enc string) error {
	tag, err := s.DB.Exec(ctx, `UPDATE api_keys SET key_hash=$2, prefix=$3, secret_enc=NULLIF($4, '') WHERE id=$1`, id, hash, prefix, enc)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// KeySecretEnc returns the encrypted secret of a key ("" when none is stored).
func (s *Store) KeySecretEnc(ctx context.Context, id string) (string, error) {
	var enc *string
	if err := s.DB.QueryRow(ctx, `SELECT secret_enc FROM api_keys WHERE id=$1`, id).Scan(&enc); err != nil {
		return "", notFound(err)
	}
	if enc == nil {
		return "", nil
	}
	return *enc, nil
}

// ClearKeySecrets drops every stored encrypted secret (viewing turned off).
func (s *Store) ClearKeySecrets(ctx context.Context) (int64, error) {
	tag, err := s.DB.Exec(ctx, `UPDATE api_keys SET secret_enc = NULL WHERE secret_enc IS NOT NULL`)
	return tag.RowsAffected(), err
}

// SessionCreatedAt returns when a live session started (its sign-in time).
func (s *Store) SessionCreatedAt(ctx context.Context, tokenHash string) (time.Time, error) {
	var t time.Time
	err := s.DB.QueryRow(ctx, `SELECT created_at FROM sessions WHERE token_hash=$1 AND expires_at > now()`, tokenHash).Scan(&t)
	return t, notFound(err)
}
