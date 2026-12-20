// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrBatchStorageFull = errors.New("project batch storage is full")
	ErrBatchFileInUse   = errors.New("file is the input of a running batch")
	ErrTooManyBatches   = errors.New("too many active batches")
	ErrBatchRetried     = errors.New("batch was already run again")
)

// BatchFile is an uploaded batch input or a batch's output or error file.
type BatchFile struct {
	ID, ProjectID, KeyID, Purpose, Filename, Status string
	Bytes                                           int64
	Lines                                           int
	CreatedAt, ExpiresAt                            time.Time
}

// BatchLine is one line of a file, line break included. Result lines also
// carry what they used.
type BatchLine struct {
	No                             int
	Content                        []byte
	PromptTokens, CompletionTokens int
	Cost                           float64
}

// BatchError is a validation error of a batch's input file.
type BatchError struct {
	Code    string  `json:"code"`
	Message string  `json:"message"`
	Param   *string `json:"param"`
	Line    *int    `json:"line"`
}

type Batch struct {
	ID               string            `json:"id"`
	ProjectID        string            `json:"project_id"`
	ProjectName      string            `json:"project_name"`
	KeyID            string            `json:"key_id"`
	KeyName          string            `json:"key_name"`
	KeyCreatedBy     string            `json:"-"`
	ClientIP         string            `json:"-"`
	Endpoint         string            `json:"endpoint"`
	CompletionWindow string            `json:"-"`
	Status           string            `json:"status"`
	InputFileID      string            `json:"input_file_id"`
	InputFilename    string            `json:"input_filename"` // "" once the file is deleted
	OutputFileID     *string           `json:"-"`              // reserved at start, published by EndBatch
	ErrorFileID      *string           `json:"-"`
	OutputTTL        int               `json:"-"` // seconds the result files are kept
	Errors           []BatchError      `json:"errors"`
	Metadata         map[string]string `json:"-"`
	Total            int               `json:"total"`
	Completed        int               `json:"completed"`
	Failed           int               `json:"failed"`
	PromptTokens     int64             `json:"prompt_tokens"`
	CompletionTokens int64             `json:"completion_tokens"`
	Cost             float64           `json:"cost"`
	Columns          []string          `json:"-"`        // of a file converted from a spreadsheet
	RetryOf          *string           `json:"retry_of"` // the batch whose failed lines this one runs again
	CreatedAt        time.Time         `json:"created_at"`
	ExpiresAt        time.Time         `json:"expires_at"`
	InProgressAt     *time.Time        `json:"in_progress_at"`
	FinalizingAt     *time.Time        `json:"-"`
	CompletedAt      *time.Time        `json:"completed_at"`
	FailedAt         *time.Time        `json:"failed_at"`
	ExpiredAt        *time.Time        `json:"expired_at"`
	CancellingAt     *time.Time        `json:"-"`
	CancelledAt      *time.Time        `json:"cancelled_at"`
}

// BatchStatuses are all batch states, in OpenAI's naming.
var BatchStatuses = []string{"validating", "failed", "in_progress", "finalizing", "completed", "expired", "cancelling", "cancelled"}

// Ended reports whether the batch reached a final state.
func (b *Batch) Ended() bool {
	return slices.Contains([]string{"failed", "completed", "expired", "cancelled"}, b.Status)
}

const (
	batchActive = `('validating', 'in_progress', 'finalizing', 'cancelling')`
	batchInsert = 500 // result lines per transaction
)

// lockBatchProject serializes a project's limit checks until the transaction ends.
func lockBatchProject(ctx context.Context, tx pgx.Tx, projectID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(727275, hashtext($1))`, projectID)
	return err
}

// ---------- files ----------

const (
	batchFileCols    = `f.id, f.project_id, f.key_id, f.purpose, f.filename, f.status, f.bytes, f.lines, f.created_at, f.expires_at`
	batchFileSelect  = `SELECT ` + batchFileCols + ` FROM batch_files f`
	batchFileVisible = ` f.project_id=$1 AND f.status='processed' AND f.expires_at > now()`
)

func scanBatchFile(row pgx.Row) (*BatchFile, error) {
	var f BatchFile
	err := row.Scan(&f.ID, &f.ProjectID, &f.KeyID, &f.Purpose, &f.Filename, &f.Status, &f.Bytes, &f.Lines, &f.CreatedAt, &f.ExpiresAt)
	return &f, notFound(err)
}

// CreateBatchFile inserts an empty pending file; clients see it once
// PublishBatchFile ran.
func (s *Store) CreateBatchFile(ctx context.Context, f *BatchFile) error {
	f.Filename = cleanText(f.Filename, 255)
	_, err := s.DB.Exec(ctx, `INSERT INTO batch_files (id, project_id, key_id, purpose, filename, created_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, f.ID, f.ProjectID, f.KeyID, f.Purpose, f.Filename, f.CreatedAt, f.ExpiresAt)
	return err
}

