// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// What log forwarding (ee/siem) reads and remembers.

// SIEMStream names a table that log forwarding reads by id.
type SIEMStream string

const (
	SIEMAudit SIEMStream = "audit_logs"
	SIEMCalls SIEMStream = "request_logs"
)

func (s SIEMStream) cursor() string {
	if s == SIEMCalls {
		return "call_cursor"
	}
	return "audit_cursor"
}

// SIEMStatus is the latest delivery result of log forwarding.
type SIEMStatus struct {
	LastSuccessAt *time.Time `json:"last_success_at"`
	LastError     string     `json:"last_error"`
	LastErrorAt   *time.Time `json:"last_error_at"`
}

func (s *Store) GetSIEMStatus(ctx context.Context) (*SIEMStatus, error) {
	var st SIEMStatus
	err := s.DB.QueryRow(ctx, `SELECT last_success_at, last_error, last_error_at FROM siem_state WHERE id=1`).
		Scan(&st.LastSuccessAt, &st.LastError, &st.LastErrorAt)
	return &st, notFound(err)
}

// StartSIEM sets a stream's cursor to the newest row, so forwarding starts
// with what happens next. Unless restart is set, a cursor that already exists
// is kept and forwarding continues where it stopped.
func (s *Store) StartSIEM(ctx context.Context, stream SIEMStream, restart bool) error {
	cond := ""
	if !restart {
		cond = " AND " + stream.cursor() + " IS NULL"
	}
	_, err := s.DB.Exec(ctx, fmt.Sprintf(`UPDATE siem_state SET %s = (SELECT COALESCE(max(id), 0) FROM %s) WHERE id=1%s`,
		stream.cursor(), stream, cond))
	return err
}

// SIEMCursor returns the id of the last row sent; ok is false when the stream
// was never started.
func (s *Store) SIEMCursor(ctx context.Context, stream SIEMStream) (id int64, ok bool, err error) {
	var v *int64
	if err := s.DB.QueryRow(ctx, `SELECT `+stream.cursor()+` FROM siem_state WHERE id=1`).Scan(&v); err != nil || v == nil {
		return 0, false, notFound(err)
	}
	return *v, true, nil
}

// SIEMSent moves the cursor forward (never back) and records the success.
func (s *Store) SIEMSent(ctx context.Context, stream SIEMStream, id int64) error {
	_, err := s.DB.Exec(ctx, fmt.Sprintf(`UPDATE siem_state SET %[1]s = GREATEST(%[1]s, $1), last_success_at = now() WHERE id=1`,
		stream.cursor()), id)
	return err
}

func (s *Store) SIEMFailed(ctx context.Context, msg string) error {
	_, err := s.DB.Exec(ctx, `UPDATE siem_state SET last_error = $1, last_error_at = now() WHERE id=1`, msg)
	return err
}

// SIEMNext returns the id of the limit-th row after the cursor (or the last
// one when there are fewer), 0 when nothing is waiting.
func (s *Store) SIEMNext(ctx context.Context, stream SIEMStream, after int64, limit int) (int64, error) {
	var id int64
	err := s.DB.QueryRow(ctx, fmt.Sprintf(`SELECT COALESCE(max(id), 0) FROM
		(SELECT id FROM %s WHERE id > $1 ORDER BY id LIMIT $2) n`, stream), after, limit).Scan(&id)
	return id, err
}

// SIEMWriters lists the open transactions that may still add rows to the
// stream's table. Ids are handed out before commit, so a row with a lower id
// can appear after a higher one was read. An inserting transaction holds
// ROW EXCLUSIVE on the table from before it takes its id until its rows are
// visible: once every transaction listed here has ended, no new row can
// appear below an id that was read before this call.
func (s *Store) SIEMWriters(ctx context.Context, stream SIEMStream) ([]string, error) {
	rows, err := s.DB.Query(ctx, `SELECT DISTINCT virtualtransaction FROM pg_locks
		WHERE locktype = 'relation' AND mode = 'RowExclusiveLock' AND granted AND relation = $1::text::regclass
		AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`, string(stream))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SIEMAudits returns audit rows with after < id <= upTo in id order. A detail
// longer than maxDetail bytes is not loaded: Detail is nil.
func (s *Store) SIEMAudits(ctx context.Context, after, upTo int64, limit, maxDetail int) ([]Audit, error) {
	rows, err := s.DB.Query(ctx, `SELECT id, created_at, user_id, username, action, target_type, target_id,
		CASE WHEN octet_length(detail::text) <= $4 THEN detail END, ip
		FROM audit_logs WHERE id > $1 AND id <= $2 ORDER BY id LIMIT $3`, after, upTo, limit, maxDetail)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Audit
	for rows.Next() {
		var a Audit
		var detail []byte
		if err := rows.Scan(&a.ID, &a.CreatedAt, &a.UserID, &a.Username, &a.Action, &a.TargetType, &a.TargetID, &detail, &a.IP); err != nil {
			return nil, err
		}
		a.Detail = json.RawMessage(detail)
		out = append(out, a)
	}
	return out, rows.Err()
}

// SIEMCallLogs returns call logs with after < id <= upTo in id order.
func (s *Store) SIEMCallLogs(ctx context.Context, after, upTo int64, limit int) ([]RequestLog, error) {
	rows, err := s.DB.Query(ctx, logSelect+`WHERE l.id > $1 AND l.id <= $2 ORDER BY l.id LIMIT $3`, after, upTo, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RequestLog
	for rows.Next() {
		l, err := scanLog(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
