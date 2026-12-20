// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Moving a key to another project leaves its usage history with the old
// project unless an admin asks to migrate it; then daily usage (merged with
// rows already in the new project) and request logs follow the key.
// RST_FABRIC_TEST_DATABASE_URL=postgres://... go test ./internal/api -run KeyMoveUsageDB
func TestKeyMoveUsageDB(t *testing.T) {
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
	for _, q := range []string{"DELETE FROM request_logs", "DELETE FROM usage_daily", "DELETE FROM api_keys", "DELETE FROM audit_logs",
		"DELETE FROM project_members", "DELETE FROM projects WHERE id <> 'prj_default'", "DELETE FROM sessions", "DELETE FROM users", "DELETE FROM settings"} {
		if _, err := st.DB.Exec(ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}

	admin := &store.User{ID: "usr_admin", Username: "admin", Role: "admin", AuthSource: "local"}
	owner := &store.User{ID: "usr_owner", Username: "owner", Role: "member", AuthSource: "local"}
	for _, u := range []*store.User{admin, owner} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"prj_a", "prj_b", "prj_c"} {
		if err := st.CreateProject(ctx, &store.Project{ID: id, Name: id, BillingMode: "none"}); err != nil {
			t.Fatal(err)
		}
		if err := st.PutMember(ctx, id, owner.ID, "owner"); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{Store: st, Catalog: gateway.NewCatalog(st), logins: newLoginThrottle()}
	if err := s.LoadSettings(ctx); err != nil {
		t.Fatal(err)
	}
	name, project := "move-test", "prj_a"
	k, _, kerr := s.newKey(ctx, scope{user: admin, all: true}, keyInput{Name: &name, ProjectID: &project})
	if kerr != nil {
		t.Fatal(kerr.message)
	}
	// Day 1 in A, day 2 in A and B (moved before), 3 logs in A, 1 in B.
	if _, err := st.DB.Exec(ctx, `INSERT INTO usage_daily (day, key_id, project_id, model, requests, errors, prompt_tokens, completion_tokens, cost) VALUES
		('2026-11-01', $1, 'prj_a', 'm', 2, 0, 100, 50, 1.5),
		('2026-11-02', $1, 'prj_a', 'm', 1, 1, 10, 5, 0.5),
		('2026-11-02', $1, 'prj_b', 'm', 4, 0, 40, 20, 2)`, k.ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"prj_a", "prj_a", "prj_a", "prj_b"} {
		if _, err := st.DB.Exec(ctx, `INSERT INTO request_logs (created_at, key_id, project_id, model, upstream, stream, status_code, prompt_tokens, completion_tokens, latency_ms)
			VALUES (now(), $1, $2, 'm', 'u', false, 200, 1, 1, 1)`, k.ID, p); err != nil {
			t.Fatal(err)
		}
	}
	update := func(u *store.User, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPatch, "/api/keys/"+k.ID, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", k.ID)
		w := httptest.NewRecorder()
		s.updateKey(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
		return w
	}
	sums := func() map[string][2]int64 { // project -> {tokens, logs}
		out := map[string][2]int64{}
		rows, _ := st.DB.Query(ctx, `SELECT project_id, sum(prompt_tokens + completion_tokens)::bigint FROM usage_daily WHERE key_id=$1 GROUP BY 1`, k.ID)
		for rows.Next() {
			var p string
			var n int64
			_ = rows.Scan(&p, &n)
			v := out[p]
			v[0] = n
			out[p] = v
		}
		rows.Close()
		rows, _ = st.DB.Query(ctx, `SELECT project_id, count(*) FROM request_logs WHERE key_id=$1 GROUP BY 1`, k.ID)
		for rows.Next() {
			var p string
			var n int64
			_ = rows.Scan(&p, &n)
			v := out[p]
			v[1] = n
			out[p] = v
		}
		rows.Close()
		return out
	}

	// Members (even project owners) may not migrate history.
	if w := update(owner, `{"project_id":"prj_c","migrate_usage":true}`); w.Code != http.StatusForbidden || errCode(t, w) != "admin_only" {
		t.Fatalf("owner migrate: %d %s", w.Code, w.Body)
	}
	// Default: the key moves, its history stays.
	if w := update(admin, `{"project_id":"prj_c"}`); w.Code != http.StatusOK {
		t.Fatalf("move: %d %s", w.Code, w.Body)
	}
	if got := sums(); got["prj_a"] != [2]int64{165, 3} || got["prj_b"] != [2]int64{60, 1} || got["prj_c"] != [2]int64{} {
		t.Fatalf("history moved without the option: %v", got)
	}
	// With the option: everything lands in B, day 2 merged.
	if w := update(admin, `{"project_id":"prj_b","migrate_usage":true}`); w.Code != http.StatusOK {
		t.Fatalf("migrate: %d %s", w.Code, w.Body)
	}
	if got := sums(); len(got) != 1 || got["prj_b"] != [2]int64{225, 4} {
		t.Fatalf("after migrate: %v", got)
	}
	var day2 struct{ req, errs int64 }
	if err := st.DB.QueryRow(ctx, `SELECT requests, errors FROM usage_daily WHERE key_id=$1 AND day='2026-11-02'`, k.ID).Scan(&day2.req, &day2.errs); err != nil || day2.req != 5 || day2.errs != 1 {
		t.Fatalf("day 2 merge: %+v %v", day2, err)
	}
	var detail string
	if err := st.DB.QueryRow(ctx, `SELECT detail::text FROM audit_logs WHERE action='key.usage_migrate' AND target_id=$1`, k.ID).Scan(&detail); err != nil ||
		!strings.Contains(detail, `"prj_a"`) || !strings.Contains(detail, `"logs": 3`) && !strings.Contains(detail, `"logs":3`) {
		t.Fatalf("audit: %s %v", detail, err)
	}
	// Repeating it is a no-op and writes no second audit entry.
	if w := update(admin, `{"migrate_usage":true}`); w.Code != http.StatusOK {
		t.Fatalf("repeat: %d %s", w.Code, w.Body)
	}
	var n int
	_ = st.DB.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE action='key.usage_migrate'`).Scan(&n)
	if n != 1 {
		t.Fatalf("audit entries = %d", n)
	}
}