// batchStorage is what the project's files take up together.
func batchStorage(ctx context.Context, tx pgx.Tx, projectID string) (used int64, err error) {
	err = tx.QueryRow(ctx, `SELECT COALESCE(sum(bytes), 0)::bigint FROM batch_files WHERE project_id=$1`, projectID).Scan(&used)
	return used, err
}

// AppendBatchLines adds lines to an upload. It fails with ErrBatchStorageFull
// when the project's files would together exceed maxBytes.
func (s *Store) AppendBatchLines(ctx context.Context, f *BatchFile, lines []BatchLine, maxBytes int64) error {
	var size int64
	rows := make([][]any, len(lines))
	for i, l := range lines {
		rows[i] = []any{f.ID, l.No, l.Content}
		size += int64(len(l.Content))
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := lockBatchProject(ctx, tx, f.ProjectID); err != nil {
			return err
		}
		used, err := batchStorage(ctx, tx, f.ProjectID)
		if err != nil {
			return err
		}
		if used+size > maxBytes {
			return ErrBatchStorageFull
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"batch_file_lines"}, []string{"file_id", "line_no", "content"}, pgx.CopyFromRows(rows)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE batch_files SET bytes = bytes + $2, lines = lines + $3 WHERE id=$1`, f.ID, size, len(lines))
		return err
	})
}

// PublishBatchFile completes an upload.
func (s *Store) PublishBatchFile(ctx context.Context, id string, expiresAt time.Time) (*BatchFile, error) {
	return scanBatchFile(s.DB.QueryRow(ctx, `UPDATE batch_files f SET status='processed', expires_at=$2 WHERE f.id=$1 RETURNING `+batchFileCols, id, expiresAt))
}

// GetBatchFile returns a finished, unexpired file of the project.
func (s *Store) GetBatchFile(ctx context.Context, projectID, id string) (*BatchFile, error) {
	return scanBatchFile(s.DB.QueryRow(ctx, batchFileSelect+` WHERE`+batchFileVisible+` AND f.id=$2`, projectID, id))
}

// ListBatchFiles returns up to limit files following the file with id after
// ("" = from the start), newest first unless asc, and whether more exist.
func (s *Store) ListBatchFiles(ctx context.Context, projectID, purpose, after string, limit int, asc bool) ([]*BatchFile, bool, error) {
	q, args := batchFileSelect+` WHERE`+batchFileVisible, []any{projectID, limit + 1}
	if purpose != "" {
		args = append(args, purpose)
		q += fmt.Sprintf(` AND f.purpose=$%d`, len(args))
	}
	dir, cmp := "DESC", "<"
	if asc {
		dir, cmp = "ASC", ">"
	}
	if after != "" {
		args = append(args, after)
		q += fmt.Sprintf(` AND (f.created_at, f.id) %s (SELECT created_at, id FROM batch_files WHERE id=$%d)`, cmp, len(args))
	}
	rows, err := s.DB.Query(ctx, q+` ORDER BY f.created_at `+dir+`, f.id `+dir+` LIMIT $2`, args...)
	if err != nil {
		return nil, false, err
	}
	return pageOf(rows, limit, scanBatchFile)
}

// pageOf scans up to limit+1 rows into a page of limit and whether more exist.
func pageOf[T any](rows pgx.Rows, limit int, scan func(pgx.Row) (*T, error)) ([]*T, bool, error) {
	defer rows.Close()
	out := []*T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, v)
	}
	if len(out) > limit {
		return out[:limit], true, rows.Err()
	}
	return out, false, rows.Err()
}

// DeleteBatchFile deletes a file of the project with its content. The input
// of a batch that has not ended cannot be deleted (ErrBatchFileInUse).
func (s *Store) DeleteBatchFile(ctx context.Context, projectID, id string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// The row lock orders this against CreateBatch, which shares it.
		if _, err := scanBatchFile(tx.QueryRow(ctx, batchFileSelect+` WHERE`+batchFileVisible+` AND f.id=$2 FOR UPDATE`, projectID, id)); err != nil {
			return err
		}
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM batches WHERE input_file_id=$1 AND status IN `+batchActive+`)`, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return ErrBatchFileInUse
		}
		_, err := tx.Exec(ctx, `DELETE FROM batch_files WHERE id=$1`, id)
		return err
	})
}

