// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

// openTestDB opens a real, disposable PostgreSQL database:
// RST_FABRIC_TEST_DATABASE_URL=postgres://... go test ./internal/store -run DB
func openTestDB(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("RST_FABRIC_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RST_FABRIC_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return st
}

// A key moved to another project keeps the usage it made before the move
// with the old project.
func TestUsageDailyKeyMoveDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `DELETE FROM request_logs WHERE key_id = 'key_move'; DELETE FROM usage_daily WHERE key_id = 'key_move'`); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	log := func(project string, tokens int) RequestLog {
		return RequestLog{CreatedAt: now, KeyID: "key_move", ProjectID: project, Model: "m", StatusCode: 200, PromptTokens: tokens}
	}
	if err := st.InsertLogs(ctx, []RequestLog{log("prj_a", 100)}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertLogs(ctx, []RequestLog{log("prj_b", 7)}); err != nil {
		t.Fatal(err)
	}
	per := Period{Today: now.Format("2006-01-02"), MonthStart: now.Format("2006-01") + "-01"}
	for project, want := range map[string]int64{"prj_a": 100, "prj_b": 7} {
		today, _, err := st.TokenSums(ctx, "project_id", project, per)
		if err != nil {
			t.Fatal(err)
		}
		if today != want {
			t.Errorf("%s today = %d, want %d", project, today, want)
		}
	}
}

// SQL day boundaries follow the app's time zone (time.Local), not the
// database server's.
func TestSessionTimeZoneDB(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skip(err)
	}
	prev := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = prev })
	st := openTestDB(t)
	var tz string
	if err := st.DB.QueryRow(context.Background(), `SHOW timezone`).Scan(&tz); err != nil {
		t.Fatal(err)
	}
	if tz != "Asia/Shanghai" {
		t.Errorf("session timezone = %q, want Asia/Shanghai", tz)
	}
}

