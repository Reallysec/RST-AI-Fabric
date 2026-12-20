// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// RequestLog is one gateway request (proxied or rejected).
type RequestLog struct {
	ID               int64     `json:"id"`
	CreatedAt        time.Time `json:"created_at"`
	KeyID            string    `json:"key_id"`
	KeyName          string    `json:"key_name"`
	ProjectID        string    `json:"project_id"`
	ProjectName      string    `json:"project_name"`
	Model            string    `json:"model"`
	Upstream         string    `json:"upstream"`
	Stream           bool      `json:"stream"`
	StatusCode       int       `json:"status_code"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	Cost             float64   `json:"cost"`
	LatencyMS        int       `json:"latency_ms"`
	TTFTMS           *int      `json:"ttft_ms"`
	QueueMS          int       `json:"queue_ms"`
	Error            *string   `json:"error"`
	ClientIP         string    `json:"client_ip"`
	SafetyNote       *string   `json:"safety_note"`  // content-safety findings that did not stop the request, nil = none
	RouteNote        *string   `json:"route_note"`   // why the request was routed to another model, nil = not routed
	Cache            string    `json:"cache"`        // "hit" or "reworded-hit" when the response cache answered, "" otherwise
	CacheTokens      int       `json:"cache_tokens"` // tokens the hit saved (prompt + completion); not charged
	RequestID        string    `json:"-"`
	HasContent       bool      `json:"has_content"`
	Content          *Content  `json:"-"`
}

type dailyKey struct {
	day, keyID, projectID, model string
}

type dailyAgg struct {
	requests, errors, prompt, comp int64
	cost                           float64
}

// InsertLogs writes a batch of logs, rolls usage into usage_daily (local day)
// and api_keys.tokens_used, all in one transaction.
func (s *Store) InsertLogs(ctx context.Context, logs []RequestLog) error {
	if len(logs) == 0 {
		return nil
	}
	for i := range logs {
		cleanLog(&logs[i])
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		rows := make([][]any, len(logs))
		type keyAgg struct {
			tokens int64
			hit    bool // answered from the cache: used, though no tokens were charged
			last   time.Time
		}
		perKey := map[string]*keyAgg{}
		daily := map[dailyKey]*dailyAgg{}
		for i, l := range logs {
			rows[i] = []any{l.CreatedAt, l.KeyID, l.ProjectID, l.Model, l.Upstream, l.Stream, l.StatusCode, l.PromptTokens,
				l.CompletionTokens, l.Cost, l.LatencyMS, l.TTFTMS, l.QueueMS, l.Error, l.ClientIP, l.RequestID, l.RouteNote, l.Cache, l.CacheTokens, l.SafetyNote}
			tokens := int64(l.PromptTokens + l.CompletionTokens)
			ka := perKey[l.KeyID]
			if ka == nil {
				ka = &keyAgg{}
				perKey[l.KeyID] = ka
			}
			ka.tokens += tokens
			ka.hit = ka.hit || l.Cache != ""
			if l.CreatedAt.After(ka.last) {
				ka.last = l.CreatedAt
			}
			// The project is part of the key: a key moved to another project
			// keeps the usage it made before the move with the old project.
			dk := dailyKey{l.CreatedAt.Local().Format("2006-01-02"), l.KeyID, l.ProjectID, l.Model}
			da := daily[dk]
			if da == nil {
				da = &dailyAgg{}
				daily[dk] = da
			}
			da.requests++
			if l.StatusCode >= 400 {
				da.errors++
			}
			da.prompt += int64(l.PromptTokens)
			da.comp += int64(l.CompletionTokens)
			da.cost += l.Cost
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"request_logs"},
			[]string{"created_at", "key_id", "project_id", "model", "upstream", "stream", "status_code", "prompt_tokens",
				"completion_tokens", "cost", "latency_ms", "ttft_ms", "queue_ms", "error", "client_ip", "request_id", "route_note", "cache", "cache_tokens", "safety_note"},
			pgx.CopyFromRows(rows)); err != nil {
			return err
		}
		for _, l := range logs {
			if l.Content == nil || l.RequestID == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO request_contents (request_id, created_at, request, response, truncated) VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (request_id) DO NOTHING`, l.RequestID, l.CreatedAt, l.Content.Request, l.Content.Response, l.Content.Truncated); err != nil {
				return err
			}
		}
		for dk, a := range daily {
			if _, err := tx.Exec(ctx, `INSERT INTO usage_daily (day, key_id, project_id, model, requests, errors, prompt_tokens, completion_tokens, cost)
				VALUES ($1::date,$2,$3,$4,$5,$6,$7,$8,$9)
				ON CONFLICT (day, key_id, project_id, model) DO UPDATE SET
				requests=usage_daily.requests+EXCLUDED.requests, errors=usage_daily.errors+EXCLUDED.errors,
				prompt_tokens=usage_daily.prompt_tokens+EXCLUDED.prompt_tokens,
				completion_tokens=usage_daily.completion_tokens+EXCLUDED.completion_tokens, cost=usage_daily.cost+EXCLUDED.cost`,
				dk.day, dk.keyID, dk.projectID, dk.model, a.requests, a.errors, a.prompt, a.comp, a.cost); err != nil {
				return err
			}
		}
		// Prepaid projects pay for usage from their balance.
		spend := map[string]float64{}
		for _, l := range logs {
			if l.Cost > 0 && l.ProjectID != "" {
				spend[l.ProjectID] += l.Cost
			}
		}
		for pid, c := range spend {
			if _, err := tx.Exec(ctx, `UPDATE projects SET balance = balance - $2 WHERE id=$1 AND billing_mode='prepaid'`, pid, c); err != nil {
				return err
			}
		}
		for id, a := range perKey {
			if a.tokens == 0 && !a.hit {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE api_keys SET tokens_used = tokens_used + $2,
				last_used_at = GREATEST(COALESCE(last_used_at, $3), $3) WHERE id=$1`, id, a.tokens, a.last); err != nil {
				return err
			}
		}
		return nil
	})
}

// deleteBatch bounds one retention DELETE, so a large backlog goes in many
// short statements instead of one that hits statement_timeout and rolls back
// on every run.
var deleteBatch = 5000

// DeleteLogsBefore removes request logs older than t (usage_daily is kept)
// and returns how many request_logs rows it deleted, including those deleted
// before an error.
func (s *Store) DeleteLogsBefore(ctx context.Context, t time.Time) (int64, error) {
	if err := s.deleteMCPCallsBefore(ctx, t); err != nil { // mcp.go
		return 0, err
	}
	for {
		tag, err := s.DB.Exec(ctx, `DELETE FROM request_contents WHERE request_id IN
			(SELECT request_id FROM request_contents WHERE created_at < $1 LIMIT $2)`, t, deleteBatch)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() < int64(deleteBatch) {
			break
		}
	}
	var total int64
	for {
		tag, err := s.DB.Exec(ctx, `DELETE FROM request_logs WHERE id IN
			(SELECT id FROM request_logs WHERE created_at < $1 LIMIT $2)`, t, deleteBatch)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < int64(deleteBatch) {
			return total, nil
		}
	}
}

// TokenSums returns today's and this month's tokens for one key or project.
func (s *Store) TokenSums(ctx context.Context, column, id string, per Period) (today, month int64, err error) {
	if column != "key_id" && column != "project_id" {
		return 0, 0, fmt.Errorf("bad column %q", column)
	}
	err = s.DB.QueryRow(ctx, fmt.Sprintf(`SELECT
		COALESCE(sum(prompt_tokens + completion_tokens) FILTER (WHERE day = $2::date), 0),
		COALESCE(sum(prompt_tokens + completion_tokens), 0)
		FROM usage_daily WHERE %s = $1 AND day >= $3::date`, column), id, per.Today, per.MonthStart).Scan(&today, &month)
	return
}

type LogFilter struct {
	Page, PageSize          int
	KeyID, ProjectID, Model string
	Models                  []string // non-nil: model is one of these (e.g. a model's LogNames)
	Scope                   []string // non-nil: only these projects
	Status                  string   // "success" | "error" | ""
	From, To                *time.Time
}

// logWhere builds the WHERE clause shared by ListLogs and EachLog.
func logWhere(f LogFilter) (string, []any) {
	var where []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.KeyID != "" {
		add("l.key_id = $%d", f.KeyID)
	}
	if f.ProjectID != "" {
		add("l.project_id = $%d", f.ProjectID)
	}
	if f.Scope != nil {
		add("l.project_id = ANY($%d)", f.Scope)
	}
	if f.Model != "" {
		add("l.model = $%d", f.Model)
	}
	if f.Models != nil {
		add("l.model = ANY($%d)", f.Models)
	}
	switch f.Status {
	case "success":
		where = append(where, "l.status_code < 400")
	case "error":
		where = append(where, "l.status_code >= 400")
	}
	if f.From != nil {
		add("l.created_at >= $%d", *f.From)
	}
	if f.To != nil {
		add("l.created_at < $%d", *f.To)
	}
	if len(where) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(where, " AND "), args
}

const logSelect = `SELECT l.id, l.created_at, l.key_id, COALESCE(k.name, CASE WHEN l.key_id = 'playground' THEN '控制台体验' ELSE '' END), l.project_id, COALESCE(p.name, ''),
		l.model, l.upstream, l.stream, l.status_code, l.prompt_tokens, l.completion_tokens, l.cost, l.latency_ms, l.ttft_ms,
		l.queue_ms, l.error, l.client_ip, l.route_note, l.safety_note, l.cache, l.cache_tokens, l.request_id, (l.request_id <> '' AND EXISTS (SELECT 1 FROM request_contents c WHERE c.request_id = l.request_id))
		FROM request_logs l LEFT JOIN api_keys k ON k.id = l.key_id LEFT JOIN projects p ON p.id = l.project_id `

func scanLog(rows pgx.Rows) (RequestLog, error) {
	var l RequestLog
	err := rows.Scan(&l.ID, &l.CreatedAt, &l.KeyID, &l.KeyName, &l.ProjectID, &l.ProjectName, &l.Model, &l.Upstream,
		&l.Stream, &l.StatusCode, &l.PromptTokens, &l.CompletionTokens, &l.Cost, &l.LatencyMS, &l.TTFTMS,
		&l.QueueMS, &l.Error, &l.ClientIP, &l.RouteNote, &l.SafetyNote, &l.Cache, &l.CacheTokens, &l.RequestID, &l.HasContent)
	return l, err
}

func (s *Store) ListLogs(ctx context.Context, f LogFilter) ([]RequestLog, int, error) {
	cond, args := logWhere(f)
	var total int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM request_logs l `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := s.DB.Query(ctx, fmt.Sprintf(logSelect+`%s ORDER BY l.created_at DESC, l.id DESC LIMIT $%d OFFSET $%d`, cond, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []RequestLog{}
	for rows.Next() {
		l, err := scanLog(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, l)
	}
	return out, total, rows.Err()
}

// EachLog streams up to limit matching logs, newest first, to fn (for CSV
// export without holding the whole result in memory).
func (s *Store) EachLog(ctx context.Context, f LogFilter, limit int, fn func(RequestLog) error) error {
	cond, args := logWhere(f)
	args = append(args, limit)
	rows, err := s.DB.Query(ctx, fmt.Sprintf(logSelect+`%s ORDER BY l.created_at DESC, l.id DESC LIMIT $%d`, cond, len(args)), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		l, err := scanLog(rows)
		if err != nil {
			return err
		}
		if err := fn(l); err != nil {
			return err
		}
	}
	return rows.Err()
}

// LogSummary aggregates the logs matching a filter. Latency figures cover
// successful requests only (rejections return within milliseconds).
type LogSummary struct {
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	Rejected         int64   `json:"rejected"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	Cost             float64 `json:"cost"`
	AvgLatencyMS     float64 `json:"avg_latency_ms"`
	P50LatencyMS     float64 `json:"p50_latency_ms"`
	P95LatencyMS     float64 `json:"p95_latency_ms"`
	AvgTTFTMS        float64 `json:"avg_ttft_ms"`
	CacheHits        int64   `json:"cache_hits"`   // requests answered from the response cache
	CacheTokens      int64   `json:"cache_tokens"` // tokens those hits saved
}

// SummarizeLogs aggregates the logs matching f (paging is ignored).
func (s *Store) SummarizeLogs(ctx context.Context, f LogFilter) (*LogSummary, error) {
	cond, args := logWhere(f)
	var o LogSummary
	err := s.DB.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE l.status_code >= 400),
		count(*) FILTER (WHERE l.status_code BETWEEN 400 AND 499 AND l.upstream = ''),
		COALESCE(sum(l.prompt_tokens),0), COALESCE(sum(l.completion_tokens),0), COALESCE(sum(l.cost),0),
		COALESCE(avg(l.latency_ms) FILTER (WHERE l.status_code < 400),0),
		COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY l.latency_ms) FILTER (WHERE l.status_code < 400),0),
		COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY l.latency_ms) FILTER (WHERE l.status_code < 400),0),
		COALESCE(avg(l.ttft_ms) FILTER (WHERE l.status_code < 400 AND l.ttft_ms IS NOT NULL),0),
		count(*) FILTER (WHERE l.cache <> ''), COALESCE(sum(l.cache_tokens),0)
		FROM request_logs l `+cond, args...).
		Scan(&o.Requests, &o.Errors, &o.Rejected, &o.PromptTokens, &o.CompletionTokens, &o.Cost,
			&o.AvgLatencyMS, &o.P50LatencyMS, &o.P95LatencyMS, &o.AvgTTFTMS, &o.CacheHits, &o.CacheTokens)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// LogBucket counts the logs of one histogram bar by how they ended.
type LogBucket struct {
	T           time.Time `json:"t"`
	Success     int64     `json:"success"`      // status < 400
	ClientError int64     `json:"client_error"` // 4xx
	ServerError int64     `json:"server_error"` // 5xx
}

// LogHistogram counts the logs matching f (paging is ignored) per step, which
// is aligned to local midnight. Empty buckets are omitted.
func (s *Store) LogHistogram(ctx context.Context, f LogFilter, step time.Duration) ([]LogBucket, error) {
	cond, args := logWhere(f)
	n := len(args)
	origin := time.Date(2000, 1, 1, 0, 0, 0, 0, time.Local)
	rows, err := s.DB.Query(ctx, fmt.Sprintf(`SELECT date_bin(make_interval(secs => $%d), l.created_at, $%d) AS t,
		count(*) FILTER (WHERE l.status_code < 400), count(*) FILTER (WHERE l.status_code BETWEEN 400 AND 499),
		count(*) FILTER (WHERE l.status_code >= 500)
		FROM request_logs l %s GROUP BY t ORDER BY t`, n+1, n+2, cond), append(args, step.Seconds(), origin)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LogBucket{}
	for rows.Next() {
		var b LogBucket
		if err := rows.Scan(&b.T, &b.Success, &b.ClientError, &b.ServerError); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ---------- overview ----------

type OverviewTotals struct {
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	Rejected         int64   `json:"rejected"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	Cost             float64 `json:"cost"`
	ActiveKeys       int64   `json:"active_keys"`
	AvgLatencyMS     float64 `json:"avg_latency_ms"`
}

// OverviewPeriod is the figures of one window.
type OverviewPeriod struct {
	Totals OverviewTotals `json:"totals"`
	Series []SeriesPoint  `json:"series"`
}

type Overview struct {
	OverviewPeriod
	// Previous is the period of the same length before this one; nil when
	// log retention has deleted part of it.
	Previous  *OverviewPeriod `json:"previous,omitempty"`
	TopModels []TopModel      `json:"top_models"`
	TopKeys   []TopKey        `json:"top_keys"`
	// DataSince (YYYY-MM-DD) is set when log retention moved the start of
	// the requested range later; the console says the figures start there.
	DataSince string `json:"data_since,omitempty"`
}

type SeriesPoint struct {
	T            time.Time `json:"t"`
	Requests     int64     `json:"requests"`
	Errors       int64     `json:"errors"`
	Tokens       int64     `json:"tokens"`
	Cost         float64   `json:"cost"`
	ActiveKeys   int64     `json:"active_keys"`
	AvgLatencyMS *float64  `json:"avg_latency_ms"` // successful requests; nil when there were none
}

type TopModel struct {
	Model    string `json:"model"`
	Requests int64  `json:"requests"`
	Tokens   int64  `json:"tokens"`
}

type TopKey struct {
	KeyID    string `json:"key_id"`
	KeyName  string `json:"key_name"`
	Requests int64  `json:"requests"`
	Tokens   int64  `json:"tokens"`
}

// GetOverviewPeriod aggregates logs in [since, until); bucket is "hour" or
// "day", step the matching interval ("1 hour" or "1 day"). The series stops at
// the current bucket when until is in the future. A non-nil scope restricts projects.
func (s *Store) GetOverviewPeriod(ctx context.Context, since, until time.Time, bucket, step string, scope []string) (*OverviewPeriod, error) {
	o := &OverviewPeriod{Series: []SeriesPoint{}}
	sc := scopeArg(scope)
	t := &o.Totals
	err := s.DB.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status_code >= 400),
		count(*) FILTER (WHERE status_code BETWEEN 400 AND 499 AND upstream = ''),
		COALESCE(sum(prompt_tokens),0), COALESCE(sum(completion_tokens),0), COALESCE(sum(cost),0),
		count(DISTINCT key_id), COALESCE(avg(latency_ms) FILTER (WHERE status_code < 400),0)
		FROM request_logs WHERE created_at >= $1 AND created_at < $3 AND ($2::text[] IS NULL OR project_id = ANY($2::text[]))`, since, sc, until).
		Scan(&t.Requests, &t.Errors, &t.Rejected, &t.PromptTokens, &t.CompletionTokens, &t.Cost, &t.ActiveKeys, &t.AvgLatencyMS)
	if err != nil {
		return nil, err
	}

	rows, err := s.DB.Query(ctx, `SELECT g.t, COALESCE(count(l.id),0), COALESCE(count(l.id) FILTER (WHERE l.status_code >= 400),0),
		COALESCE(sum(l.prompt_tokens + l.completion_tokens),0), COALESCE(sum(l.cost),0), count(DISTINCT l.key_id),
		avg(l.latency_ms) FILTER (WHERE l.status_code < 400)
		FROM generate_series(date_trunc($2, $1::timestamptz),
			date_trunc($2, LEAST($5::timestamptz - interval '1 microsecond', now())), $3::interval) AS g(t)
		LEFT JOIN request_logs l ON l.created_at >= g.t AND l.created_at < g.t + $3::interval
			AND l.created_at >= $1 AND l.created_at < $5
			AND ($4::text[] IS NULL OR l.project_id = ANY($4::text[]))
		GROUP BY g.t ORDER BY g.t`, since, bucket, step, sc, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p SeriesPoint
		if err := rows.Scan(&p.T, &p.Requests, &p.Errors, &p.Tokens, &p.Cost, &p.ActiveKeys, &p.AvgLatencyMS); err != nil {
			return nil, err
		}
		o.Series = append(o.Series, p)
	}
	return o, rows.Err()
}

// GetOverview is GetOverviewPeriod plus the busiest models and keys.
func (s *Store) GetOverview(ctx context.Context, since, until time.Time, bucket, step string, scope []string) (*Overview, error) {
	p, err := s.GetOverviewPeriod(ctx, since, until, bucket, step, scope)
	if err != nil {
		return nil, err
	}
	o := &Overview{OverviewPeriod: *p, TopModels: []TopModel{}, TopKeys: []TopKey{}}
	sc := scopeArg(scope)

	rows, err := s.DB.Query(ctx, `SELECT model, count(*), COALESCE(sum(prompt_tokens + completion_tokens),0)
		FROM request_logs WHERE created_at >= $1 AND created_at < $3 AND ($2::text[] IS NULL OR project_id = ANY($2::text[]))
		GROUP BY model ORDER BY 3 DESC, 2 DESC LIMIT 5`, since, sc, until)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m TopModel
		if err := rows.Scan(&m.Model, &m.Requests, &m.Tokens); err != nil {
			rows.Close()
			return nil, err
		}
		o.TopModels = append(o.TopModels, m)
	}
	rows.Close()

	rows, err = s.DB.Query(ctx, `SELECT l.key_id, COALESCE(k.name, CASE WHEN l.key_id = 'playground' THEN '控制台体验' ELSE '' END),
		count(*), COALESCE(sum(l.prompt_tokens + l.completion_tokens),0)
		FROM request_logs l LEFT JOIN api_keys k ON k.id = l.key_id
		WHERE l.created_at >= $1 AND l.created_at < $3 AND ($2::text[] IS NULL OR l.project_id = ANY($2::text[]))
		GROUP BY l.key_id, k.name ORDER BY 4 DESC, 3 DESC LIMIT 5`, since, sc, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k TopKey
		if err := rows.Scan(&k.KeyID, &k.KeyName, &k.Requests, &k.Tokens); err != nil {
			return nil, err
		}
		o.TopKeys = append(o.TopKeys, k)
	}
	return o, rows.Err()
}

// ---------- usage report ----------

type UsageRow struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	Cost             float64 `json:"cost"`
}

// usageDim returns the SELECT (id, name), JOIN and GROUP BY of one usage
// grouping over usage_daily u.
func usageDim(group string) (sel, join, groupBy string, err error) {
	switch group {
	case "project":
		return "u.project_id, COALESCE(p.name, u.project_id)", "LEFT JOIN projects p ON p.id = u.project_id", "u.project_id, p.name", nil
	case "key":
		return "u.key_id, COALESCE(k.name, CASE WHEN u.key_id = 'playground' THEN '控制台体验' ELSE '(已删除) ' || u.key_id END)", "LEFT JOIN api_keys k ON k.id = u.key_id", "u.key_id, k.name", nil
	case "model":
		return "u.model, u.model", "", "u.model", nil
	case "day":
		return "to_char(u.day, 'YYYY-MM-DD'), to_char(u.day, 'YYYY-MM-DD')", "", "u.day", nil
	}
	return "", "", "", fmt.Errorf("bad group %q", group)
}

// usageCond builds the WHERE clause shared by GetUsage and GetUsageTrend.
func usageCond(from, to, projectID string, scope []string) (string, []any) {
	args := []any{from, to}
	cond := "u.day BETWEEN $1::date AND $2::date"
	if projectID != "" {
		args = append(args, projectID)
		cond += " AND u.project_id = $3"
	}
	if scope != nil {
		args = append(args, scope)
		cond += fmt.Sprintf(" AND u.project_id = ANY($%d)", len(args))
	}
	return cond, args
}

// GetUsage aggregates usage_daily over [from, to] (inclusive local dates).
func (s *Store) GetUsage(ctx context.Context, from, to, group, projectID string, scope []string) ([]UsageRow, error) {
	sel, join, groupBy, err := usageDim(group)
	if err != nil {
		return nil, err
	}
	order := "cost_total DESC, tokens_total DESC"
	if group == "day" {
		order = "u.day"
	}
	cond, args := usageCond(from, to, projectID, scope)
	rows, err := s.DB.Query(ctx, fmt.Sprintf(`SELECT %s, sum(u.requests), sum(u.errors), sum(u.prompt_tokens), sum(u.completion_tokens),
		sum(u.cost) AS cost_total, sum(u.prompt_tokens + u.completion_tokens) AS tokens_total
		FROM usage_daily u %s WHERE %s GROUP BY %s ORDER BY %s`, sel, join, cond, groupBy, order), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageRow{}
	for rows.Next() {
		var r UsageRow
		var tokens int64
		if err := rows.Scan(&r.ID, &r.Name, &r.Requests, &r.Errors, &r.PromptTokens, &r.CompletionTokens, &r.Cost, &tokens); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UsageTrendRow is one day of usage for one project, key or model.
type UsageTrendRow struct {
	Day string `json:"day"`
	UsageRow
}

// GetUsageTrend aggregates usage_daily per day and group ("project", "key"
// or "model") over [from, to]. Days without usage are omitted.
func (s *Store) GetUsageTrend(ctx context.Context, from, to, group, projectID string, scope []string) ([]UsageTrendRow, error) {
	if group == "day" {
		return nil, fmt.Errorf("bad group %q", group)
	}
	sel, join, groupBy, err := usageDim(group)
	if err != nil {
		return nil, err
	}
	cond, args := usageCond(from, to, projectID, scope)
	rows, err := s.DB.Query(ctx, fmt.Sprintf(`SELECT to_char(u.day, 'YYYY-MM-DD'), %s, sum(u.requests), sum(u.errors),
		sum(u.prompt_tokens), sum(u.completion_tokens), sum(u.cost)
		FROM usage_daily u %s WHERE %s GROUP BY u.day, %s ORDER BY u.day, 8 DESC`, sel, join, cond, groupBy), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageTrendRow{}
	for rows.Next() {
		var r UsageTrendRow
		if err := rows.Scan(&r.Day, &r.ID, &r.Name, &r.Requests, &r.Errors, &r.PromptTokens, &r.CompletionTokens, &r.Cost); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// cleanText makes client- or upstream-supplied text safe for PostgreSQL TEXT:
// no NUL bytes, valid UTF-8, at most max bytes (cut on a rune boundary).
func cleanText(s string, max int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "\uFFFD")
	if max > 0 && len(s) > max {
		s = s[:max]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

func cleanLog(l *RequestLog) {
	l.Model = cleanText(l.Model, 200)
	l.Upstream = cleanText(l.Upstream, 255)
	l.ClientIP = cleanText(l.ClientIP, 64)
	if l.Error != nil {
		e := cleanText(*l.Error, 1000)
		l.Error = &e
	}
	if l.RouteNote != nil {
		n := cleanText(*l.RouteNote, 500)
		l.RouteNote = &n
	}
	if l.SafetyNote != nil {
		n := cleanText(*l.SafetyNote, 500)
		l.SafetyNote = &n
	}
	if l.Content != nil {
		l.Content.Request = cleanText(l.Content.Request, 0)
		l.Content.Response = cleanText(l.Content.Response, 0)
	}
}

// FirstUsageDay is the earliest local day with recorded usage ("" when
// there is none): fixed costs are not charged before it.
func (s *Store) FirstUsageDay(ctx context.Context) (string, error) {
	var day *string
	err := s.DB.QueryRow(ctx, `SELECT to_char(min(day), 'YYYY-MM-DD') FROM usage_daily`).Scan(&day)
	if err != nil || day == nil {
		return "", err
	}
	return *day, nil
}
