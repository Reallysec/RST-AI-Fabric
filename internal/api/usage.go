// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func pageParams(r *http.Request) (page, size int) {
	page, size = 1, 50
	if p, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && p > 0 {
		page = p
	}
	if p, err := strconv.Atoi(r.URL.Query().Get("page_size")); err == nil && p > 0 && p <= 500 {
		size = p
	}
	return
}

// timeRange parses optional RFC3339 from/to query params.
func timeRange(w http.ResponseWriter, r *http.Request) (from, to *time.Time, ok bool) {
	for _, x := range []struct {
		name string
		dst  **time.Time
	}{{"from", &from}, {"to", &to}} {
		if v := r.URL.Query().Get(x.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid", x.name+" 必须是 RFC3339 时间")
				return nil, nil, false
			}
			*x.dst = &t
		}
	}
	return from, to, true
}

func (s *Server) listLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.LogFilter{KeyID: q.Get("key_id"), ProjectID: q.Get("project_id"), Model: q.Get("model"), Status: q.Get("status")}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	f.Scope = sc.ids()
	// model_id matches every name the model's requests are logged under
	// (its name and aliases), like the model stats do.
	if id := q.Get("model_id"); id != "" {
		m, err := s.Store.GetModel(r.Context(), id)
		if err != nil {
			storeError(w, err)
			return
		}
		f.Models = m.LogNames()
	}
	f.Page, f.PageSize = pageParams(r)
	if f.From, f.To, ok = timeRange(w, r); !ok {
		return
	}
	items, total, err := s.Store.ListLogs(r.Context(), f)
	if err != nil {
		internalError(w, err)
		return
	}
	for i := range items {
		redactLog(sc.user, &items[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

// histogramSteps are the bar widths of the log histogram.
var histogramSteps = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour,
	3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}

// histogramStep is the narrowest bar that fits span in 60 bars.
func histogramStep(span time.Duration) time.Duration {
	for _, s := range histogramSteps {
		if span <= 60*s {
			return s
		}
	}
	return histogramSteps[len(histogramSteps)-1]
}

// logsHistogram counts the logs matching the filters of listLogs over time.
// Without from it covers the 30 days before to, without to it ends now.
func (s *Server) logsHistogram(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.LogFilter{KeyID: q.Get("key_id"), ProjectID: q.Get("project_id"), Model: q.Get("model"), Status: q.Get("status")}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	f.Scope = sc.ids()
	if f.From, f.To, ok = timeRange(w, r); !ok {
		return
	}
	if f.To == nil {
		t := time.Now()
		f.To = &t
	}
	if f.From == nil {
		t := f.To.AddDate(0, 0, -30)
		f.From = &t
	}
	step := histogramStep(f.To.Sub(*f.From))
	items, err := s.Store.LogHistogram(r.Context(), f, step)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": f.From, "to": f.To, "step_seconds": int(step.Seconds()), "items": items})
}

// logsSummary aggregates the logs matching the same filters as listLogs.
func (s *Server) logsSummary(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.LogFilter{KeyID: q.Get("key_id"), ProjectID: q.Get("project_id"), Model: q.Get("model"), Status: q.Get("status")}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	f.Scope = sc.ids()
	if f.From, f.To, ok = timeRange(w, r); !ok {
		return
	}
	sum, err := s.Store.SummarizeLogs(r.Context(), f)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

// overview serves the dashboard for range=24h|7d|30d, or for the days
// from..to (YYYY-MM-DD, inclusive, at most a year; a single day is shown by
// hour). 7d and 30d are calendar days ending today, like the usage page.
func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	now := time.Now()
	win, ok := statsWindow(q.Get("range"), now)
	if q.Get("from") != "" || q.Get("to") != "" {
		f, err1 := time.ParseInLocation("2006-01-02", q.Get("from"), time.Local)
		t, err2 := time.ParseInLocation("2006-01-02", q.Get("to"), time.Local)
		switch {
		case err1 != nil || err2 != nil:
			writeError(w, http.StatusBadRequest, "invalid", "from/to 必须是 YYYY-MM-DD")
			return
		case t.Before(f):
			writeError(w, http.StatusBadRequest, "invalid", "结束日期不能早于开始日期")
			return
		case t.Sub(f) > 366*24*time.Hour:
			writeError(w, http.StatusBadRequest, "invalid", "查询区间不能超过一年")
			return
		}
		win = store.StatsWindow{Since: f, Until: t.AddDate(0, 0, 1), Bucket: "day", Step: "1 day"}
		win.Prev = int(math.Round(win.Until.Sub(f).Hours() / 24)) // rounded: a day can have 23 or 25 hours
		if f.Equal(t) {
			win.Bucket, win.Step = "hour", "1 hour"
		}
	} else if !ok {
		writeError(w, http.StatusBadRequest, "invalid", "range 只能是 24h、7d 或 30d")
		return
	}
	dataSince := ""
	if start, clamped := retentionStart(now, win.Since, win.Bucket, s.RetentionDays()); clamped {
		win.Since, dataSince = start, start.Format("2006-01-02")
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	o, err := s.Store.GetOverview(r.Context(), win.Since, win.Until, win.Bucket, win.Step, sc.ids())
	if err != nil {
		internalError(w, err)
		return
	}
	o.DataSince = dataSince
	if dataSince == "" { // else the period before is gone too
		if now := now.Add(time.Minute); win.Until.After(now) {
			win.Until = now // a range ending today stops at this time of day
		}
		if prev, ok := s.previousWindow(win); ok {
			if o.Previous, err = s.Store.GetOverviewPeriod(r.Context(), prev.Since, prev.Until, prev.Bucket, prev.Step, sc.ids()); err != nil {
				internalError(w, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, o)
}

// retentionStart moves an overview start older than the log-retention cutoff
// (the same now - days the retention job deletes before; 0 = keep forever) to
// the first whole bucket after it, so a range retention has trimmed is not
// shown as if it were complete.
func retentionStart(now, since time.Time, bucket string, days int) (time.Time, bool) {
	cut := now.AddDate(0, 0, -days)
	if days <= 0 || !since.Before(cut) {
		return since, false
	}
	if bucket == "hour" {
		start := time.Date(cut.Year(), cut.Month(), cut.Day(), cut.Hour(), 0, 0, 0, time.Local)
		if start.Before(cut) {
			start = start.Add(time.Hour)
		}
		return start, true
	}
	start := time.Date(cut.Year(), cut.Month(), cut.Day(), 0, 0, 0, 0, time.Local)
	if start.Before(cut) {
		start = start.AddDate(0, 0, 1)
	}
	return start, true
}

// usageParams reads from/to (YYYY-MM-DD, default this month), group and project.
func usageParams(w http.ResponseWriter, r *http.Request) (from, to, group, project string, ok bool) {
	q := r.URL.Query()
	per := period()
	from, to, group, project = q.Get("from"), q.Get("to"), q.Get("group"), q.Get("project_id")
	if from == "" {
		from = per.MonthStart
	}
	if to == "" {
		to = per.Today
	}
	if group == "" {
		group = "project"
	}
	f, err1 := time.Parse("2006-01-02", from)
	t, err2 := time.Parse("2006-01-02", to)
	switch {
	case err1 != nil || err2 != nil:
		writeError(w, http.StatusBadRequest, "invalid", "from/to 必须是 YYYY-MM-DD")
		return
	case t.Before(f):
		writeError(w, http.StatusBadRequest, "invalid", "结束日期不能早于开始日期")
		return
	case t.Sub(f) > 366*24*time.Hour:
		writeError(w, http.StatusBadRequest, "invalid", "查询区间不能超过一年")
		return
	case group != "project" && group != "key" && group != "model" && group != "day":
		writeError(w, http.StatusBadRequest, "invalid", "group 只能是 project、key、model 或 day")
		return
	}
	return from, to, group, project, true
}

func usageTotals(rows []store.UsageRow) map[string]any {
	var t store.UsageRow
	for _, r := range rows {
		t.Requests += r.Requests
		t.Errors += r.Errors
		t.PromptTokens += r.PromptTokens
		t.CompletionTokens += r.CompletionTokens
		t.Cost += r.Cost
	}
	return map[string]any{"requests": t.Requests, "errors": t.Errors, "prompt_tokens": t.PromptTokens,
		"completion_tokens": t.CompletionTokens, "cost": t.Cost}
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	from, to, group, project, ok := usageParams(w, r)
	if !ok {
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	rows, err := s.Store.GetUsage(r.Context(), from, to, group, project, sc.ids())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rows, "totals": usageTotals(rows)})
}

// usageTrend returns daily usage per project, key or model.
func (s *Server) usageTrend(w http.ResponseWriter, r *http.Request) {
	from, to, group, project, ok := usageParams(w, r)
	if !ok {
		return
	}
	if group == "day" {
		writeError(w, http.StatusBadRequest, "invalid", "group 只能是 project、key 或 model")
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	rows, err := s.Store.GetUsageTrend(r.Context(), from, to, group, project, sc.ids())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rows})
}

func (s *Server) usageExport(w http.ResponseWriter, r *http.Request) {
	from, to, group, project, ok := usageParams(w, r)
	if !ok {
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	rows, err := s.Store.GetUsage(r.Context(), from, to, group, project, sc.ids())
	if err != nil {
		internalError(w, err)
		return
	}
	label := map[string]string{"project": "项目", "key": "API Key", "model": "模型", "day": "日期"}[group]
	header, total := []string{label, "ID", "请求数", "错误数", "输入 Token", "输出 Token", "合计 Token", "费用（元）"}, "合计"
	if isEnglish(w) {
		label = map[string]string{"project": "Project", "key": "API key", "model": "Model", "day": "Date"}[group]
		header, total = []string{label, "ID", "Requests", "Errors", "Input tokens", "Output tokens", "Total tokens", "Cost (CNY)"}, "Total"
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="usage-%s-%s-%s.csv"`, from, to, group))
	_, _ = w.Write([]byte("\xEF\xBB\xBF")) // BOM so Excel detects UTF-8
	cw := csv.NewWriter(w)
	_ = cw.Write(header)
	for _, row := range rows {
		_ = cw.Write([]string{csvSafe(row.Name), csvSafe(row.ID), itoa(row.Requests), itoa(row.Errors), itoa(row.PromptTokens),
			itoa(row.CompletionTokens), itoa(row.PromptTokens + row.CompletionTokens), strconv.FormatFloat(row.Cost, 'f', 4, 64)})
	}
	t := usageTotals(rows)
	_ = cw.Write([]string{total, "", itoa(t["requests"].(int64)), itoa(t["errors"].(int64)), itoa(t["prompt_tokens"].(int64)),
		itoa(t["completion_tokens"].(int64)), itoa(t["prompt_tokens"].(int64) + t["completion_tokens"].(int64)),
		strconv.FormatFloat(t["cost"].(float64), 'f', 4, 64)})
	cw.Flush()
	s.audit(r, "usage.export", "usage", "", map[string]string{"from": from, "to": to, "group": group, "project_id": project})
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// csvSafe neutralises spreadsheet formula injection in user-controlled names.
func csvSafe(s string) string {
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '-' || s[0] == '@' || s[0] == '\t' || s[0] == '\r') {
		return "'" + s
	}
	return s
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.AuditFilter{Username: q.Get("username"), Action: q.Get("action")}
	f.Page, f.PageSize = pageParams(r)
	var ok bool
	if f.From, f.To, ok = timeRange(w, r); !ok {
		return
	}
	items, total, err := s.Store.ListAudit(r.Context(), f)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) system(w http.ResponseWriter, r *http.Request) {
	info := s.System
	info.LogRetentionDays = s.RetentionDays() // console setting may override the env value
	if s.Pair != nil && currentUser(r).Role == "admin" {
		pair, err := s.Pair(r.Context())
		if err != nil {
			internalError(w, err)
			return
		}
		info.HA = pair
	}
	writeJSON(w, http.StatusOK, info)
}

// ---------- license ----------

func (s *Server) getLicense(w http.ResponseWriter, r *http.Request) {
	st := s.License.Status()
	if st.Message != nil {
		m := localize(w, *st.Message)
		st.Message = &m
	}
	writeJSON(w, http.StatusOK, st)
}
