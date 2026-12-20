// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Model files: the agent of a managed node scans its model cache
// (RST_FABRIC_HF_CACHE) and reports what it holds with the heartbeat
// (ModelCache), and runs download and delete tasks the gateway queues for it
// (ModelTaskSpec), each in its own container, reporting their progress
// (ModelTaskStatus). Agents announce support with NodeInfo.ModelFiles; older
// agents never send or receive any of this.

const (
	ModelSourceHF = "huggingface"
	ModelSourceMS = "modelscope"

	ModelTaskDownload = "download"
	ModelTaskDelete   = "delete"

	// Task states. queued: waiting for the agent (or for a free download
	// slot); downloading/deleting: its container runs; done, failed and
	// canceled are final.
	ModelTaskQueued      = "queued"
	ModelTaskDownloading = "downloading"
	ModelTaskDeleting    = "deleting"
	ModelTaskDone        = "done"
	ModelTaskFailed      = "failed"
	ModelTaskCanceled    = "canceled"

	// MaxCachedModels caps one node's cache report.
	MaxCachedModels = 500
)

// CachedModel is one model found in a node's cache.
type CachedModel struct {
	Source     string     `json:"source"`
	Model      string     `json:"model"`
	Bytes      int64      `json:"bytes"`    // size on disk
	Complete   bool       `json:"complete"` // false: a download is unfinished or was interrupted
	ModifiedAt *time.Time `json:"modified_at,omitempty"`
}

// ModelCache is the agent's last scan of its cache.
type ModelCache struct {
	Models    []CachedModel `json:"models"`
	ScannedAt time.Time     `json:"scanned_at"`
}

// ModelTaskSpec is a task as the gateway sends it to the agent.
type ModelTaskSpec struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	Source     string `json:"source"`
	Model      string `json:"model"`
	Revision   string `json:"revision,omitempty"`
	Image      string `json:"image,omitempty"`
	HFEndpoint string `json:"hf_endpoint,omitempty"`
	HFToken    string `json:"hf_token,omitempty"`
}

// ModelTaskStatus is the agent's report on a task.
type ModelTaskStatus struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Bytes   int64  `json:"bytes"`   // downloaded so far, measured in the cache
	Message string `json:"message"` // error tail when failed
}

// ModelFileTask is a task as the console sees it (never with the token).
type ModelFileTask struct {
	ID         string     `json:"id"`
	NodeID     string     `json:"node_id"`
	Action     string     `json:"action"`
	Source     string     `json:"source"`
	Model      string     `json:"model"`
	Revision   string     `json:"revision"`
	Image      string     `json:"image"`
	HFEndpoint string     `json:"hf_endpoint"`
	HFToken    string     `json:"-"`
	State      string     `json:"state"`
	Bytes      int64      `json:"bytes"`
	Message    string     `json:"message"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// Final reports whether the task has ended.
func (t *ModelFileTask) Final() bool { return ModelTaskFinal(t.State) }

func ModelTaskFinal(state string) bool {
	return state == ModelTaskDone || state == ModelTaskFailed || state == ModelTaskCanceled
}

var (
	// An org (optional on HuggingFace, for old canonical models such as gpt2)
	// and a name. Cache directories are derived from these, so nothing that
	// could leave the cache directory is accepted.
	reModelPart  = `[A-Za-z0-9][A-Za-z0-9_.-]{0,95}`
	reModelID    = regexp.MustCompile(`^(` + reModelPart + `/)?` + reModelPart + `$`)
	reMSModelID  = regexp.MustCompile(`^` + reModelPart + `/` + reModelPart + `$`)
	reRevision   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
	reHFEndpoint = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._~/-]*)?$`)
)

// ValidateModelRef checks a model id for a source; both the gateway and the
// agent call it before using the id for anything.
func ValidateModelRef(source, model string) string {
	switch source {
	case ModelSourceHF:
		// HuggingFace forbids "--" and ".." in ids; the cache encodes "/" as "--".
		if !reModelID.MatchString(model) || strings.Contains(model, "--") || strings.Contains(model, "..") || strings.HasSuffix(model, ".") {
			return "模型名格式不正确（如 Qwen/Qwen2.5-7B-Instruct）"
		}
	case ModelSourceMS:
		// The ModelScope cache writes "." as "___".
		if !reMSModelID.MatchString(model) || strings.Contains(model, "___") || strings.Contains(model, "..") || strings.HasSuffix(model, ".") {
			return "模型名格式不正确（如 Qwen/Qwen2.5-7B-Instruct）"
		}
		// These are directories of the cache layout itself: "models/Qwen" would
		// name the whole Qwen organisation in the newer layout (modelscope/models/Qwen).
		switch strings.ToLower(model[:strings.Index(model, "/")]) {
		case "models", "datasets", "hub":
			return "模型名格式不正确（如 Qwen/Qwen2.5-7B-Instruct）"
		}
	default:
		return "模型来源只能是 huggingface 或 modelscope"
	}
	return ""
}