// DropBatchFile deletes a file in any state (failed uploads, cleanup).
func (s *Store) DropBatchFile(ctx context.Context, id string) error {
	_, err := s.DB.Exec(ctx, `DELETE FROM batch_files WHERE id=$1`, id)
	return err
}

// BatchFilePage returns the lines after line number after, stopping once
// maxBytes are collected (at least one line; none at the end of the file).
func (s *Store) BatchFilePage(ctx context.Context, fileID string, after, maxBytes int) ([]BatchLine, error) {
	// octet_length reads the stored size without loading the content.
	rows, err := s.DB.Query(ctx, `SELECT line_no, content FROM batch_file_lines WHERE file_id=$1 AND line_no > $2 AND line_no <= (
		SELECT max(line_no) FROM (
			SELECT line_no, sum(n) OVER (ORDER BY line_no) - n AS before FROM (
				SELECT line_no, octet_length(content) AS n FROM batch_file_lines WHERE file_id=$1 AND line_no > $2 ORDER BY line_no LIMIT 2000) x) y
		WHERE before < $3) ORDER BY line_no`, fileID, after, maxBytes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BatchLine
	for rows.Next() {
		var l BatchLine
		if err := rows.Scan(&l.No, &l.Content); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) GetBatchLine(ctx context.Context, fileID string, no int) ([]byte, error) {
	var b []byte
	err := s.DB.QueryRow(ctx, `SELECT content FROM batch_file_lines WHERE file_id=$1 AND line_no=$2`, fileID, no).Scan(&b)
	return b, notFound(err)
}

// ---------- batches ----------

const batchSelect = `SELECT b.id, b.project_id, COALESCE(p.name, ''), b.key_id, COALESCE(k.name, ''), COALESCE(k.created_by, ''), b.client_ip,
	b.endpoint, b.completion_window, b.status, b.input_file_id, COALESCE(f.filename, ''), b.output_file_id, b.error_file_id, b.output_ttl,
	b.errors, b.metadata, b.total, b.completed, b.failed, b.created_at, b.expires_at, b.in_progress_at, b.finalizing_at, b.completed_at,
	b.failed_at, b.expired_at, b.cancelling_at, b.cancelled_at, b.prompt_tokens, b.completion_tokens, b.cost, b.columns, b.retry_of
	FROM batches b LEFT JOIN projects p ON p.id = b.project_id LEFT JOIN api_keys k ON k.id = b.key_id
	LEFT JOIN batch_files f ON f.id = b.input_file_id`

func scanBatch(row pgx.Row) (*Batch, error) {
	var b Batch
	var errs, meta, columns []byte
	if err := row.Scan(&b.ID, &b.ProjectID, &b.ProjectName, &b.KeyID, &b.KeyName, &b.KeyCreatedBy, &b.ClientIP,
		&b.Endpoint, &b.CompletionWindow, &b.Status, &b.InputFileID, &b.InputFilename, &b.OutputFileID, &b.ErrorFileID, &b.OutputTTL,
		&errs, &meta, &b.Total, &b.Completed, &b.Failed, &b.CreatedAt, &b.ExpiresAt, &b.InProgressAt, &b.FinalizingAt, &b.CompletedAt,
		&b.FailedAt, &b.ExpiredAt, &b.CancellingAt, &b.CancelledAt, &b.PromptTokens, &b.CompletionTokens, &b.Cost, &columns, &b.RetryOf); err != nil {
		return nil, notFound(err)
	}
	if errs != nil {
		if err := json.Unmarshal(errs, &b.Errors); err != nil {
			return nil, err
		}
	}
	if meta != nil {
		if err := json.Unmarshal(meta, &b.Metadata); err != nil {
			return nil, err
		}
	}
	if columns != nil {
		if err := json.Unmarshal(columns, &b.Columns); err != nil {
			return nil, err
		}
	}
	return &b, nil
}

// CreateBatch queues a batch. It fails with ErrNotFound when the input file
// is gone, ErrTooManyBatches when the project already has maxActive batches
// that have not ended, and ErrBatchStorageFull when its files already take up
// maxBytes, so there is no room for results.
func (s *Store) CreateBatch(ctx context.Context, b *Batch, maxActive int, maxBytes int64) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		return createBatch(ctx, tx, b, maxActive, maxBytes)
	})
}

