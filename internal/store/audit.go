// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type Audit struct {
	ID         int64           `json:"id"`
	CreatedAt  time.Time       `json:"created_at"`
	UserID     string          `json:"-"`
	Username   string          `json:"username"`
	Action     string          `json:"action"`
	TargetType string          `json:"target_type"`
	TargetID   string          `json:"target_id"`
	TargetName string          `json:"target_name,omitempty"` // current name of the target, "" when it is gone or has none
	Detail     json.RawMessage `json:"detail"`
	IP         string          `json:"ip"`
}

// InsertAudit stores a and sets its ID.
func (s *Store) InsertAudit(ctx context.Context, a *Audit) error {
	if len(a.Detail) == 0 {
		a.Detail = json.RawMessage(`{}`)
	}
	return s.DB.QueryRow(ctx, `INSERT INTO audit_logs (user_id, username, action, target_type, target_id, detail, ip)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, a.UserID, a.Username, a.Action, a.TargetType, a.TargetID, a.Detail, a.IP).Scan(&a.ID)
}

type AuditFilter struct {
	Page, PageSize   int
	Username, Action string
	From, To         *time.Time
}

func auditWhere(f AuditFilter) (string, []any) {
	var where []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.Username != "" {
		add("username = $%d", f.Username)
	}
	if f.Action != "" {
		add("action LIKE $%d", strings.TrimSuffix(f.Action, "*")+"%")
	}
	if f.From != nil {
		add("created_at >= $%d", *f.From)
	}
	if f.To != nil {
		add("created_at < $%d", *f.To)
	}
	if len(where) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(where, " AND "), args
}

// auditSelect reads the target's name from its own table: an ID alone says
// nothing to a reviewer.
const auditSelect = `SELECT id, created_at, username, action, target_type, target_id, COALESCE(CASE target_type
		WHEN 'user' THEN (SELECT username FROM users WHERE id = target_id)
		WHEN 'key' THEN (SELECT name FROM api_keys WHERE id = target_id)
		WHEN 'project' THEN (SELECT name FROM projects WHERE id = target_id)
		WHEN 'model' THEN (SELECT name FROM models WHERE id = target_id)
		WHEN 'node' THEN (SELECT name FROM nodes WHERE id = target_id)
		WHEN 'alert_channel' THEN (SELECT name FROM alert_channels WHERE id = target_id)
		WHEN 'token' THEN (SELECT name FROM api_tokens WHERE id = target_id)
		WHEN 'mcp_server' THEN (SELECT name FROM mcp_servers WHERE id = target_id)
	END, ''), detail, ip FROM audit_logs `

func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]Audit, int, error) {
	cond, args := auditWhere(f)
	var total int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM audit_logs `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	out := []Audit{}
	err := s.eachAudit(ctx, fmt.Sprintf(auditSelect+`%s ORDER BY id DESC LIMIT $%d OFFSET $%d`, cond, len(args)+1, len(args)+2),
		append(args, f.PageSize, (f.Page-1)*f.PageSize), func(a Audit) error { out = append(out, a); return nil })
	return out, total, err
}

// EachAudit streams up to limit matching entries, newest first (CSV export).
func (s *Store) EachAudit(ctx context.Context, f AuditFilter, limit int, fn func(Audit) error) error {
	cond, args := auditWhere(f)
	return s.eachAudit(ctx, fmt.Sprintf(auditSelect+`%s ORDER BY id DESC LIMIT $%d`, cond, len(args)+1), append(args, limit), fn)
}

func (s *Store) eachAudit(ctx context.Context, sql string, args []any, fn func(Audit) error) error {
	rows, err := s.DB.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a Audit
		if err := rows.Scan(&a.ID, &a.CreatedAt, &a.Username, &a.Action, &a.TargetType, &a.TargetID, &a.TargetName, &a.Detail, &a.IP); err != nil {
			return err
		}
		if err := fn(a); err != nil {
			return err
		}
	}
	return rows.Err()
}
