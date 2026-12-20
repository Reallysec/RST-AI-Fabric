// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"time"
)

type Member struct {
	ProjectID string    `json:"project_id"`
	UserID    string    `json:"user_id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"` // owner | member
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) ListMembers(ctx context.Context, projectID string) ([]Member, error) {
	rows, err := s.DB.Query(ctx, `SELECT m.project_id, m.user_id, u.username, m.role, m.created_at
		FROM project_members m JOIN users u ON u.id = m.user_id WHERE m.project_id=$1 ORDER BY m.role DESC, u.username`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ProjectID, &m.UserID, &m.Username, &m.Role, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// PutMember adds a member or changes their role.
func (s *Store) PutMember(ctx context.Context, projectID, userID, role string) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO project_members (project_id, user_id, role) VALUES ($1,$2,$3)
		ON CONFLICT (project_id, user_id) DO UPDATE SET role=EXCLUDED.role`, projectID, userID, role)
	return err
}

func (s *Store) RemoveMember(ctx context.Context, projectID, userID string) error {
	tag, err := s.DB.Exec(ctx, `DELETE FROM project_members WHERE project_id=$1 AND user_id=$2`, projectID, userID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// MemberProjects maps project id -> role for a user.
func (s *Store) MemberProjects(ctx context.Context, userID string) (map[string]string, error) {
	rows, err := s.DB.Query(ctx, `SELECT project_id, role FROM project_members WHERE user_id=$1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, r string
		if err := rows.Scan(&p, &r); err != nil {
			return nil, err
		}
		out[p] = r
	}
	return out, rows.Err()
}