func createBatch(ctx context.Context, tx pgx.Tx, b *Batch, maxActive int, maxBytes int64) error {
	var meta, columns []byte
	if b.Metadata != nil {
		meta, _ = json.Marshal(b.Metadata)
	}
	if b.Columns != nil {
		columns, _ = json.Marshal(b.Columns)
	}
	if err := lockBatchProject(ctx, tx, b.ProjectID); err != nil {
		return err
	}
	if _, err := scanBatchFile(tx.QueryRow(ctx, batchFileSelect+` WHERE`+batchFileVisible+` AND f.id=$2 FOR SHARE`, b.ProjectID, b.InputFileID)); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM batches WHERE project_id=$1 AND status IN `+batchActive, b.ProjectID).Scan(&n); err != nil {
		return err
	}
	if n >= maxActive {
		return ErrTooManyBatches
	}
	used, err := batchStorage(ctx, tx, b.ProjectID)
	if err != nil {
		return err
	}
	if used >= maxBytes {
		return ErrBatchStorageFull
	}
	_, err = tx.Exec(ctx, `INSERT INTO batches (id, project_id, key_id, client_ip, endpoint, completion_window, status, input_file_id, output_ttl, metadata, created_at, expires_at, columns, retry_of)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		b.ID, b.ProjectID, b.KeyID, b.ClientIP, b.Endpoint, b.CompletionWindow, b.Status, b.InputFileID, b.OutputTTL, meta, b.CreatedAt, b.ExpiresAt, columns, b.RetryOf)
	return err
}

func (s *Store) GetBatch(ctx context.Context, id string) (*Batch, error) {
	return scanBatch(s.DB.QueryRow(ctx, batchSelect+` WHERE b.id=$1`, id))
}

// ListBatches is the cursor-paged list of one project, newest first.
func (s *Store) ListBatches(ctx context.Context, projectID, after string, limit int) ([]*Batch, bool, error) {
	q, args := batchSelect+` WHERE b.project_id=$1`, []any{projectID, limit + 1}
	if after != "" {
		args = append(args, after)
		q += ` AND (b.created_at, b.id) < (SELECT created_at, id FROM batches WHERE id=$3)`
	}
	rows, err := s.DB.Query(ctx, q+` ORDER BY b.created_at DESC, b.id DESC LIMIT $2`, args...)
	if err != nil {
		return nil, false, err
	}
	return pageOf(rows, limit, scanBatch)
}

type BatchFilter struct {
	ProjectID, Status string
	Scope             []string // nil = all projects
	Page, PageSize    int
}

// SearchBatches is the console's list across projects, newest first.
func (s *Store) SearchBatches(ctx context.Context, f BatchFilter) ([]*Batch, int64, error) {
	cond, args := ` WHERE true`, []any{}
	add := func(c string, v any) {
		args = append(args, v)
		cond += fmt.Sprintf(c, len(args))
	}
	if f.ProjectID != "" {
		add(` AND b.project_id=$%d`, f.ProjectID)
	}
	if f.Status != "" {
		add(` AND b.status=$%d`, f.Status)
	}
	if f.Scope != nil {
		add(` AND b.project_id = ANY($%d)`, f.Scope)
	}
	var total int64
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM batches b`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := s.DB.Query(ctx, batchSelect+cond+fmt.Sprintf(` ORDER BY b.created_at DESC, b.id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	out, _, err := pageOf(rows, f.PageSize, scanBatch)
	return out, total, err
}

