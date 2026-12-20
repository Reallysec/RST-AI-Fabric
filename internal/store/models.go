// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Upstream struct {
	ID            string `json:"id"`
	URL           string `json:"url"`
	UpstreamModel string `json:"upstream_model"`
	APIKey        string `json:"api_key"`
	Weight        int    `json:"weight"`
	Enabled       bool   `json:"enabled"`
	Provider      string `json:"provider"` // openai | azure | anthropic | gemini | bedrock
	// Runtime status, filled by the gateway for the console.
	Healthy  bool        `json:"healthy"`
	Inflight int         `json:"inflight"`
	Engine   *EngineInfo `json:"engine"` // live vLLM scheduler state, nil when unavailable
	// AutoState is set while autoscaling keeps the upstream out of rotation:
	// starting | draining | stopped (autoscale.go); "" = in rotation.
	AutoState string `json:"auto_state"`
}

type Model struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Upstreams          []Upstream `json:"upstreams"`
	Enabled            bool       `json:"enabled"`
	InputPrice         float64    `json:"input_price"`
	OutputPrice        float64    `json:"output_price"`
	MaxConcurrency     int        `json:"max_concurrency"`
	PriorityScheduling bool       `json:"priority_scheduling"`
	Aliases            []string   `json:"aliases"`
	// Routing (see gateway/routing.go): ordered backup models, the context
	// window in tokens (0 = unknown) and where over-long requests go.
	FallbackModels   []string `json:"fallback_models"`
	ContextWindow    int      `json:"context_window"`
	LongContextModel string   `json:"long_context_model"`
	// Reference (public cloud) price per million tokens, for value reports only.
	RefInputPrice  float64 `json:"ref_input_price"`
	RefOutputPrice float64 `json:"ref_output_price"`
	RefLabel       string  `json:"ref_label"` // e.g. the cloud model it stands in for
	// Request options applied by the gateway (see gateway/options.go).
	Thinking     string    `json:"thinking"`       // "" follows the request, "off" / "on" forces it
	MaxTokensCap int       `json:"max_tokens_cap"` // output tokens per request, 0 = no cap
	BlockImage   bool      `json:"block_image"`    // refuses requests with image or video parts
	BlockAudio   bool      `json:"block_audio"`    // refuses requests with audio parts
	RequestPrice float64   `json:"request_price"`  // CNY per generated image, audio call or video, on top of tokens (gateway/media.go)
	CreatedAt    time.Time `json:"created_at"`
	// Response cache (see gateway/respcache.go).
	CacheMode string `json:"cache_mode"` // "" = off, "exact", "reworded"
	CacheTTL  int    `json:"cache_ttl"`  // seconds
}

const modelCols = `id, name, enabled, input_price, output_price, max_concurrency, priority_scheduling, aliases, fallback_models, context_window, long_context_model, ref_input_price, ref_output_price, ref_label, thinking, max_tokens_cap, block_image, block_audio, request_price, created_at, cache_mode, cache_ttl`

func scanModel(row pgx.Row) (*Model, error) {
	var m Model
	err := row.Scan(&m.ID, &m.Name, &m.Enabled, &m.InputPrice, &m.OutputPrice, &m.MaxConcurrency, &m.PriorityScheduling, &m.Aliases, &m.FallbackModels, &m.ContextWindow, &m.LongContextModel, &m.RefInputPrice, &m.RefOutputPrice, &m.RefLabel, &m.Thinking, &m.MaxTokensCap, &m.BlockImage, &m.BlockAudio, &m.RequestPrice, &m.CreatedAt,
		&m.CacheMode, &m.CacheTTL)
	m.Upstreams = []Upstream{}
	if m.Aliases == nil {
		m.Aliases = []string{}
	}
	if m.FallbackModels == nil {
		m.FallbackModels = []string{}
	}
	return &m, notFound(err)
}

