// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"io/fs"
	"path"
	"strings"

	"github.com/jackc/pgx/v5"
)

// NewestMigration is the last migration this build has.
func NewestMigration() string {
	names, _ := fs.Glob(migrationFS, "migrations/*.sql") // sorted
	return strings.TrimSuffix(path.Base(names[len(names)-1]), ".sql")
}

// UnknownMigrations lists migrations applied to the database that this build
// does not have, i.e. a newer version has used it. Empty for a new database.
func (s *Store) UnknownMigrations(ctx context.Context) ([]string, error) {
	var exists bool
	if err := s.DB.QueryRow(ctx, `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, err
	}
	applied, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var unknown []string
	for _, v := range applied {
		if _, err := fs.Stat(migrationFS, "migrations/"+v+".sql"); err != nil {
			unknown = append(unknown, v)
		}
	}
	return unknown, nil
}