// Charts store the agent's 1-minute average utilization when it sends one,
// the instantaneous reading otherwise (older agents).
func TestNodeMetricsUseAverageDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	_, _ = st.DB.Exec(ctx, `DELETE FROM nodes WHERE id IN ('nod_avg', 'nod_old')`)
	avg := 37.5
	for id, g := range map[string]GPU{
		"nod_avg": {Index: 0, Utilization: 100, UtilizationAvg: &avg},
		"nod_old": {Index: 0, Utilization: 100},
	} {
		if err := st.CreateNode(ctx, &Node{ID: id, Name: id, TokenHash: id}); err != nil {
			t.Fatal(err)
		}
		if err := st.RecordNodeMetrics(ctx, id, NodeInfo{GPUs: []GPU{g}}); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]float64{"nod_avg": 37.5, "nod_old": 100} {
		var got float64
		if err := st.DB.QueryRow(ctx, `SELECT (gpus->0->>'u')::float8 FROM node_metrics WHERE node_id=$1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s stored utilization %v, want %v", id, got, want)
		}
	}
}

// The overview counts only logs inside [since, until), and a past range gets
// one series point per day of the range.
func TestOverviewRangeDB(t *testing.T) {
	loc, lerr := time.LoadLocation("Asia/Shanghai") // a named zone, so the session follows it
	if lerr != nil {
		t.Skip(lerr)
	}
	prev := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = prev })
	st := openTestDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `DELETE FROM request_logs WHERE project_id = 'prj_ov'`); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2025, 3, 10, 0, 0, 0, 0, loc)
	var logs []RequestLog
	for _, at := range []time.Time{day.Add(-time.Minute), day.Add(time.Hour), day.AddDate(0, 0, 1).Add(5 * time.Hour), day.AddDate(0, 0, 2)} {
		logs = append(logs, RequestLog{CreatedAt: at, KeyID: "key_ov", ProjectID: "prj_ov", Model: "m", StatusCode: 200, PromptTokens: 10})
	}
	if err := st.InsertLogs(ctx, logs); err != nil {
		t.Fatal(err)
	}
	o, err := st.GetOverview(ctx, day, day.AddDate(0, 0, 2), "day", "1 day", []string{"prj_ov"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Totals.Requests != 2 || o.Totals.PromptTokens != 20 {
		t.Errorf("totals = %+v, want the 2 logs of Mar 10-11", o.Totals)
	}
	if len(o.Series) != 2 || o.Series[0].Requests != 1 || o.Series[1].Requests != 1 {
		t.Errorf("series = %+v, want one point per day", o.Series)
	}
	if len(o.TopModels) != 1 || o.TopModels[0].Requests != 2 {
		t.Errorf("top models = %+v", o.TopModels)
	}
	if p := o.Series[0]; p.ActiveKeys != 1 || p.AvgLatencyMS == nil {
		t.Errorf("first point = %+v, want one key and a latency", p)
	}
	empty, err := st.GetOverviewPeriod(ctx, day.AddDate(0, 0, 4), day.AddDate(0, 0, 5), "day", "1 day", []string{"prj_ov"})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Series) != 1 || empty.Series[0].AvgLatencyMS != nil {
		t.Errorf("empty day = %+v, want one point without a latency", empty.Series)
	}
	// A detail window ends at Until, so the previous period does not count
	// the current one.
	win := StatsWindow{Since: day.AddDate(0, 0, 1), Until: day.AddDate(0, 0, 3), Bucket: "day", Step: "1 day", Prev: 2}
	for _, c := range []struct {
		win  StatsWindow
		want int64
	}{{win, 2}, {win.Previous(), 2}} {
		kp, err := st.GetKeyPeriod(ctx, "key_ov", c.win, nil)
		if err != nil {
			t.Fatal(err)
		}
		if kp.Totals.Requests != c.want || len(kp.Series) != 2 {
			t.Errorf("key window %v: %d requests, %d points; want %d and 2", c.win, kp.Totals.Requests, len(kp.Series), c.want)
		}
	}
	o, err = st.GetOverview(ctx, day, day.AddDate(0, 0, 1), "hour", "1 hour", []string{"prj_ov"})
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Series) != 24 || o.Totals.Requests != 1 {
		t.Errorf("single day: %d points, %d requests; want 24 and 1", len(o.Series), o.Totals.Requests)
	}
}

// Histogram bars split the logs by how they ended and start at local midnight.
func TestLogHistogramDB(t *testing.T) {
	loc, lerr := time.LoadLocation("Asia/Shanghai")
	if lerr != nil {
		t.Skip(lerr)
	}
	prev := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = prev })
	st := openTestDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `DELETE FROM request_logs WHERE project_id = 'prj_hist'`); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2025, 4, 10, 0, 0, 0, 0, loc)
	var ls []RequestLog
	for _, l := range []struct {
		at     time.Time
		status int
	}{{day.Add(time.Hour), 200}, {day.Add(2 * time.Hour), 429}, {day.Add(23 * time.Hour), 502}, {day.AddDate(0, 0, 2), 200}} {
		ls = append(ls, RequestLog{CreatedAt: l.at, KeyID: "key_hist", ProjectID: "prj_hist", Model: "m", StatusCode: l.status})
	}
	if err := st.InsertLogs(ctx, ls); err != nil {
		t.Fatal(err)
	}
	got, err := st.LogHistogram(ctx, LogFilter{ProjectID: "prj_hist"}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].T.Equal(day) || got[0].Success != 1 || got[0].ClientError != 1 || got[0].ServerError != 1 || got[1].Success != 1 {
		t.Errorf("histogram = %+v", got)
	}
}

// An audit entry carries the current name of what it was about.
func TestAuditTargetNameDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `INSERT INTO projects (id, name) VALUES ('prj_audname', '审计项目') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"prj_audname", "prj_audgone"} {
		if err := st.InsertAudit(ctx, &Audit{Username: "aud_name", Action: "project.update", TargetType: "project", TargetID: id}); err != nil {
			t.Fatal(err)
		}
	}
	got, _, err := st.ListAudit(ctx, AuditFilter{Page: 1, PageSize: 2, Username: "aud_name"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].TargetName != "" || got[1].TargetName != "审计项目" {
		t.Errorf("audit = %+v", got)
	}
}

// Retention deletes a backlog in batches and counts every batch.
func TestDeleteLogsBeforeBatchesDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	defer func(n int) { deleteBatch = n }(deleteBatch)
	deleteBatch = 3
	cutoff := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	var ls []RequestLog
	for i := range 9 {
		at := cutoff.Add(-time.Duration(i+1) * time.Hour)
		if i >= 7 {
			at = cutoff.Add(time.Duration(i) * time.Hour) // newer than the cutoff: kept
		}
		ls = append(ls, RequestLog{CreatedAt: at, KeyID: "key_ret", Model: "m", StatusCode: 200})
	}
	if err := st.InsertLogs(ctx, ls); err != nil {
		t.Fatal(err)
	}
	for i := range 7 {
		if _, err := st.DB.Exec(ctx, `INSERT INTO request_contents (request_id, created_at, request, response)
			VALUES ($1, $2, '', '') ON CONFLICT DO NOTHING`, fmt.Sprintf("req_ret_%d", i), cutoff.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	n, err := st.DeleteLogsBefore(ctx, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if n != 7 {
		t.Fatalf("deleted %d, want 7", n)
	}
	var logsLeft, contentsLeft int
	if err := st.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM request_logs WHERE created_at < $1),
		(SELECT count(*) FROM request_contents WHERE created_at < $1)`, cutoff).Scan(&logsLeft, &contentsLeft); err != nil {
		t.Fatal(err)
	}
	if logsLeft != 0 || contentsLeft != 0 {
		t.Fatalf("left %d logs, %d contents before the cutoff", logsLeft, contentsLeft)
	}
	if _, err := st.DB.Exec(ctx, `DELETE FROM request_logs WHERE key_id = 'key_ret'`); err != nil {
		t.Fatal(err)
	}
}