// CancelBatch asks the worker to stop a batch and returns its new state; one
// that is already finishing or ended is returned unchanged.
func (s *Store) CancelBatch(ctx context.Context, id string, now time.Time) (*Batch, error) {
	if _, err := s.DB.Exec(ctx, `UPDATE batches SET status='cancelling', cancelling_at=$2 WHERE id=$1 AND status IN ('validating', 'in_progress')`, id, now); err != nil {
		return nil, err
	}
	return s.GetBatch(ctx, id)
}

// ---------- worker ----------

// ActiveBatches lists the batches that have not ended, oldest first. Batches
// of a deleted project are left out (SweepBatches removes them).
func (s *Store) ActiveBatches(ctx context.Context) ([]*Batch, error) {
	rows, err := s.DB.Query(ctx, batchSelect+` WHERE b.status IN `+batchActive+` AND p.id IS NOT NULL ORDER BY b.created_at, b.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Batch
	for rows.Next() {
		b, err := scanBatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// StartBatch moves a validated batch to in_progress and reserves its output
// and error files. ErrNotFound means it was cancelled in the meantime.
func (s *Store) StartBatch(ctx context.Context, b *Batch, outputID, errorID string, total int, now time.Time) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE batches SET status='in_progress', in_progress_at=$2, total=$3, output_file_id=$4, error_file_id=$5
			WHERE id=$1 AND status='validating'`, b.ID, now, total, outputID, errorID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		for id, kind := range map[string]string{outputID: "output", errorID: "error"} {
			if _, err := tx.Exec(ctx, `INSERT INTO batch_files (id, project_id, key_id, purpose, filename, created_at, expires_at)
				VALUES ($1,$2,$3,'batch_output',$4,$5,$6)`, id, b.ProjectID, b.KeyID, b.ID+"_"+kind+".jsonl", now, b.ExpiresAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// PendingBatchLines returns the input line numbers that have no result yet.
func (s *Store) PendingBatchLines(ctx context.Context, b *Batch) ([]int, error) {
	rows, err := s.DB.Query(ctx, `SELECT i.line_no FROM batch_file_lines i WHERE i.file_id=$1
		AND NOT EXISTS (SELECT 1 FROM batch_file_lines o WHERE o.file_id=$2 AND o.line_no=i.line_no)
		AND NOT EXISTS (SELECT 1 FROM batch_file_lines e WHERE e.file_id=$3 AND e.line_no=i.line_no)
		ORDER BY i.line_no`, b.InputFileID, b.OutputFileID, b.ErrorFileID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

// SaveBatchResults writes result lines to the output (ok) or error file and
// counts them, atomically. A line that already has a result is skipped, and
// so is everything once the batch has ended. With maxBytes > 0 it fails with
// ErrBatchStorageFull when the project's files would exceed that. Other
// batches of the project may save at the same moment, so the limit can be
// passed by the few results in flight.
func (s *Store) SaveBatchResults(ctx context.Context, b *Batch, ok bool, lines []BatchLine, maxBytes int64) error {
	file, other, count := b.ErrorFileID, b.OutputFileID, "failed"
	if ok {
		file, other, count = b.OutputFileID, b.ErrorFileID, "completed"
	}
	for part := range slices.Chunk(lines, batchInsert) {
		nos, contents := make([]int32, len(part)), make([][]byte, len(part))
		for i, l := range part {
			nos[i], contents[i] = int32(l.No), l.Content
		}
		err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			var id string
			err := tx.QueryRow(ctx, `SELECT id FROM batches WHERE id=$1 AND status IN `+batchActive+` FOR UPDATE`, b.ID).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			var n, size int64
			if err := tx.QueryRow(ctx, `WITH ins AS (
				INSERT INTO batch_file_lines (file_id, line_no, content)
				SELECT $1, u.no, u.content FROM unnest($3::int[], $4::bytea[]) AS u(no, content)
				WHERE NOT EXISTS (SELECT 1 FROM batch_file_lines o WHERE o.file_id=$2 AND o.line_no=u.no)
				ON CONFLICT DO NOTHING RETURNING octet_length(content) AS n)
				SELECT count(*), COALESCE(sum(n), 0)::bigint FROM ins`, file, other, nos, contents).Scan(&n, &size); err != nil {
				return err
			}
			if maxBytes > 0 && size > 0 {
				used, err := batchStorage(ctx, tx, b.ProjectID)
				if err != nil {
					return err
				}
				if used+size > maxBytes {
					return ErrBatchStorageFull
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE batch_files SET bytes = bytes + $2, lines = lines + $3 WHERE id=$1`, file, size, n); err != nil {
				return err
			}
			var prompt, completion int64
			var cost float64
			if n == int64(len(part)) { // a line that already had a result was counted then
				for _, l := range part {
					prompt, completion, cost = prompt+int64(l.PromptTokens), completion+int64(l.CompletionTokens), cost+l.Cost
				}
			}
			_, err = tx.Exec(ctx, `UPDATE batches SET `+count+` = `+count+` + $2, prompt_tokens = prompt_tokens + $3,
				completion_tokens = completion_tokens + $4, cost = cost + $5 WHERE id=$1`, b.ID, n, prompt, completion, cost)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// FinalizeBatch marks a batch whose lines all have a result; false when it
// was cancelled in the meantime.
func (s *Store) FinalizeBatch(ctx context.Context, id string, now time.Time) (bool, error) {
	tag, err := s.DB.Exec(ctx, `UPDATE batches SET status='finalizing', finalizing_at=$2 WHERE id=$1 AND status='in_progress'`, id, now)
	return tag.RowsAffected() > 0, err
}

// batchEndColumn is the timestamp set when a batch reaches a final state.
var batchEndColumn = map[string]string{"failed": "failed_at", "completed": "completed_at", "expired": "expired_at", "cancelled": "cancelled_at"}

// EndBatch moves a batch to a final state and publishes its result files; an
// empty one is dropped instead. errs are the validation errors of a failed
// batch. ErrNotFound means a cancel arrived first (or the batch has ended).
func (s *Store) EndBatch(ctx context.Context, b *Batch, status string, errs []BatchError, now time.Time) error {
	col := batchEndColumn[status]
	if col == "" {
		return fmt.Errorf("bad final batch status %q", status)
	}
	from := batchActive
	if status != "cancelled" {
		from = `('validating', 'in_progress', 'finalizing')`
	}
	var errJSON []byte
	if len(errs) > 0 {
		errJSON, _ = json.Marshal(errs)
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var output, errFile *string
		if err := tx.QueryRow(ctx, `UPDATE batches SET status=$2, `+col+`=$3, errors=$4 WHERE id=$1 AND status IN `+from+`
			RETURNING output_file_id, error_file_id`, b.ID, status, now, errJSON).Scan(&output, &errFile); err != nil {
			return notFound(err)
		}
		for _, f := range []struct {
			col string
			id  *string
		}{{"output_file_id", output}, {"error_file_id", errFile}} {
			if f.id == nil {
				continue
			}
			tag, err := tx.Exec(ctx, `UPDATE batch_files SET status='processed', created_at=$2, expires_at=$3 WHERE id=$1 AND lines > 0`,
				*f.id, now, now.Add(time.Duration(b.OutputTTL)*time.Second))
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				continue
			}
			if _, err := tx.Exec(ctx, `DELETE FROM batch_files WHERE id=$1`, *f.id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE batches SET `+f.col+`=NULL WHERE id=$1`, b.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// SweepBatches deletes, with their content, expired files, uploads started
// before staleUpload that never finished, and everything of deleted projects.
// The input of a running batch is kept until the batch ends.
func (s *Store) SweepBatches(ctx context.Context, now, staleUpload time.Time) (int, error) {
	if _, err := s.DB.Exec(ctx, `DELETE FROM batches b WHERE NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = b.project_id)`); err != nil {
		return 0, err
	}
	rows, err := s.DB.Query(ctx, `SELECT f.id FROM batch_files f WHERE
		(f.status='processed' AND f.expires_at <= $1
			AND NOT EXISTS (SELECT 1 FROM batches b WHERE b.input_file_id = f.id AND b.status IN `+batchActive+`))
		OR (f.status='pending' AND f.purpose='batch' AND f.created_at < $2)
		OR NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = f.project_id)`, now, staleUpload)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	for i, id := range ids { // one at a time keeps each statement short
		if err := s.DropBatchFile(ctx, id); err != nil {
			return i, err
		}
	}
	return len(ids), nil
}
