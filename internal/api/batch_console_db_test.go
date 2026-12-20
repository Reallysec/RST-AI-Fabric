// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// newBatchConsole adds to the compliance harness: project prj_x with the
// accounts owner, creator (who made key_x) and peer, and the account outsider
// in no project.
func newBatchConsole(t *testing.T) *complianceHarness {
	t.Helper()
	h := newComplianceHarness(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{"DELETE FROM batches", "DELETE FROM batch_files", "DELETE FROM projects WHERE id IN ('prj_x', 'prj_y')"} {
		_, err := h.st.DB.Exec(ctx, q)
		must(err)
	}
	must(h.st.CreateProject(ctx, &store.Project{ID: "prj_x", Name: "x", BillingMode: "none"}))
	must(h.st.CreateProject(ctx, &store.Project{ID: "prj_y", Name: "y", BillingMode: "none"}))
	for name, role := range map[string]string{"owner": "owner", "creator": "member", "peer": "member", "outsider": ""} {
		must(h.st.CreateUser(ctx, &store.User{ID: "usr_" + name, Username: name, PasswordHash: "x", Role: "member"}))
		must(h.st.CreateSession(ctx, gateway.HashKey("session-"+name), "usr_"+name, time.Now().Add(time.Hour)))
		h.as[name] = func(r *http.Request) { r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "session-" + name}) }
		if role != "" {
			must(h.st.PutMember(ctx, "prj_x", "usr_"+name, role))
		}
	}
	for id, k := range map[string]store.APIKey{
		"key_x":    {ProjectID: "prj_x", Status: "active"},
		"key_off":  {ProjectID: "prj_x", Status: "disabled"},
		"key_ip":   {ProjectID: "prj_x", Status: "active", IPAllowlist: []string{"10.9.9.9"}},
		"key_else": {ProjectID: "prj_y", Status: "active"},
	} {
		k.ID, k.Name, k.KeyHash, k.Priority, k.CreatedBy = id, id, "hash_"+id, "normal", "usr_creator"
		if k.Models = []string{}; k.IPAllowlist == nil {
			k.IPAllowlist = []string{}
		}
		must(h.st.CreateKey(ctx, &k))
	}
	must(h.st.PutSetting(ctx, gateway.BatchSettingKey, gateway.BatchConfig{Enabled: true, Concurrency: 4}))
	h.srv.Gateway.BatchesChanged()
	return h
}