// Validate checks a task; the agent calls it again, so a tampered server
// response cannot reach Docker or a path outside the cache.
func (t ModelTaskSpec) Validate() string {
	if t.Action != ModelTaskDownload && t.Action != ModelTaskDelete {
		return "不支持的任务类型"
	}
	if msg := ValidateModelRef(t.Source, t.Model); msg != "" {
		return msg
	}
	switch {
	case t.Revision != "" && (!reRevision.MatchString(t.Revision) || strings.Contains(t.Revision, "..")):
		return "版本格式不正确（分支、标签或提交号）"
	case t.Image != "" && !reImage.MatchString(t.Image):
		return "镜像名格式不正确"
	case t.HFEndpoint != "" && !reHFEndpoint.MatchString(t.HFEndpoint):
		return "HF_ENDPOINT 格式不正确"
	case len(t.HFToken) > 200 || strings.ContainsAny(t.HFToken, "\x00\r\n \t"):
		return "HF_TOKEN 格式不正确"
	}
	return ""
}

// ErrModelTaskActive: the node already has an unfinished task for the model.
var ErrModelTaskActive = errors.New("model task already active")

// ErrModelTaskFinal: the task has ended and cannot be canceled.
var ErrModelTaskFinal = errors.New("model task finished")

const modelTaskCols = `id, node_id, action, source, model, revision, image, hf_endpoint, hf_token, state, bytes, message, created_by, created_at, updated_at, finished_at`

func scanModelTask(row pgx.Row) (*ModelFileTask, error) {
	var t ModelFileTask
	err := row.Scan(&t.ID, &t.NodeID, &t.Action, &t.Source, &t.Model, &t.Revision, &t.Image, &t.HFEndpoint, &t.HFToken,
		&t.State, &t.Bytes, &t.Message, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt, &t.FinishedAt)
	return &t, notFound(err)
}

