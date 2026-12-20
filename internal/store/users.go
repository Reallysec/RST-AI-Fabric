// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type User struct {
	ID           string  `json:"id"`
	Username     string  `json:"username"`
	PasswordHash string  `json:"-"`
	Role         string  `json:"role"`
	Disabled     bool    `json:"disabled"`
	MFASecret    string  `json:"-"`
	MFAEnabled   bool    `json:"mfa_enabled"`
	AuthSource   string  `json:"auth_source"`
	DisplayName  string  `json:"display_name"`
	SSOSubject   *string `json:"-"`
	// MFASetupRequired is computed by the API from the require_mfa_for_admins setting.
	MFASetupRequired bool `json:"mfa_setup_required"`
	// MustChangePassword is set for the bootstrap admin whose password was
	// generated (and logged); console writes are refused until it is changed.
	MustChangePassword bool       `json:"must_change_password"`
	LastLoginAt        *time.Time `json:"last_login_at"`
	CreatedAt          time.Time  `json:"created_at"`
}

const userCols = `id, username, password_hash, role, disabled, mfa_secret, mfa_enabled, auth_source, display_name, sso_subject, must_change_password, last_login_at, created_at`

func scanUser(row pgx.Row) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.Disabled, &u.MFASecret, &u.MFAEnabled, &u.AuthSource, &u.DisplayName, &u.SSOSubject, &u.MustChangePassword, &u.LastLoginAt, &u.CreatedAt)
	return &u, notFound(err)
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

// CountActiveAdmins counts enabled admins, optionally excluding one user.
func (s *Store) CountActiveAdmins(ctx context.Context, exceptID string) (int, error) {
	var n int
	err := s.DB.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='admin' AND NOT disabled AND id <> $1`, exceptID).Scan(&n)
	return n, err
}

func (s *Store) ListUsers(ctx context.Context) ([]*User, error) {
	rows, err := s.DB.Query(ctx, `SELECT `+userCols+` FROM users ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) GetUser(ctx context.Context, id string) (*User, error) {
	return scanUser(s.DB.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id=$1`, id))
}

func (s *Store) UserByUsername(ctx context.Context, username string) (*User, error) {
	return scanUser(s.DB.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE username=$1`, username))
}

func (s *Store) CreateUser(ctx context.Context, u *User) error {
	return s.DB.QueryRow(ctx,
		`INSERT INTO users (id, username, password_hash, role, must_change_password) VALUES ($1,$2,$3,$4,$5) RETURNING created_at`,
		u.ID, u.Username, u.PasswordHash, u.Role, u.MustChangePassword).Scan(&u.CreatedAt)
}

// UserChange is what an administrator changes on an account; nil keeps the
// stored value, so concurrent changes of other fields are never undone.
type UserChange struct {
	Role         *string
	Disabled     *bool
	PasswordHash *string
}

func (s *Store) UpdateUser(ctx context.Context, id string, c UserChange) error {
	tag, err := s.DB.Exec(ctx, `UPDATE users SET role=COALESCE($2, role), disabled=COALESCE($3, disabled),
		password_hash=COALESCE($4, password_hash) WHERE id=$1`, id, c.Role, c.Disabled, c.PasswordHash)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ChangeOwnPassword replaces oldHash with newHash. It fails with ErrNotFound
// when the account was disabled or got another password in the meantime.
func (s *Store) ChangeOwnPassword(ctx context.Context, id, oldHash, newHash string) error {
	tag, err := s.DB.Exec(ctx, `UPDATE users SET password_hash=$3, must_change_password=false
		WHERE id=$1 AND password_hash=$2 AND NOT disabled`, id, oldHash, newHash)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) DeleteUser(ctx context.Context, id string) error {
	tag, err := s.DB.Exec(ctx, `DELETE FROM users WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) TouchLogin(ctx context.Context, id string) error {
	_, err := s.DB.Exec(ctx, `UPDATE users SET last_login_at=now() WHERE id=$1`, id)
	return err
}

// ---------- sessions ----------

func (s *Store) CreateSession(ctx context.Context, tokenHash, userID string, expires time.Time) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1,$2,$3)`, tokenHash, userID, expires)
	return err
}

// SessionUser returns the user for a live session; disabled users have no session.
func (s *Store) SessionUser(ctx context.Context, tokenHash string) (*User, error) {
	return scanUser(s.DB.QueryRow(ctx, `SELECT u.id, u.username, u.password_hash, u.role, u.disabled, u.mfa_secret, u.mfa_enabled, u.auth_source, u.display_name, u.sso_subject, u.must_change_password, u.last_login_at, u.created_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash=$1 AND s.expires_at > now() AND NOT u.disabled`, tokenHash))
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.DB.Exec(ctx, `DELETE FROM sessions WHERE token_hash=$1 OR expires_at < now()`, tokenHash)
	return err
}

// DeleteUserSessions revokes a user's sessions except the one with keepHash.
func (s *Store) DeleteUserSessions(ctx context.Context, userID, keepHash string) error {
	_, err := s.DB.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1 AND token_hash <> $2`, userID, keepHash)
	return err
}

// ---------- SSO ----------

func (s *Store) UserBySSOSubject(ctx context.Context, subject string) (*User, error) {
	return scanUser(s.DB.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE sso_subject=$1`, subject))
}

// CreateSSOUser creates a password-less user linked to an external identity.
// source is "oidc" or "feishu".
func (s *Store) CreateSSOUser(ctx context.Context, u *User, source, subject string) error {
	u.AuthSource, u.SSOSubject = source, &subject
	return s.DB.QueryRow(ctx, `INSERT INTO users (id, username, password_hash, role, auth_source, display_name, sso_subject)
		VALUES ($1,$2,'!',$3,$4,$5,$6) RETURNING created_at`, u.ID, u.Username, u.Role, source, u.DisplayName, subject).Scan(&u.CreatedAt)
}

func (s *Store) SetDisplayName(ctx context.Context, userID, name string) error {
	_, err := s.DB.Exec(ctx, `UPDATE users SET display_name=$2 WHERE id=$1`, userID, name)
	return err
}

// LinkSSO links an existing user to an OIDC subject.
func (s *Store) LinkSSO(ctx context.Context, userID, subject string) error {
	_, err := s.DB.Exec(ctx, `UPDATE users SET sso_subject=$2 WHERE id=$1`, userID, subject)
	return err
}

func (s *Store) SetRole(ctx context.Context, userID, role string) error {
	_, err := s.DB.Exec(ctx, `UPDATE users SET role=$2 WHERE id=$1`, userID, role)
	return err
}

// FirstRun reports whether nobody has logged in yet (fresh install).
func (s *Store) FirstRun(ctx context.Context) bool {
	var used bool
	if err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE last_login_at IS NOT NULL)`).Scan(&used); err != nil {
		return false
	}
	return !used
}