func (h *complianceHarness) upload(who, filename, content string, fields ...string) *httptest.ResponseRecorder {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for i := 0; i < len(fields); i += 2 {
		_ = mw.WriteField(fields[i], fields[i+1])
	}
	fw, _ := mw.CreateFormFile("file", filename)
	_, _ = io.WriteString(fw, content)
	_ = mw.Close()
	r := httptest.NewRequest("POST", "/api/batches", &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	h.as[who](r)
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	return w
}

func batchErrCode(w *httptest.ResponseRecorder) string {
	var e struct{ Error struct{ Code string } }
	_ = json.Unmarshal(w.Body.Bytes(), &e)
	return e.Error.Code
}

func TestCreateBatchInConsoleDB(t *testing.T) {
	h := newBatchConsole(t)
	for _, c := range []struct {
		who, key string
		status   int
		code     string
	}{
		{"admin", "key_x", 201, ""},
		{"owner", "key_x", 201, ""},
		{"creator", "key_x", 201, ""},
		{"peer", "key_x", 400, "key_not_usable"}, // a member, but not their key
		{"outsider", "key_x", 400, "key_not_usable"},
		{"creator", "key_else", 400, "key_not_usable"}, // their key, but no longer a member there
		{"creator", "key_off", 400, "key_disabled"},
		{"creator", "key_ip", 400, "ip_not_allowed"},
		{"creator", "", 400, "key_not_usable"},
		{"viewer", "key_x", 403, "forbidden"},
		{"auditor", "key_x", 403, "forbidden"},
	} {
		w := h.upload(c.who, "q.txt", "a\nb\n", "key_id", c.key, "model", "qwen")
		if w.Code != c.status || batchErrCode(w) != c.code {
			t.Errorf("%s with %s: %d %s", c.who, c.key, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "hash_") || strings.Contains(w.Body.String(), "client_ip") {
			t.Errorf("answer gives too much away: %s", w.Body)
		}
	}
	if w := h.do("admin", "GET", "/api/audit?action=batch.create", ""); !strings.Contains(w.Body.String(), `"total":3`) {
		t.Errorf("audit: %s", w.Body)
	}

	// Rows wider than the header are taken, but counted and named.
	if w := h.upload("creator", "b.csv", "id,q\n1,ok\n2,a,b\n", "key_id", "key_x", "model", "qwen", "header", "true", "prompt_column", "1"); w.Code != 201 ||
		!strings.Contains(w.Body.String(), `"wide":1`) || !strings.Contains(w.Body.String(), `"wide_rows":[3]`) {
		t.Errorf("wide row: %d %s", w.Code, w.Body)
	}
	if w := h.upload("creator", "b.txt", "a,b\n", "key_id", "key_x", "model", "qwen"); !strings.Contains(w.Body.String(), `"wide_rows":[]`) {
		t.Errorf("no wide row: %d %s", w.Code, w.Body)
	}

	// Wrong lines come with their numbers, wrong rows with the row.
	w := h.upload("creator", "b.jsonl", "{}\nno\n", "key_id", "key_x")
	var e struct {
		Error struct {
			Code  string
			Lines []store.BatchError
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || w.Code != 400 || e.Error.Code != "invalid_batch_lines" || len(e.Error.Lines) != 2 || *e.Error.Lines[1].Line != 2 {
		t.Errorf("bad lines: %d %s", w.Code, w.Body)
	}
	if w := h.upload("creator", "b.csv", "q\n\"open\n", "key_id", "key_x", "model", "qwen", "header", "true"); w.Code != 400 || !strings.Contains(w.Body.String(), "第 2 行：") {
		t.Errorf("bad row: %d %s", w.Code, w.Body)
	}
	if w := h.upload("creator", "b.xlsx", "PK", "key_id", "key_x"); batchErrCode(w) != "unsupported_file_type" {
		t.Errorf("xlsx: %d %s", w.Code, w.Body)
	}

	if err := h.st.PutSetting(context.Background(), gateway.BatchSettingKey, gateway.BatchConfig{Concurrency: 4}); err != nil {
		t.Fatal(err)
	}
	h.srv.Gateway.BatchesChanged()
	if w := h.upload("admin", "q.txt", "a\n", "key_id", "key_x", "model", "qwen"); w.Code != 409 {
		t.Errorf("batches are off: %d %s", w.Code, w.Body)
	}
}

// finishedBatch ran "good" and failed "=bad".
func (h *complianceHarness) finishedBatch(t *testing.T) *store.Batch {
	t.Helper()
	ctx := context.Background()
	w := h.upload("creator", "q.csv", "=id,q\n+7,good\n8,=bad\n", "key_id", "key_x", "model", "qwen", "prompt_column", "1", "header", "true")
	var in struct{ Batch struct{ ID string } }
	if err := json.Unmarshal(w.Body.Bytes(), &in); err != nil || w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	b, err := h.st.GetBatch(ctx, in.Batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	out, errs := "file-out-"+b.ID, "file-err-"+b.ID
	if err := h.st.StartBatch(ctx, b, out, errs, 2, time.Now()); err != nil {
		t.Fatal(err)
	}
	b.OutputFileID, b.ErrorFileID = &out, &errs
	answer := "=1+1\n" + strings.Repeat("好", 40_000)
	if err := h.st.SaveBatchResults(ctx, b, true, []store.BatchLine{{No: 1, PromptTokens: 5, CompletionTokens: 3, Cost: 0.5, Content: []byte(
		`{"custom_id":"row-2","response":{"status_code":200,"body":{"choices":[{"message":{"content":` + string(must(json.Marshal(answer))) + `}}],"usage":{"prompt_tokens":5,"completion_tokens":3}}}}` + "\n")}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := h.st.SaveBatchResults(ctx, b, false, []store.BatchLine{{No: 2, Content: []byte(`{"custom_id":"row-3","response":{"status_code":400,"body":{"error":{"message":"@nope"}}}}` + "\n")}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := h.st.EndBatch(ctx, b, "completed", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	return b
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestDownloadBatchDB(t *testing.T) {
	h := newBatchConsole(t)
	b := h.finishedBatch(t)
	path := "/api/batches/" + b.ID
	for who, want := range map[string]int{"admin": 200, "owner": 200, "creator": 200, "peer": 200, "outsider": 404, "viewer": 403, "auditor": 403, "auditor token": 403} {
		for _, file := range []string{"csv", "output", "errors"} {
			if w := h.do(who, "GET", path+"/download?file="+file, ""); w.Code != want {
				t.Errorf("%s downloads %s: %d, want %d", who, file, w.Code, want)
			}
		}
	}
	if w := h.do("admin", "GET", "/api/audit?action=batch.download", ""); !strings.Contains(w.Body.String(), `"total":12`) {
		t.Errorf("audit: %s", w.Body)
	}

	w := h.do("peer", "GET", path+"/download?file=csv", "")
	text, bom := strings.CutPrefix(w.Body.String(), "\xef\xbb\xbf")
	rows, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil || !bom || len(rows) != 3 {
		t.Fatalf("bom %v, %d rows, %v", bom, len(rows), err)
	}
	if got := strings.Join(rows[0], "|"); got != "编号|'=id|问题|回答|状态|输入 Token|输出 Token|错误" {
		t.Errorf("header %s", got)
	}
	good, bad := rows[1], rows[2]
	if good[0] != "row-2" || good[1] != "'+7" || good[2] != "good" || !strings.HasPrefix(good[3], "'=1+1\n好") || good[4] != "成功" || good[5] != "5" || good[6] != "3" {
		t.Errorf("first row %.200q", good)
	}
	if n := len([]rune(good[3])); n > 32_767 || !strings.Contains(good[3], "内容过长") {
		t.Errorf("a cell of %d characters", n)
	}
	if strings.Join(bad, "|") != "row-3|8|'=bad||失败|0|0|'@nope" {
		t.Errorf("second row %q", bad)
	}
	if w := h.do("peer", "GET", path+"/download?file=output", ""); !strings.HasPrefix(w.Body.String(), `{"custom_id":"row-2"`) || !strings.Contains(w.Header().Get("Content-Disposition"), ".jsonl") {
		t.Errorf("output %.100s", w.Body)
	}

	// The detail tells what the caller may do.
	type detail struct {
		Batch struct {
			Files       struct{ CSV, Output, Errors bool }
			Cost        float64
			CanDownload bool   `json:"can_download"`
			CanRetry    bool   `json:"can_retry"`
			RetriedBy   string `json:"retried_by"`
		}
	}
	get := func(who string) (d detail) {
		t.Helper()
		w := h.do(who, "GET", path, "")
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || w.Code != 200 {
			t.Fatal(who, w.Code, w.Body)
		}
		return d
	}
	if d := get("peer").Batch; !d.Files.CSV || !d.Files.Output || !d.Files.Errors || !d.CanDownload || !d.CanRetry || d.Cost != 0.5 {
		t.Errorf("peer sees %+v", d)
	}
	if d := get("auditor").Batch; d.CanDownload || d.CanRetry {
		t.Errorf("auditor sees %+v", d)
	}
	if w := h.do("outsider", "GET", path, ""); w.Code != 404 {
		t.Errorf("outsider: %d", w.Code)
	}

	// Running the failed row again needs a key of one's own in the project.
	for _, c := range []struct {
		who, body, code string
		status          int
	}{
		{"viewer", `{}`, "forbidden", 403},
		{"outsider", `{}`, "not_found", 404},
		{"peer", `{}`, "key_not_usable", 400},
		{"admin", `{"key_id":"key_else"}`, "key_not_usable", 400},
		{"creator", `{}`, "", 201},
		{"admin", `{}`, "batch_already_retried", 409},
	} {
		if w := h.do(c.who, "POST", path+"/retry", c.body); w.Code != c.status || batchErrCode(w) != c.code {
			t.Errorf("%s retries with %s: %d %s", c.who, c.body, w.Code, w.Body)
		}
	}
	if d := get("creator").Batch; d.CanRetry || d.RetriedBy == "" {
		t.Errorf("after running again: %+v", d)
	}

	// Without the questions there is no table, but the raw results are there.
	if _, err := h.st.DB.Exec(context.Background(), `UPDATE batch_files SET expires_at=now() WHERE id=$1`, b.InputFileID); err != nil {
		t.Fatal(err)
	}
	if d := get("creator").Batch; d.Files.CSV || !d.Files.Output {
		t.Errorf("input expired: %+v", d)
	}
	if w := h.do("creator", "GET", path+"/download?file=csv", ""); w.Code != 404 {
		t.Errorf("csv without input: %d", w.Code)
	}
}

// Without one of the result files its requests would be listed as not run, so
// there is no table; the other file can still be downloaded.
func TestBatchResultFileDeletedDB(t *testing.T) {
	h := newBatchConsole(t)
	for _, deleted := range []string{"output", "errors"} {
		b := h.finishedBatch(t)
		id, left := *b.OutputFileID, "errors"
		if deleted == "errors" {
			id, left = *b.ErrorFileID, "output"
		}
		if err := h.st.DeleteBatchFile(context.Background(), b.ProjectID, id); err != nil {
			t.Fatal(err)
		}
		path := "/api/batches/" + b.ID
		var d struct {
			Batch struct{ Files map[string]bool }
		}
		w := h.do("creator", "GET", path, "")
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || d.Batch.Files["csv"] || d.Batch.Files[deleted] || !d.Batch.Files[left] {
			t.Errorf("%s deleted: files %v, %v", deleted, d.Batch.Files, err)
		}
		if w := h.do("creator", "GET", path+"/download?file=csv", ""); w.Code != 404 || batchErrCode(w) != "batch_files_gone" || !strings.Contains(w.Body.String(), "删除") {
			t.Errorf("%s deleted: csv %d %.200s", deleted, w.Code, w.Body)
		}
		if w := h.do("creator", "GET", path+"/download?file="+left, ""); w.Code != 200 {
			t.Errorf("%s deleted: %s %d", deleted, left, w.Code)
		}
	}
}

// A batch without failed requests has no error file, which is no reason to
// withhold the table.
func TestBatchTable(t *testing.T) {
	id, f := "x", &store.BatchFile{}
	for _, c := range []struct {
		name                   string
		b                      store.Batch
		input, output, errFile *store.BatchFile
		want                   bool
	}{
		{"all succeeded", store.Batch{OutputFileID: &id}, f, f, nil, true},
		{"all failed", store.Batch{ErrorFileID: &id}, f, nil, f, true},
		{"both", store.Batch{OutputFileID: &id, ErrorFileID: &id}, f, f, f, true},
		{"output deleted", store.Batch{OutputFileID: &id, ErrorFileID: &id}, f, nil, f, false},
		{"errors deleted", store.Batch{OutputFileID: &id, ErrorFileID: &id}, f, f, nil, false},
		{"input deleted", store.Batch{OutputFileID: &id}, nil, f, nil, false},
		{"no results", store.Batch{}, f, nil, nil, false},
	} {
		if got := batchTable(&c.b, c.input, c.output, c.errFile); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// An upload that outlasts the account's rights creates nothing.
func TestHeldBatchUploadDB(t *testing.T) {
	h := newBatchConsole(t)
	ctx := context.Background()
	disabled := true
	for name, revoke := range map[string]func() error{
		"membership": func() error {
			_, err := h.st.DB.Exec(ctx, `DELETE FROM project_members WHERE user_id = 'usr_creator'`)
			return err
		},
		"account": func() error { return h.st.UpdateUser(ctx, "usr_owner", store.UserChange{Disabled: &disabled}) },
	} {
		who, status := "creator", http.StatusBadRequest
		if name == "account" {
			who, status = "owner", http.StatusUnauthorized
		}
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		_ = mw.WriteField("key_id", "key_x")
		_ = mw.WriteField("model", "qwen")
		fw, _ := mw.CreateFormFile("file", "q.txt")
		sent := b.Len()
		_, _ = io.WriteString(fw, "a\n")
		_ = mw.Close()
		rest := &heldBody{Reader: bytes.NewReader(b.Bytes()[sent:]), then: func() {
			if err := revoke(); err != nil {
				t.Error(err)
			}
		}}
		r := httptest.NewRequest("POST", "/api/batches", io.MultiReader(bytes.NewReader(b.Bytes()[:sent]), rest))
		r.Header.Set("Content-Type", mw.FormDataContentType())
		h.as[who](r)
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	var n int
	if err := h.st.DB.QueryRow(ctx, `SELECT count(*) FROM batches`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d batches, %v", n, err)
	}
}
