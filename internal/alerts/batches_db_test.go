// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package alerts

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// One message per batch that ended by itself, and only once the rule is on.
func TestBatchEndedAlertDB(t *testing.T) {
	url := os.Getenv("RST_FABRIC_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RST_FABRIC_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := st.DB.Exec(ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}
	clean := func() {
		exec(`DELETE FROM alert_events`)
		exec(`DELETE FROM alert_channels`)
		exec(`DELETE FROM batches`)
		exec(`DELETE FROM projects WHERE id='prj_night'`)
	}
	clean()
	defer clean()
	if err := st.CreateProject(ctx, &store.Project{ID: "prj_night", Name: "夜间", BillingMode: "none"}); err != nil {
		t.Fatal(err)
	}
	for id, v := range map[string]string{
		"done":      `'completed', 3, 2, 1, now(), NULL, NULL`,
		"failed":    `'failed', 0, 0, 0, NULL, now(), NULL`,
		"expired":   `'expired', 5, 1, 4, NULL, NULL, now()`,
		"cancelled": `'cancelled', 5, 1, 4, NULL, NULL, NULL`,
		"running":   `'in_progress', 5, 1, 0, NULL, NULL, NULL`,
		"old":       `'completed', 3, 3, 0, now() - interval '2 hours', NULL, NULL`,
	} {
		exec(`INSERT INTO batches (id, project_id, key_id, endpoint, completion_window, input_file_id, output_ttl, created_at, expires_at, errors, status, total, completed, failed, completed_at, failed_at, expired_at)
			VALUES ('batch_` + id + `', 'prj_night', 'key', '/v1/chat/completions', '24h', 'file', 60, now(), now(), '[{"code":"x","message":"SECRET"}]', ` + v + `)`)
	}

	e := NewEngine(st, nil, nil, func() SMTP { return SMTP{} })
	events := func(rules Rules) []store.AlertEvent {
		t.Helper()
		e.checkBatches(ctx, rules, time.Now())
		list, _, err := st.ListAlertEvents(ctx, 1, 50)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	if got := events(DefaultRules()); len(got) != 0 {
		t.Fatalf("off by default, but %+v", got)
	}
	rules := DefaultRules()
	rules.BatchEnded = true
	events(rules)
	got := events(rules) // the second time nothing is new
	text := ""
	for _, ev := range got {
		text += ev.Kind + " " + ev.Title + " " + ev.Message + "\n"
	}
	if len(got) != 3 || !strings.Contains(text, "batch_done：共 3 条，成功 2 条，失败或未运行 1 条") || !strings.Contains(text, "batch_failed") ||
		!strings.Contains(text, "batch_expired") || strings.Contains(text, "SECRET") {
		t.Errorf("messages:\n%s", text)
	}
}
