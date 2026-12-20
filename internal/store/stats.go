// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"time"
)

// ---------- per-key / per-model detail stats ----------

type StatsTotals struct {
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	Rejected         int64   `json:"rejected"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	Cost             float64 `json:"cost"`
	AvgLatencyMS     float64 `json:"avg_latency_ms"`
	AvgTTFTMS        float64 `json:"avg_ttft_ms"`
}

type StatsPoint struct {
	Bucket   time.Time `json:"bucket"`
	Requests int64     `json:"requests"`
	Errors   int64     `json:"errors"`
	Tokens   int64     `json:"tokens"`
	Cost     float64   `json:"cost"`
	// Means over successful requests; nil when the bucket has none.
	AvgLatencyMS *float64 `json:"avg_latency_ms"`
	AvgTTFTMS    *float64 `json:"avg_ttft_ms"`
}

// StatsPeriod is the same aggregate over another window, for comparison.
type StatsPeriod struct {
	Totals StatsTotals  `json:"totals"`
	Series []StatsPoint `json:"series"`
}

type StatsModel struct {
	Model    string  `json:"model"`
	Requests int64   `json:"requests"`
	Tokens   int64   `json:"tokens"`
	Cost     float64 `json:"cost"`
}

type StatsKey struct {
	KeyID    string  `json:"key_id"`
	KeyName  string  `json:"key_name"`
	Requests int64   `json:"requests"`
	Tokens   int64   `json:"tokens"`
	Cost     float64 `json:"cost"`
}

type StatsUpstream struct {
	Upstream     string  `json:"upstream"`
	Requests     int64   `json:"requests"`
	Errors       int64   `json:"errors"`
	AvgLatencyMS float64 `json:"avg_latency_ms"`
}

// StatsWindow is the time window [Since, Until) and bucketing of a detail
// page: bucket is "hour" or "day", step the matching interval ("1 hour" or
// "1 day"). Prev is how many days back the period before it lies.
type StatsWindow struct {
	Since, Until time.Time
	Bucket, Step string
	Prev         int
}

// Previous is the window of the same length just before w. It ends at the
// same time of day as w, so an unfinished bucket is compared with one cut
// off at the same point.
func (w StatsWindow) Previous() StatsWindow {
	w.Since, w.Until = w.Since.AddDate(0, 0, -w.Prev), w.Until.AddDate(0, 0, -w.Prev)
	return w
}

// KeyStats is the detail-page aggregate for one API key.
type KeyStats struct {
	Totals    StatsTotals  `json:"totals"`
	Series    []StatsPoint `json:"series"`
	TopModels []StatsModel `json:"top_models"`
}

// ModelStats is the detail-page aggregate for one model.
type ModelStats struct {
	Totals    StatsTotals     `json:"totals"`
	Series    []StatsPoint    `json:"series"`
	Upstreams []StatsUpstream `json:"upstreams"`
	TopKeys   []StatsKey      `json:"top_keys"`
}

// Every detail query binds $1 = match value, $2 = since, $3 = scope (NULL for
// all projects), $4 = until. The match conditions are constants, never user input; they
// filter on indexed columns (key_id has (key_id, created_at); model queries
// ride the created_at index).
const (
	matchKey   = `l.key_id = $1`
	matchModel = `l.model = ANY($1::text[])`
	scopeCond  = `($3::text[] IS NULL OR l.project_id = ANY($3::text[]))`
)

func scopeArg(scope []string) any {
	if scope == nil {
		return nil
	}
	return scope
}

func (s *Store) statsTotals(ctx context.Context, match string, arg any, win StatsWindow, scope []string) (StatsTotals, error) {
	var t StatsTotals
	err := s.DB.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE l.status_code >= 400),
		count(*) FILTER (WHERE l.status_code BETWEEN 400 AND 499 AND l.upstream = ''),
		COALESCE(sum(l.prompt_tokens),0), COALESCE(sum(l.completion_tokens),0), COALESCE(sum(l.cost),0),
		COALESCE(avg(l.latency_ms) FILTER (WHERE l.status_code < 400),0),
		COALESCE(avg(l.ttft_ms) FILTER (WHERE l.status_code < 400),0)
		FROM request_logs l WHERE `+match+` AND l.created_at >= $2 AND l.created_at < $4 AND `+scopeCond, arg, win.Since, scopeArg(scope), win.Until).
		Scan(&t.Requests, &t.Errors, &t.Rejected, &t.PromptTokens, &t.CompletionTokens, &t.Cost, &t.AvgLatencyMS, &t.AvgTTFTMS)
	return t, err
}

