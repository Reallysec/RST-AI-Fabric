// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Members see the batches of their projects only and cancel like they manage
// keys; the setting is validated before it is stored.
func TestBatchesConsoleDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	s.Gateway = gateway.New(gateway.NewCatalog(st), gateway.NewRecorder(st), st, time.Second, nil)
	for _, q := range []string{"DELETE FROM batches", "DELETE FROM batch_files", "DELETE FROM projects WHERE id IN ('prj_a', 'prj_b')"} {
		if _, err := st.DB.Exec(ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}
	users := map[string]*store.User{}
	for name, role := range map[string]string{"admin": "admin", "viewer": "viewer", "owner": "member", "creator": "member", "peer": "member", "outsider": "member"} {
		users[name] = &store.User{ID: "usr_" + name, Username: name, Role: role, AuthSource: "local"}
		if err := st.CreateUser(ctx, users[name]); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"prj_a", "prj_b"} {
		if err := st.CreateProject(ctx, &store.Project{ID: p, Name: p, BillingMode: "none"}); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateKey(ctx, &store.APIKey{ID: "key_" + p, Name: p, KeyHash: "hash_" + p, ProjectID: p, Status: "active",
			Priority: "normal", Models: []string{}, IPAllowlist: []string{}, CreatedBy: "usr_creator"}); err != nil {
			t.Fatal(err)
		}
		f := &store.BatchFile{ID: "file-" + p, ProjectID: p, KeyID: "key_" + p, Purpose: "batch", Filename: p + ".jsonl",
			CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
		if err := st.CreateBatchFile(ctx, f); err != nil {
			t.Fatal(err)
		}
		if err := st.AppendBatchLines(ctx, f, []store.BatchLine{{No: 1, Content: []byte("{}\n")}}, 1<<20); err != nil {
			t.Fatal(err)
		}
		if _, err := st.PublishBatchFile(ctx, f.ID, f.ExpiresAt); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateBatch(ctx, &store.Batch{ID: "batch_" + p, ProjectID: p, KeyID: "key_" + p, Endpoint: "/v1/embeddings",
			CompletionWindow: "24h", Status: "validating", InputFileID: f.ID, OutputTTL: 3600, CreatedAt: time.Now(),
			ExpiresAt: time.Now().Add(time.Hour)}, 20, 1<<20); err != nil {
			t.Fatal(err)
		}
	}
	for u, role := range map[string]string{"owner": "owner", "creator": "member", "peer": "member"} {
		if err := st.PutMember(ctx, "prj_a", "usr_"+u, role); err != nil {
			t.Fatal(err)
		}
	}
	call := func(h http.HandlerFunc, user, method, target, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if id, ok := strings.CutPrefix(strings.TrimSuffix(target, "/cancel"), "/api/batches/"); ok {
			r.SetPathValue("id", id)
		}
		w := httptest.NewRecorder()
		h(w, r.WithContext(context.WithValue(r.Context(), userKey, users[user])))
		return w
	}

	for _, c := range []struct {
		user, query string
		want        string // id:can_cancel
	}{
		{"admin", "", "batch_prj_b:true batch_prj_a:true"},
		{"admin", "?project_id=prj_a", "batch_prj_a:true"},
		{"admin", "?status=completed", ""},
		{"viewer", "", "batch_prj_b:false batch_prj_a:false"},
		{"owner", "", "batch_prj_a:true"},
		{"creator", "", "batch_prj_a:true"}, // made prj_b's key too, but is no member there
		{"peer", "", "batch_prj_a:false"},
		{"peer", "?project_id=prj_b", ""},
		{"outsider", "", ""},
	} {
		w := call(s.listBatches, c.user, "GET", "/api/batches"+c.query, "")
		var out struct {
			Items []struct {
				ID        string `json:"id"`
				CanCancel bool   `json:"can_cancel"`
			} `json:"items"`
			Total int `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatal(w.Code, w.Body, err)
		}
		var got []string
		for _, b := range out.Items {
			got = append(got, b.ID+map[bool]string{true: ":true", false: ":false"}[b.CanCancel])
		}
		if list := strings.Join(got, " "); list != c.want || out.Total != len(out.Items) {
			t.Errorf("%s %q: got %q (total %d), want %q", c.user, c.query, list, out.Total, c.want)
		}
	}

	for _, c := range []struct {
		user, batch string
		want        int
	}{
		{"outsider", "batch_prj_a", 404},
		{"creator", "batch_prj_b", 404},
		{"peer", "batch_prj_a", 403},
		{"viewer", "batch_prj_a", 403},
		{"admin", "batch_none", 404},
		{"creator", "batch_prj_a", 200},
		{"admin", "batch_prj_b", 200},
	} {
		if w := call(s.cancelBatch, c.user, "POST", "/api/batches/"+c.batch+"/cancel", ""); w.Code != c.want {
			t.Errorf("%s cancels %s: %d %s, want %d", c.user, c.batch, w.Code, w.Body, c.want)
		}
	}
	if _, err := st.DB.Exec(ctx, "UPDATE batches SET status='completed' WHERE id='batch_prj_a'"); err != nil {
		t.Fatal(err)
	}
	if w := call(s.cancelBatch, "admin", "POST", "/api/batches/batch_prj_a/cancel", ""); w.Code != 409 {
		t.Errorf("cancel an ended batch: %d %s", w.Code, w.Body)
	}

	for _, body := range []string{
		`{"enabled":true,"window_start":"22:00","window_end":"","concurrency":8}`,
		`{"enabled":true,"window_start":"22:00","window_end":"22:00","concurrency":8}`,
		`{"enabled":true,"window_start":"24:00","window_end":"08:00","concurrency":8}`,
		`{"enabled":true,"window_start":"","window_end":"","concurrency":0}`,
		`{"enabled":true,"window_start":"","window_end":"","concurrency":65}`,
	} {
		if w := call(s.putBatchSettings, "admin", "PUT", "/api/batches/settings", body); w.Code != 400 {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if cfg, err := s.Gateway.BatchConfig(ctx); err != nil || cfg.Enabled || cfg.Concurrency != gateway.DefaultBatchConcurrency {
		t.Errorf("default setting = %+v, %v", cfg, err)
	}
	const good = `{"enabled":true,"window_start":"22:00","window_end":"08:00","concurrency":4}`
	if w := call(s.putBatchSettings, "admin", "PUT", "/api/batches/settings", good); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := call(s.getBatchSettings, "peer", "GET", "/api/batches/settings", ""); strings.TrimSpace(w.Body.String()) != good {
		t.Errorf("stored setting = %s", w.Body)
	}
}
