// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/reallysec/rst-ai-fabric/internal/bench"
)

// maxBenchmarks is how many benchmarks a model keeps.
const maxBenchmarks = 20

type Benchmark struct {
	ID         string        `json:"id"`
	ModelID    string        `json:"model_id"`
	Config     bench.Config  `json:"config"`
	Upstreams  int           `json:"upstreams"`
	Status     string        `json:"status"` // running | done | stopped | failed | interrupted
	Error      string        `json:"error"`
	Levels     []bench.Level `json:"levels"`
	Best       int           `json:"best"`      // concurrency mode
	BestRate   float64       `json:"best_rate"` // rate mode, requests per second
	StartedBy  string        `json:"started_by"`
	CreatedAt  time.Time     `json:"created_at"`
	FinishedAt *time.Time    `json:"finished_at"`
}

func (s *Store) CreateBenchmark(ctx context.Context, b *Benchmark) error {
	cfg, _ := json.Marshal(b.Config)
	if _, err := s.DB.Exec(ctx, `DELETE FROM benchmarks WHERE id IN
		(SELECT id FROM benchmarks WHERE model_id = $1 ORDER BY created_at DESC OFFSET $2)`, b.ModelID, maxBenchmarks-1); err != nil {
		return err
	}
	return s.DB.QueryRow(ctx, `INSERT INTO benchmarks (id, model_id, config, upstreams, started_by) VALUES ($1, $2, $3, $4, $5)
		RETURNING status, created_at`, b.ID, b.ModelID, cfg, b.Upstreams, b.StartedBy).Scan(&b.Status, &b.CreatedAt)
}

// SaveBenchmark stores b's progress or result.
func (s *Store) SaveBenchmark(ctx context.Context, b *Benchmark) error {
	levels, _ := json.Marshal(b.Levels)
	_, err := s.DB.Exec(ctx, `UPDATE benchmarks SET status=$2, error=$3, levels=$4, best=$5, best_rate=$6,
		finished_at = CASE WHEN $2 = 'running' THEN NULL ELSE now() END WHERE id=$1`,
		b.ID, b.Status, cleanText(b.Error, 1000), levels, b.Best, b.BestRate)
	return err
}

// BenchmarkDataset is an uploaded ShareGPT file, reduced to its prompts.
type BenchmarkDataset struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Prompts   int       `json:"prompts"`
	CreatedAt time.Time `json:"created_at"`
}

// CreateBenchmarkDataset stores a dataset. Datasets older than a day that no
// benchmark uses are deleted first: they were uploaded but never run.
func (s *Store) CreateBenchmarkDataset(ctx context.Context, d *BenchmarkDataset, prompts []string, by string) error {
	if _, err := s.DB.Exec(ctx, `DELETE FROM benchmark_datasets d WHERE created_at < now() - interval '1 day'
		AND NOT EXISTS (SELECT 1 FROM benchmarks b WHERE b.config->>'dataset_id' = d.id)`); err != nil {
		return err
	}
	p, _ := json.Marshal(prompts)
	d.Prompts = len(prompts)
	return s.DB.QueryRow(ctx, `INSERT INTO benchmark_datasets (id, name, prompts, created_by) VALUES ($1, $2, $3, $4)
		RETURNING created_at`, d.ID, cleanText(d.Name, 200), p, by).Scan(&d.CreatedAt)
}

// BenchmarkDatasetPrompts returns a dataset's name and prompts, ErrNotFound if
// there is none.
func (s *Store) BenchmarkDatasetPrompts(ctx context.Context, id string) (string, []string, error) {
	var name string
	var raw []byte
	err := s.DB.QueryRow(ctx, `SELECT name, prompts FROM benchmark_datasets WHERE id=$1`, id).Scan(&name, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	if err != nil {
		return "", nil, err
	}
	var prompts []string
	return name, prompts, json.Unmarshal(raw, &prompts)
}

// InterruptBenchmarks closes the benchmarks that a previous process left running.
func (s *Store) InterruptBenchmarks(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, `UPDATE benchmarks SET status='interrupted', finished_at=now() WHERE status='running'`)
	return err
}

// ListBenchmarks returns a model's benchmarks, newest first.
func (s *Store) ListBenchmarks(ctx context.Context, modelID string) ([]*Benchmark, error) {
	rows, err := s.DB.Query(ctx, `SELECT id, model_id, config, upstreams, status, error, levels, best, best_rate, started_by, created_at, finished_at
		FROM benchmarks WHERE model_id=$1 ORDER BY created_at DESC`, modelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Benchmark{}
	for rows.Next() {
		var b Benchmark
		var cfg, levels []byte
		if err := rows.Scan(&b.ID, &b.ModelID, &cfg, &b.Upstreams, &b.Status, &b.Error, &levels, &b.Best, &b.BestRate, &b.StartedBy, &b.CreatedAt, &b.FinishedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(cfg, &b.Config); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(levels, &b.Levels); err != nil {
			return nil, err
		}
		out = append(out, &b)
	}
	return out, rows.Err()
}