func (s *Store) statsSeries(ctx context.Context, match string, arg any, win StatsWindow, scope []string) ([]StatsPoint, error) {
	rows, err := s.DB.Query(ctx, `SELECT g.t, count(l.id), count(l.id) FILTER (WHERE l.status_code >= 400),
		COALESCE(sum(l.prompt_tokens + l.completion_tokens),0), COALESCE(sum(l.cost),0),
		avg(l.latency_ms) FILTER (WHERE l.status_code < 400), avg(l.ttft_ms) FILTER (WHERE l.status_code < 400)
		FROM generate_series(date_trunc($5, $2::timestamptz),
			date_trunc($5, LEAST($4::timestamptz - interval '1 microsecond', now())), $6::interval) AS g(t)
		LEFT JOIN request_logs l ON `+match+` AND l.created_at >= g.t AND l.created_at < g.t + $6::interval
			AND l.created_at >= $2 AND l.created_at < $4 AND `+scopeCond+`
		GROUP BY g.t ORDER BY g.t`, arg, win.Since, scopeArg(scope), win.Until, win.Bucket, win.Step)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatsPoint{}
	for rows.Next() {
		var p StatsPoint
		if err := rows.Scan(&p.Bucket, &p.Requests, &p.Errors, &p.Tokens, &p.Cost, &p.AvgLatencyMS, &p.AvgTTFTMS); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) statsPeriod(ctx context.Context, match string, arg any, win StatsWindow, scope []string) (*StatsPeriod, error) {
	var p StatsPeriod
	var err error
	if p.Totals, err = s.statsTotals(ctx, match, arg, win, scope); err != nil {
		return nil, err
	}
	if p.Series, err = s.statsSeries(ctx, match, arg, win, scope); err != nil {
		return nil, err
	}
	return &p, nil
}

// GetKeyPeriod is the totals and series of GetKeyStats alone.
func (s *Store) GetKeyPeriod(ctx context.Context, keyID string, win StatsWindow, scope []string) (*StatsPeriod, error) {
	return s.statsPeriod(ctx, matchKey, keyID, win, scope)
}

// GetModelPeriod is the totals and series of GetModelStats alone.
func (s *Store) GetModelPeriod(ctx context.Context, names []string, win StatsWindow, scope []string) (*StatsPeriod, error) {
	return s.statsPeriod(ctx, matchModel, names, win, scope)
}

// GetKeyStats aggregates one key's request logs in the window.
func (s *Store) GetKeyStats(ctx context.Context, keyID string, win StatsWindow, scope []string) (*KeyStats, error) {
	ks := &KeyStats{TopModels: []StatsModel{}}
	var err error
	if ks.Totals, err = s.statsTotals(ctx, matchKey, keyID, win, scope); err != nil {
		return nil, err
	}
	if ks.Series, err = s.statsSeries(ctx, matchKey, keyID, win, scope); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT l.model, count(*), COALESCE(sum(l.prompt_tokens + l.completion_tokens),0), COALESCE(sum(l.cost),0)
		FROM request_logs l WHERE `+matchKey+` AND l.created_at >= $2 AND `+scopeCond+`
		GROUP BY l.model ORDER BY 3 DESC, 2 DESC LIMIT 10`, keyID, win.Since, scopeArg(scope))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m StatsModel
		if err := rows.Scan(&m.Model, &m.Requests, &m.Tokens, &m.Cost); err != nil {
			return nil, err
		}
		ks.TopModels = append(ks.TopModels, m)
	}
	return ks, rows.Err()
}

// GetModelStats aggregates the request logs whose model is one of names (a
// model's name and aliases). withUpstreams=false skips the per-upstream
// breakdown (tenants do not see infrastructure).
func (s *Store) GetModelStats(ctx context.Context, names []string, win StatsWindow, scope []string, withUpstreams bool) (*ModelStats, error) {
	ms := &ModelStats{Upstreams: []StatsUpstream{}, TopKeys: []StatsKey{}}
	var err error
	if ms.Totals, err = s.statsTotals(ctx, matchModel, names, win, scope); err != nil {
		return nil, err
	}
	if ms.Series, err = s.statsSeries(ctx, matchModel, names, win, scope); err != nil {
		return nil, err
	}
	if withUpstreams {
		rows, err := s.DB.Query(ctx, `SELECT l.upstream, count(*), count(*) FILTER (WHERE l.status_code >= 400),
			COALESCE(avg(l.latency_ms) FILTER (WHERE l.status_code < 400),0)
			FROM request_logs l WHERE `+matchModel+` AND l.created_at >= $2 AND `+scopeCond+` AND l.upstream <> ''
			GROUP BY l.upstream ORDER BY 2 DESC`, names, win.Since, scopeArg(scope))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var u StatsUpstream
			if err := rows.Scan(&u.Upstream, &u.Requests, &u.Errors, &u.AvgLatencyMS); err != nil {
				rows.Close()
				return nil, err
			}
			ms.Upstreams = append(ms.Upstreams, u)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	rows, err := s.DB.Query(ctx, `SELECT l.key_id, COALESCE(k.name, CASE WHEN l.key_id = 'playground' THEN '控制台体验' ELSE '' END),
		count(*), COALESCE(sum(l.prompt_tokens + l.completion_tokens),0), COALESCE(sum(l.cost),0)
		FROM request_logs l LEFT JOIN api_keys k ON k.id = l.key_id
		WHERE `+matchModel+` AND l.created_at >= $2 AND `+scopeCond+`
		GROUP BY l.key_id, k.name ORDER BY 4 DESC, 3 DESC LIMIT 10`, names, win.Since, scopeArg(scope))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k StatsKey
		if err := rows.Scan(&k.KeyID, &k.KeyName, &k.Requests, &k.Tokens, &k.Cost); err != nil {
			return nil, err
		}
		ms.TopKeys = append(ms.TopKeys, k)
	}
	return ms, rows.Err()
}

// LogNames is every request_logs.model value that belongs to m: the gateway
// records the served model's name, or the name the client asked for (an
// alias) when the request was rejected before routing.
func (m *Model) LogNames() []string {
	out := []string{m.Name}
	seen := map[string]bool{m.Name: true}
	for _, a := range m.Aliases {
		if a != "" && !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}

// UpstreamTraffic is request volume per (model, upstream host:port).
type UpstreamTraffic struct {
	Model        string  `json:"model"`
	Upstream     string  `json:"upstream"`
	Requests     int64   `json:"requests"`
	Errors       int64   `json:"errors"`
	Tokens       int64   `json:"tokens"`
	AvgLatencyMS float64 `json:"avg_latency_ms"`
}

// TrafficByUpstream aggregates request logs served by the given upstream
// hosts (host:port, as the gateway records them) since `since`.
func (s *Store) TrafficByUpstream(ctx context.Context, hosts []string, since time.Time) ([]UpstreamTraffic, error) {
	out := []UpstreamTraffic{}
	if len(hosts) == 0 {
		return out, nil
	}
	rows, err := s.DB.Query(ctx, `SELECT l.model, l.upstream, count(*), count(*) FILTER (WHERE l.status_code >= 400),
		COALESCE(sum(l.prompt_tokens + l.completion_tokens),0),
		COALESCE(avg(l.latency_ms) FILTER (WHERE l.status_code < 400),0)
		FROM request_logs l WHERE l.upstream = ANY($1::text[]) AND l.created_at >= $2
		GROUP BY l.model, l.upstream ORDER BY 3 DESC`, hosts, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t UpstreamTraffic
		if err := rows.Scan(&t.Model, &t.Upstream, &t.Requests, &t.Errors, &t.Tokens, &t.AvgLatencyMS); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