// CreateModelTask queues t (state queued). A node runs at most one
// unfinished task per model: ErrModelTaskActive otherwise.
func (s *Store) CreateModelTask(ctx context.Context, t *ModelFileTask) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Serializes task creation per node (the row lock also keeps the
		// node from being deleted meanwhile).
		if err := tx.QueryRow(ctx, `SELECT id FROM nodes WHERE id=$1 FOR UPDATE`, t.NodeID).Scan(&t.NodeID); err != nil {
			return notFound(err)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM model_file_tasks WHERE node_id=$1 AND source=$2 AND lower(model)=lower($3)
			AND state NOT IN ('done','failed','canceled')`, t.NodeID, t.Source, t.Model).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrModelTaskActive
		}
		// Old finished tasks are history nobody reads.
		if _, err := tx.Exec(ctx, `DELETE FROM model_file_tasks WHERE finished_at < now() - interval '30 days'`); err != nil {
			return err
		}
		t.State = ModelTaskQueued
		return tx.QueryRow(ctx, `INSERT INTO model_file_tasks (id, node_id, action, source, model, revision, image, hf_endpoint, hf_token, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING created_at, updated_at`,
			t.ID, t.NodeID, t.Action, t.Source, t.Model, t.Revision, t.Image, t.HFEndpoint, t.HFToken, t.CreatedBy).Scan(&t.CreatedAt, &t.UpdatedAt)
	})
}

func (s *Store) GetModelTask(ctx context.Context, id string) (*ModelFileTask, error) {
	return scanModelTask(s.DB.QueryRow(ctx, `SELECT `+modelTaskCols+` FROM model_file_tasks WHERE id=$1`, id))
}

func (s *Store) queryModelTasks(ctx context.Context, q string, args ...any) ([]*ModelFileTask, error) {
	rows, err := s.DB.Query(ctx, `SELECT `+modelTaskCols+` FROM model_file_tasks `+q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ModelFileTask{}
	for rows.Next() {
		t, err := scanModelTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListModelTasks returns a node's unfinished tasks and its latest finished
// ones, newest first.
func (s *Store) ListModelTasks(ctx context.Context, nodeID string) ([]*ModelFileTask, error) {
	return s.queryModelTasks(ctx, `WHERE node_id=$1 AND (finished_at IS NULL OR id IN (
		SELECT id FROM model_file_tasks WHERE node_id=$1 AND finished_at IS NOT NULL ORDER BY finished_at DESC LIMIT 20))
		ORDER BY created_at DESC`, nodeID)
}

// ActiveModelTasks returns the node's unfinished tasks for its agent, oldest
// first (the agent starts them in this order).
func (s *Store) ActiveModelTasks(ctx context.Context, nodeID string) ([]ModelTaskSpec, error) {
	list, err := s.queryModelTasks(ctx, `WHERE node_id=$1 AND finished_at IS NULL ORDER BY created_at, id`, nodeID)
	if err != nil {
		return nil, err
	}
	out := make([]ModelTaskSpec, len(list))
	for i, t := range list {
		out[i] = ModelTaskSpec{ID: t.ID, Action: t.Action, Source: t.Source, Model: t.Model, Revision: t.Revision,
			Image: t.Image, HFEndpoint: t.HFEndpoint, HFToken: t.HFToken}
	}
	return out, nil
}

// ReportModelTasks stores the agent's view, scoped to the reporting node.
// Finished tasks keep their result (a late report cannot revive a canceled
// task), and the token is dropped when a task ends.
func (s *Store) ReportModelTasks(ctx context.Context, nodeID string, sts []ModelTaskStatus) error {
	for _, st := range sts {
		switch st.State {
		case ModelTaskQueued, ModelTaskDownloading, ModelTaskDeleting, ModelTaskDone, ModelTaskFailed, ModelTaskCanceled:
		default:
			continue
		}
		if st.Bytes < 0 {
			st.Bytes = 0
		}
		if _, err := s.DB.Exec(ctx, `UPDATE model_file_tasks SET state=$3, bytes=$4, message=$5, updated_at=now(),
			finished_at = CASE WHEN $3 IN ('done','failed','canceled') THEN now() END,
			hf_token = CASE WHEN $3 IN ('done','failed','canceled') THEN '' ELSE hf_token END
			WHERE id=$1 AND node_id=$2 AND finished_at IS NULL`, st.ID, nodeID, st.State, st.Bytes, cleanText(st.Message, 4000)); err != nil {
			return err
		}
	}
	return nil
}

// CancelModelTask ends an unfinished task; the agent stops its container
// once the task is no longer in its list.
func (s *Store) CancelModelTask(ctx context.Context, id string) (*ModelFileTask, error) {
	t, err := scanModelTask(s.DB.QueryRow(ctx, `UPDATE model_file_tasks SET state='canceled', hf_token='', updated_at=now(), finished_at=now()
		WHERE id=$1 AND finished_at IS NULL RETURNING `+modelTaskCols, id))
	if errors.Is(err, ErrNotFound) {
		if _, err := s.GetModelTask(ctx, id); err != nil {
			return nil, err
		}
		return nil, ErrModelTaskFinal
	}
	return t, err
}

// SaveModelCache stores a node's cache report unless it is the one stored.
func (s *Store) SaveModelCache(ctx context.Context, nodeID string, c *ModelCache) error {
	if len(c.Models) > MaxCachedModels {
		c.Models = c.Models[:MaxCachedModels]
	}
	if c.Models == nil {
		c.Models = []CachedModel{}
	}
	raw, _ := json.Marshal(c.Models)
	_, err := s.DB.Exec(ctx, `INSERT INTO node_model_cache (node_id, models, scanned_at) VALUES ($1,$2,$3)
		ON CONFLICT (node_id) DO UPDATE SET models=EXCLUDED.models, scanned_at=EXCLUDED.scanned_at
		WHERE node_model_cache.scanned_at IS DISTINCT FROM EXCLUDED.scanned_at`, nodeID, raw, c.ScannedAt)
	return err
}

// GetModelCache returns a node's last cache report, nil if it sent none.
func (s *Store) GetModelCache(ctx context.Context, nodeID string) (*ModelCache, error) {
	var raw []byte
	c := &ModelCache{}
	err := s.DB.QueryRow(ctx, `SELECT models, scanned_at FROM node_model_cache WHERE node_id=$1`, nodeID).Scan(&raw, &c.ScannedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(raw, &c.Models)
	if c.Models == nil {
		c.Models = []CachedModel{}
	}
	return c, nil
}
