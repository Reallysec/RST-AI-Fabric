// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"errors"
)

// ActiveLock is the advisory lock the active gateway of an active/standby pair
// holds (ee/ha); migrations use 727274.
const ActiveLock = 727275

// ErrActivePair: a gateway on its own found an active/standby pair.
var ErrActivePair = errors.New("this database is in use by an active/standby gateway; set RST_FABRIC_HA=1 on this one too, or stop the other gateways first")

// CheckNoPair returns ErrActivePair when an active/standby gateway holds the
// database. A gateway on its own calls it before touching anything.
func (s *Store) CheckNoPair(ctx context.Context) error {
	var held bool
	err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks l JOIN pg_database d ON d.oid=l.database
		WHERE d.datname=current_database() AND locktype='advisory' AND granted AND classid=0 AND objid=$1 AND objsubid=1)`,
		uint32(ActiveLock)).Scan(&held)
	if err != nil {
		return err
	}
	if held {
		return ErrActivePair
	}
	return nil
}