func (s *Store) loadUpstreams(ctx context.Context, models []*Model) error {
	if len(models) == 0 {
		return nil
	}
	byID := map[string]*Model{}
	ids := make([]string, len(models))
	for i, m := range models {
		byID[m.ID] = m
		ids[i] = m.ID
	}
	rows, err := s.DB.Query(ctx, `SELECT u.model_id, u.id, u.url, u.upstream_model, u.api_key, u.weight, u.enabled, u.provider,
		CASE WHEN r.state <> 'active' THEN r.state ELSE '' END
		FROM model_upstreams u LEFT JOIN autoscale_replicas r ON r.upstream_id = u.id AND r.model_id = u.model_id
		WHERE u.model_id = ANY($1) ORDER BY u.position, u.id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var mid string
		var u Upstream
		if err := rows.Scan(&mid, &u.ID, &u.URL, &u.UpstreamModel, &u.APIKey, &u.Weight, &u.Enabled, &u.Provider, &u.AutoState); err != nil {
			return err
		}
		byID[mid].Upstreams = append(byID[mid].Upstreams, u)
	}
	return rows.Err()
}

func (s *Store) ListModels(ctx context.Context) ([]*Model, error) {
	rows, err := s.DB.Query(ctx, `SELECT `+modelCols+` FROM models ORDER BY name`)
	if err != nil {
		return nil, err
	}
	out := []*Model{}
	for rows.Next() {
		m, err := scanModel(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.loadUpstreams(ctx, out)
}

func (s *Store) GetModel(ctx context.Context, id string) (*Model, error) {
	m, err := scanModel(s.DB.QueryRow(ctx, `SELECT `+modelCols+` FROM models WHERE id=$1`, id))
	if err != nil {
		return nil, err
	}
	return m, s.loadUpstreams(ctx, []*Model{m})
}

func replaceUpstreams(ctx context.Context, tx pgx.Tx, m *Model) error {
	if _, err := tx.Exec(ctx, `DELETE FROM model_upstreams WHERE model_id=$1`, m.ID); err != nil {
		return err
	}
	for i, u := range m.Upstreams {
		provider := u.Provider
		if provider == "" {
			provider = "openai"
		}
		if _, err := tx.Exec(ctx, `INSERT INTO model_upstreams (id, model_id, position, url, upstream_model, api_key, weight, enabled, provider)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, u.ID, m.ID, i, u.URL, u.UpstreamModel, u.APIKey, u.Weight, u.Enabled, provider); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CreateModel(ctx context.Context, m *Model) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO models (id, name, enabled, input_price, output_price, max_concurrency, priority_scheduling, aliases, fallback_models, context_window, long_context_model, ref_input_price, ref_output_price, ref_label,
				thinking, max_tokens_cap, block_image, block_audio, cache_mode, cache_ttl, request_price)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21) RETURNING created_at`,
			m.ID, m.Name, m.Enabled, m.InputPrice, m.OutputPrice, m.MaxConcurrency, m.PriorityScheduling, m.Aliases, nonNil(m.FallbackModels),
			m.ContextWindow, m.LongContextModel, m.RefInputPrice, m.RefOutputPrice, m.RefLabel,
			m.Thinking, m.MaxTokensCap, m.BlockImage, m.BlockAudio,
			m.CacheMode, m.CacheTTL, m.RequestPrice).Scan(&m.CreatedAt); err != nil {
			return err
		}
		return replaceUpstreams(ctx, tx, m)
	})
}

func (s *Store) UpdateModel(ctx context.Context, m *Model) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE models SET name=$2, enabled=$3, input_price=$4, output_price=$5,
			max_concurrency=$6, priority_scheduling=$7, aliases=$8, fallback_models=$9,
			context_window=$10, long_context_model=$11, ref_input_price=$12, ref_output_price=$13, ref_label=$14,
			thinking=$15, max_tokens_cap=$16, block_image=$17, block_audio=$18,
			cache_mode=$19, cache_ttl=$20, request_price=$21 WHERE id=$1`,
			m.ID, m.Name, m.Enabled, m.InputPrice, m.OutputPrice, m.MaxConcurrency, m.PriorityScheduling, m.Aliases, nonNil(m.FallbackModels),
			m.ContextWindow, m.LongContextModel, m.RefInputPrice, m.RefOutputPrice, m.RefLabel,
			m.Thinking, m.MaxTokensCap, m.BlockImage, m.BlockAudio,
			m.CacheMode, m.CacheTTL, m.RequestPrice)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return replaceUpstreams(ctx, tx, m)
	})
}

func (s *Store) DeleteModel(ctx context.Context, id string) error {
	tag, err := s.DB.Exec(ctx, `DELETE FROM models WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// nonNil keeps NOT NULL text[] columns from receiving NULL.
func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// EngineInfo is the live vLLM scheduler state reported to the console.
type EngineInfo struct {
	Running      int     `json:"running"`
	Waiting      int     `json:"waiting"`
	KVCacheUsage float64 `json:"kv_cache_usage"`
}
