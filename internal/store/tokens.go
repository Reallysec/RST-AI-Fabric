// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type APIToken struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	TokenHash   string     `json:"-"`
	Prefix      string     `json:"prefix"`
	Role        string     `json:"role"`
	CreatedBy   string     `json:"created_by"`
	CreatedByID string     `json:"-"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	ExpiresAt   *time.Time `json:"expires_at"`
	CreatedAt   time.Time  `json:"created_at"`
	// Active is set by ListTokens: unexpired and the creator is still an enabled admin.
	Active bool `json:"active"`
}

const tokenCols = `id, name, token_hash, prefix, role, created_by, last_used_at, expires_at, created_at`

// tokenColsT is tokenCols qualified with the "t" alias for joined queries.
const tokenColsT = `t.id, t.name, t.token_hash, t.prefix, t.role, t.created_by, t.last_used_at, t.expires_at, t.created_at`

func scanToken(row pgx.Row) (*APIToken, error) {
	var t APIToken
	err := row.Scan(&t.ID, &t.Name, &t.TokenHash, &t.Prefix, &t.Role, &t.CreatedBy, &t.LastUsedAt, &t.ExpiresAt, &t.CreatedAt)
	return &t, notFound(err)
}

func (s *Store) ListTokens(ctx context.Context) ([]*APIToken, error) {
	rows, err := s.DB.Query(ctx, `SELECT `+tokenColsT+`,
		(t.expires_at IS NULL OR t.expires_at > now()) AND COALESCE(NOT u.disabled AND u.role = 'admin', false)
		FROM api_tokens t LEFT JOIN users u ON u.id = t.created_by_id ORDER BY t.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*APIToken{}
	for rows.Next() {
		var t APIToken
		if err := rows.Scan(&t.ID, &t.Name, &t.TokenHash, &t.Prefix, &t.Role, &t.CreatedBy, &t.LastUsedAt, &t.ExpiresAt, &t.CreatedAt, &t.Active); err != nil {
			return nil, err
		}
		out = append(out, &t)
	}
	return out, rows.Err()
}

func (s *Store) CreateToken(ctx context.Context, t *APIToken) error {
	return s.DB.QueryRow(ctx, `INSERT INTO api_tokens (id, name, token_hash, prefix, role, created_by, created_by_id, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING created_at`, t.ID, t.Name, t.TokenHash, t.Prefix, t.Role, t.CreatedBy, t.CreatedByID, t.ExpiresAt).Scan(&t.CreatedAt)
}

func (s *Store) DeleteToken(ctx context.Context, id string) error {
	tag, err := s.DB.Exec(ctx, `DELETE FROM api_tokens WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// TokenByHash returns a live token and stamps last_used_at. A token is live
// while it is unexpired and its creator still exists, is enabled and is an
// admin; tokens whose creator is gone stop working instead of outliving them.
func (s *Store) TokenByHash(ctx context.Context, hash string) (*APIToken, error) {
	t, err := scanToken(s.DB.QueryRow(ctx, `UPDATE api_tokens t SET last_used_at=now()
		FROM users u
		WHERE t.token_hash=$1 AND (t.expires_at IS NULL OR t.expires_at > now())
		  AND u.id = t.created_by_id AND NOT u.disabled AND u.role = 'admin'
		RETURNING `+tokenColsT, hash))
	return t, err
}

// TokenOwner returns the user id behind a token, so a token created by
// another token is bound to the same human admin.
func (s *Store) TokenOwner(ctx context.Context, tokenID string) (string, error) {
	var id string
	err := s.DB.QueryRow(ctx, `SELECT created_by_id FROM api_tokens WHERE id=$1`, tokenID).Scan(&id)
	return id, notFound(err)
}

// ---------- conversation content ----------

type Content struct {
	Request   string `json:"request"`
	Response  string `json:"response"`
	Truncated bool   `json:"truncated"`
}

func (s *Store) LogContent(ctx context.Context, logID int64) (*Content, error) {
	var c Content
	err := s.DB.QueryRow(ctx, `SELECT c.request, c.response, c.truncated FROM request_logs l
		JOIN request_contents c ON c.request_id = l.request_id WHERE l.id=$1 AND l.request_id <> ''`, logID).
		Scan(&c.Request, &c.Response, &c.Truncated)
	return &c, notFound(err)
}
