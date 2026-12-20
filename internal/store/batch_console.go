// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// What the console adds to the Batch API: results joined with their
// questions, running failed lines again, and the end-of-batch alert.

// BatchResultLine is an input line with its result, if it has one.
type BatchResultLine struct {
	No                   int
	Input, Output, Error []byte
}

// BatchResultPage returns the input lines after line number after with their
// results, stopping once maxBytes are collected (at least one line; none at
// the end).
func (s *Store) BatchResultPage(ctx context.Context, b *Batch, after, maxBytes int) ([]BatchResultLine, error) {
	const joined = ` FROM batch_file_lines i
		LEFT JOIN batch_file_lines o ON o.file_id=$2 AND o.line_no=i.line_no
		LEFT JOIN batch_file_lines e ON e.file_id=$3 AND e.line_no=i.line_no
		WHERE i.file_id=$1 AND i.line_no > $4`
	rows, err := s.DB.Query(ctx, `WITH sizes AS (
			SELECT i.line_no, octet_length(i.content) + COALESCE(octet_length(o.content), 0) + COALESCE(octet_length(e.content), 0) AS n`+joined+`
			ORDER BY i.line_no LIMIT 2000),
		page AS (SELECT max(line_no) AS last FROM (
			SELECT line_no, sum(n) OVER (ORDER BY line_no) - n AS before FROM sizes) x WHERE before < $5)
		SELECT i.line_no, i.content, o.content, e.content`+joined+` AND i.line_no <= (SELECT last FROM page) ORDER BY i.line_no`,
		b.InputFileID, b.OutputFileID, b.ErrorFileID, after, maxBytes)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (l BatchResultLine, err error) {
		err = row.Scan(&l.No, &l.Input, &l.Output, &l.Error)
		return l, err
	})
}

// A batch counts as run again once the new batch got as far as running.
const batchRetriedBy = `SELECT id FROM batches WHERE retry_of=$1 AND (total > 0 OR status IN ` + batchActive + `) ORDER BY created_at DESC LIMIT 1`

// BatchRetriedBy returns the batch that runs the failed lines of id again, or "".
func (s *Store) BatchRetriedBy(ctx context.Context, id string) (string, error) {
	var by string
	err := s.DB.QueryRow(ctx, batchRetriedBy, id).Scan(&by)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return by, err
}

// RetryBatch queues b, whose input f is made of the lines of the ended batch
// orig that are in its error file, under their old line numbers. It fails like
// CreateBatch, with ErrNotFound also when one of orig's files is gone, and
// with ErrBatchRetried when that has been done before.
func (s *Store) RetryBatch(ctx context.Context, orig, b *Batch, f *BatchFile, maxActive int, maxBytes int64) error {
	if orig.ErrorFileID == nil {
		return ErrNotFound
	}
	f.Filename = cleanText(f.Filename, 255)
	b.InputFileID, b.RetryOf, b.Columns = f.ID, &orig.ID, orig.Columns
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := lockBatchProject(ctx, tx, b.ProjectID); err != nil {
			return err
		}
		var by string
		if err := tx.QueryRow(ctx, batchRetriedBy, orig.ID).Scan(&by); !errors.Is(err, pgx.ErrNoRows) {
			if err == nil {
				err = ErrBatchRetried
			}
			return err
		}
		for _, id := range []string{orig.InputFileID, *orig.ErrorFileID} {
			if _, err := scanBatchFile(tx.QueryRow(ctx, batchFileSelect+` WHERE`+batchFileVisible+` AND f.id=$2 FOR SHARE`, b.ProjectID, id)); err != nil {
				return err
			}
		}
		// Measured first: the copy must not pass the limit.
		if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(sum(octet_length(i.content)), 0)::bigint FROM batch_file_lines i
			JOIN batch_file_lines e ON e.file_id=$2 AND e.line_no=i.line_no WHERE i.file_id=$1`, orig.InputFileID, *orig.ErrorFileID).Scan(&f.Lines, &f.Bytes); err != nil {
			return err
		}
		used, err := batchStorage(ctx, tx, b.ProjectID)
		if err != nil {
			return err
		}
		if used+f.Bytes > maxBytes {
			return ErrBatchStorageFull
		}
		if _, err := tx.Exec(ctx, `INSERT INTO batch_files (id, project_id, key_id, purpose, filename, status, bytes, lines, created_at, expires_at)
			VALUES ($1,$2,$3,'batch',$4,'processed',$5,$6,$7,$8)`, f.ID, b.ProjectID, b.KeyID, f.Filename, f.Bytes, f.Lines, f.CreatedAt, f.ExpiresAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO batch_file_lines (file_id, line_no, content) SELECT $3, i.line_no, i.content FROM batch_file_lines i
			JOIN batch_file_lines e ON e.file_id=$2 AND e.line_no=i.line_no WHERE i.file_id=$1`, orig.InputFileID, *orig.ErrorFileID, f.ID); err != nil {
			return err
		}
		return createBatch(ctx, tx, b, maxActive, maxBytes)
	})
}

// BatchAlertKey is the dedupe key of a batch's end-of-batch alert.
func BatchAlertKey(id string) string { return "batch_ended:" + id }

// UnannouncedBatches lists up to limit batches that completed, failed or
// expired after since and have no alert yet, oldest first.
func (s *Store) UnannouncedBatches(ctx context.Context, since time.Time, limit int) ([]*Batch, error) {
	rows, err := s.DB.Query(ctx, batchSelect+` WHERE b.status IN ('completed', 'failed', 'expired')
		AND COALESCE(b.completed_at, b.failed_at, b.expired_at) > $1 AND p.id IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM alert_events a WHERE a.dedupe_key = $3 || b.id AND a.dedupe_key <> '')
		ORDER BY COALESCE(b.completed_at, b.failed_at, b.expired_at) LIMIT $2`, since, limit, BatchAlertKey(""))
	if err != nil {
		return nil, err
	}
	list, _, err := pageOf(rows, limit, scanBatch)
	return list, err
}
