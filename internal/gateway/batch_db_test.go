// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// batchHarness is a gateway on a real database in front of a fake upstream.
// Keys: sk-a and sk-a2 in project prj_a, sk-b in prj_b. Model "m".
// RST_FABRIC_TEST_DATABASE_URL=postgres://... go test ./internal/gateway -run Batch
type batchHarness struct {
	t    *testing.T
	st   *store.Store
	g    *Gateway
	mux  *http.ServeMux
	mu   sync.Mutex
	seen []string // prompts the upstream received, in order
	// reply answers a prompt; nil = 200 with the prompt echoed.
	reply func(w http.ResponseWriter, r *http.Request, prompt string)
}

func newBatchHarness(t *testing.T) *batchHarness {
	t.Helper()
	url := os.Getenv("RST_FABRIC_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RST_FABRIC_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"DELETE FROM batches", "DELETE FROM batch_files", "DELETE FROM request_logs", "DELETE FROM usage_daily",
		"DELETE FROM api_keys", "DELETE FROM models", "DELETE FROM projects WHERE id <> 'prj_default'", "DELETE FROM settings"} {
		if _, err := st.DB.Exec(ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}
	h := &batchHarness{t: t, st: st}
	up := httptest.NewServer(http.HandlerFunc(h.upstream))
	t.Cleanup(up.Close)
	m := &store.Model{ID: "mdl_m", Name: "m", Enabled: true, Aliases: []string{}, MaxConcurrency: 4, FallbackModels: []string{"cloud"},
		Upstreams: []store.Upstream{{ID: "ups_m", URL: up.URL + "/v1", UpstreamModel: "m", Weight: 1, Enabled: true, Provider: "openai"}}}
	cloud := &store.Model{ID: "mdl_cloud", Name: "cloud", Enabled: true, Aliases: []string{}, FallbackModels: []string{},
		Upstreams: []store.Upstream{{ID: "ups_cloud", URL: up.URL + "/v1", UpstreamModel: "cloud", Weight: 1, Enabled: true, Provider: "openai"}}}
	for _, m := range []*store.Model{m, cloud} {
		if err := st.CreateModel(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"prj_a", "prj_b"} {
		if err := st.CreateProject(ctx, &store.Project{ID: id, Name: id, BillingMode: "none"}); err != nil {
			t.Fatal(err)
		}
	}
	for name, project := range map[string]string{"a": "prj_a", "a2": "prj_a", "b": "prj_b"} {
		k := &store.APIKey{ID: "key_" + name, Name: name, KeyHash: HashKey("sk-" + name), ProjectID: project, Status: "active",
			Priority: "normal", Models: []string{}, IPAllowlist: []string{}}
		if err := st.CreateKey(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	h.configure(BatchConfig{Enabled: true, Concurrency: 4})
	setVar(t, &batchRetryMin, 20*time.Millisecond)
	setVar(t, &batchRetryMax, 100*time.Millisecond)
	setVar(t, &batchFailMin, 20*time.Millisecond)
	setVar(t, &batchQueueTime, 50*time.Millisecond)
	h.restart()
	return h
}

// setVar changes a package variable for the rest of the test.
func setVar(t *testing.T, p *time.Duration, v time.Duration) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

// restart replaces the gateway process: nothing in memory survives.
func (h *batchHarness) restart() {
	h.g = New(NewCatalog(h.st), NewRecorder(h.st), h.st, time.Second, nil)
	h.mux = http.NewServeMux()
	h.g.Register(h.mux)
}

func (h *batchHarness) configure(c BatchConfig) {
	h.t.Helper()
	if err := h.st.PutSetting(context.Background(), BatchSettingKey, c); err != nil {
		h.t.Fatal(err)
	}
	if h.g != nil {
		h.g.BatchesChanged()
	}
}

func (h *batchHarness) exec(q string, args ...any) {
	h.t.Helper()
	if _, err := h.st.DB.Exec(context.Background(), q, args...); err != nil {
		h.t.Fatal(q, err)
	}
}

func (h *batchHarness) upstream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		return
	}
	var in struct {
		Model    string `json:"model"`
		Messages []struct{ Content string }
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	prompt := in.Messages[0].Content
	h.mu.Lock()
	h.seen = append(h.seen, prompt)
	reply := h.reply
	h.mu.Unlock()
	if reply != nil {
		reply(w, r, prompt)
		return
	}
	echo(w, r, prompt)
}

// echo answers with indented JSON, which must become one output line.
func echo(w http.ResponseWriter, _ *http.Request, prompt string) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, "{\n  \"object\": \"chat.completion\",\n  \"choices\": [{\"message\": {\"content\": %q}}],\n  \"usage\": {\"prompt_tokens\": 5, \"completion_tokens\": 3}\n}", "<"+prompt+">")
}

func (h *batchHarness) setReply(f func(http.ResponseWriter, *http.Request, string)) {
	h.mu.Lock()
	h.reply = f
	h.mu.Unlock()
}

// calls counts how often the upstream received prompt.
func (h *batchHarness) calls(prompt string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, p := range h.seen {
		if p == prompt {
			n++
		}
	}
	return n
}

func (h *batchHarness) do(key, method, path string, body io.Reader, ctype string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, body)
	r.Header.Set("Authorization", "Bearer "+key)
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	return w
}

func (h *batchHarness) upload(key, content string, fields ...string) *httptest.ResponseRecorder {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if len(fields) == 0 {
		fields = []string{"purpose", "batch"}
	}
	for i := 0; i < len(fields); i += 2 {
		_ = mw.WriteField(fields[i], fields[i+1])
	}
	fw, _ := mw.CreateFormFile("file", "input.jsonl")
	_, _ = io.WriteString(fw, content)
	_ = mw.Close()
	return h.do(key, "POST", "/v1/files", &b, mw.FormDataContentType())
}

func decodeBody[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var v T
	if w.Code != status {
		t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	return v
}

func errorCodeOf(w *httptest.ResponseRecorder) string {
	var e struct{ Error struct{ Code string } }
	_ = json.Unmarshal(w.Body.Bytes(), &e)
	return e.Error.Code
}

func chatLine(id string) string {
	return fmt.Sprintf(`{"custom_id":%q,"method":"POST","url":"/v1/chat/completions","body":{"model":"m","messages":[{"role":"user","content":%q}]}}`, id, id)
}

func chatLines(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(chatLine(fmt.Sprintf("r%d", i)) + "\n")
	}
	return b.String()
}

// submit uploads content and creates a batch for it.
func (h *batchHarness) submit(key, content string) batchObject {
	h.t.Helper()
	f := decodeBody[fileObject](h.t, h.upload(key, content), 200)
	return decodeBody[batchObject](h.t, h.do(key, "POST", "/v1/batches",
		strings.NewReader(`{"input_file_id":"`+f.ID+`","endpoint":"/v1/chat/completions","completion_window":"24h","metadata":{"job":"night"}}`), "application/json"), 200)
}

func (h *batchHarness) batch(key, id string) batchObject {
	h.t.Helper()
	return decodeBody[batchObject](h.t, h.do(key, "GET", "/v1/batches/"+id, nil, ""), 200)
}

func (h *batchHarness) waitFor(what string, ok func() bool) {
	h.t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	h.t.Fatalf("timed out waiting for %s", what)
}

func (h *batchHarness) waitStatus(id, status string) batchObject {
	h.t.Helper()
	var b batchObject
	h.waitFor("status "+status, func() bool { b = h.batch("sk-a", id); return b.Status == status })
	return b
}

// resultsOf downloads a result file as custom_id -> line.
func (h *batchHarness) resultsOf(file *string) map[string]batchResult {
	h.t.Helper()
	out := map[string]batchResult{}
	if file == nil {
		return out
	}
	w := h.do("sk-a", "GET", "/v1/files/"+*file+"/content", nil, "")
	if w.Code != 200 || w.Header().Get("Content-Length") != fmt.Sprint(w.Body.Len()) {
		h.t.Fatalf("download: %d, %s bytes announced, %d sent", w.Code, w.Header().Get("Content-Length"), w.Body.Len())
	}
	for _, l := range strings.Split(strings.TrimSuffix(w.Body.String(), "\n"), "\n") {
		var r batchResult
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			h.t.Fatalf("output line %q: %v", l, err)
		}
		if _, dup := out[r.CustomID]; dup {
			h.t.Fatalf("custom_id %s twice", r.CustomID)
		}
		out[r.CustomID] = r
	}
	return out
}

func (h *batchHarness) start() (stop func()) {
	stop = h.g.StartBatches(context.Background())
	h.t.Cleanup(stop)
	return stop
}

func TestBatchLifecycleDB(t *testing.T) {
	h := newBatchHarness(t)
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		if p == "bad" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"nope","code":"bad_param"}}`))
			return
		}
		echo(w, r, p)
	})
	// Byte order mark, blank lines, CRLF, no final line break: kept as is.
	content := "\xef\xbb\xbf" + chatLine("one") + "\r\n\n" + chatLine("bad") + "\n   \n" + chatLine("two") + "\n\n"
	f := decodeBody[fileObject](t, h.upload("sk-a", content), 200)
	if f.Object != "file" || f.Purpose != "batch" || f.Status != "processed" || f.Filename != "input.jsonl" || f.Bytes != int64(len(content)) ||
		f.ExpiresAt-f.CreatedAt != 30*24*3600 || !strings.HasPrefix(f.ID, "file-") {
		t.Fatalf("file %+v", f)
	}
	if w := h.do("sk-a", "GET", "/v1/files/"+f.ID+"/content", nil, ""); w.Body.String() != content {
		t.Fatalf("content changed: %q", w.Body)
	}

	b := decodeBody[batchObject](t, h.do("sk-a", "POST", "/v1/batches",
		strings.NewReader(`{"input_file_id":"`+f.ID+`","endpoint":"/v1/chat/completions","completion_window":"24h","metadata":{"job":"night"}}`), "application/json"), 200)
	if b.Object != "batch" || b.Status != "validating" || b.ExpiresAt-b.CreatedAt != 86400 || b.Metadata["job"] != "night" || b.OutputFileID != nil {
		t.Fatalf("batch %+v", b)
	}
	// The input of a running batch cannot be deleted.
	if w := h.do("sk-a", "DELETE", "/v1/files/"+f.ID, nil, ""); w.Code != 400 || errorCodeOf(w) != "file_in_use" {
		t.Fatalf("delete input: %d %s", w.Code, w.Body)
	}

	recCtx, stopRec := context.WithCancel(context.Background())
	recDone := make(chan struct{})
	go func() { h.g.Recorder.Run(recCtx); close(recDone) }()
	stop := h.start()
	b = h.waitStatus(b.ID, "completed")
	if b.RequestCounts != (batchCounts{3, 2, 1}) || b.InProgressAt == nil || b.FinalizingAt == nil || b.CompletedAt == nil || b.Errors != nil {
		t.Fatalf("completed %+v", b)
	}
	out, errs := h.resultsOf(b.OutputFileID), h.resultsOf(b.ErrorFileID)
	if len(out) != 2 || len(errs) != 1 || out["one"].Response.StatusCode != 200 || out["one"].Error != nil || out["one"].Response.RequestID == "" ||
		!strings.Contains(string(out["two"].Response.Body), `"<two>"`) || !strings.HasPrefix(out["one"].ID, "batch_req_") {
		t.Fatalf("output %+v errors %+v", out, errs)
	}
	if e := errs["bad"]; e.Response.StatusCode != 400 || !strings.Contains(string(e.Response.Body), "bad_param") {
		t.Fatalf("error line %+v", e)
	}
	// Metered like any request of the key.
	stop()
	stopRec()
	<-recDone
	var logs, tokens int
	if err := h.st.DB.QueryRow(context.Background(), `SELECT count(*), sum(prompt_tokens+completion_tokens) FROM request_logs WHERE key_id='key_a' AND project_id='prj_a'`).Scan(&logs, &tokens); err != nil || logs != 3 || tokens != 16 {
		t.Fatalf("logs %d tokens %d %v", logs, tokens, err)
	}

	// Files: filter, then delete with content.
	l := decodeBody[listObject[fileObject]](t, h.do("sk-a", "GET", "/v1/files?purpose=batch_output", nil, ""), 200)
	if len(l.Data) != 2 || l.HasMore || l.Object != "list" {
		t.Fatalf("files %+v", l)
	}
	if w := h.do("sk-a", "DELETE", "/v1/files/"+f.ID, nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"deleted":true`) {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	var left int
	_ = h.st.DB.QueryRow(context.Background(), `SELECT count(*) FROM batch_file_lines WHERE file_id=$1`, f.ID).Scan(&left)
	if left != 0 {
		t.Fatalf("%d lines left after deletion", left)
	}
	if w := h.do("sk-a", "POST", "/v1/batches/"+b.ID+"/cancel", nil, ""); w.Code != 400 || errorCodeOf(w) != "batch_not_cancellable" {
		t.Fatalf("cancel completed: %d %s", w.Code, w.Body)
	}
}

func TestBatchValidationDB(t *testing.T) {
	h := newBatchHarness(t)
	h.start()
	content := strings.Join([]string{
		chatLine("a"),
		`{not json`,
		chatLine("a"),
		`{"method":"POST","url":"/v1/chat/completions","body":{"model":"m"}}`,
		strings.Replace(chatLine("c"), `"POST"`, `"GET"`, 1),
		strings.Replace(chatLine("d"), "/v1/chat/completions", "/v1/embeddings", 1),
		`{"custom_id":"e","method":"POST","url":"/v1/chat/completions","body":{}}`,
		`{"custom_id":"f","method":"POST","url":"/v1/chat/completions","body":{"model":"m","stream":true}}`,
		`{"custom_id":"g","method":"POST","url":"/v1/chat/completions"}`,
	}, "\n")
	b := h.waitStatus(h.submit("sk-a", content).ID, "failed")
	want := map[int]string{2: "invalid_json_line", 3: "duplicate_custom_id", 4: "missing_required_parameter", 5: "invalid_method",
		6: "mismatched_endpoint", 7: "missing_required_parameter", 8: "unsupported_parameter", 9: "missing_required_parameter"}
	if b.Errors == nil || b.Errors.Object != "list" || len(b.Errors.Data) != len(want) || b.FailedAt == nil || b.OutputFileID != nil {
		t.Fatalf("%+v", b)
	}
	for _, e := range b.Errors.Data {
		if want[*e.Line] != e.Code {
			t.Errorf("line %d: %s, want %s", *e.Line, e.Code, want[*e.Line])
		}
	}
	if len(h.seen) != 0 {
		t.Errorf("an invalid batch reached the model: %v", h.seen)
	}

	for name, c := range map[string]struct {
		w    *httptest.ResponseRecorder
		code string
	}{
		"purpose":       {h.upload("sk-a", chatLine("a"), "purpose", "fine-tune"), "invalid_purpose"},
		"no purpose":    {h.upload("sk-a", chatLine("a"), "x", "y"), "invalid_purpose"},
		"empty":         {h.upload("sk-a", "\n \n"), "empty_file"},
		"lines":         {h.upload("sk-a", strings.Repeat("{}\n", maxBatchFileLines+1)), "too_many_lines"},
		"long line":     {h.upload("sk-a", strings.Repeat("x", maxBatchLineBytes+1)), "line_too_long"},
		"expires_after": {h.upload("sk-a", chatLine("a"), "purpose", "batch", "expires_after[anchor]", "created_at", "expires_after[seconds]", "60"), "invalid_expires_after"},
		"endpoint":      {h.do("sk-a", "POST", "/v1/batches", strings.NewReader(`{"input_file_id":"x","endpoint":"/v1/rerank","completion_window":"24h"}`), ""), "invalid_endpoint"},
		"window":        {h.do("sk-a", "POST", "/v1/batches", strings.NewReader(`{"input_file_id":"x","endpoint":"/v1/embeddings","completion_window":"1h"}`), ""), "invalid_completion_window"},
	} {
		if c.w.Code != 400 || errorCodeOf(c.w) != c.code {
			t.Errorf("%s: %d %s", name, c.w.Code, c.w.Body)
		}
	}
	// Rejected uploads leave nothing behind.
	var n int
	_ = h.st.DB.QueryRow(context.Background(), `SELECT count(*) FROM batch_files`).Scan(&n)
	if n != 1 {
		t.Errorf("%d files stored, want only the first", n)
	}
	f := decodeBody[fileObject](t, h.upload("sk-a", chatLine("a"), "purpose", "batch", "expires_after[anchor]", "created_at", "expires_after[seconds]", "7200"), 200)
	if f.ExpiresAt-f.CreatedAt != 7200 {
		t.Errorf("expires_after ignored: %+v", f)
	}
}

// A killed worker leaves finished lines alone and repeats only what was in
// flight; a graceful stop saves what finishes while it waits.
func TestBatchResumeDB(t *testing.T) {
	h := newBatchHarness(t)
	release := make(chan struct{})
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		if p == "r5" { // hangs until released or aborted
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		echo(w, r, p)
	})
	id := h.submit("sk-a", chatLines(12)).ID
	ctx, kill := context.WithCancel(context.Background())
	h.g.StartBatches(ctx)
	h.waitFor("all lines but r5", func() bool { return h.batch("sk-a", id).RequestCounts.Completed == 11 })
	kill()

	h.restart()
	stop := h.start()
	h.waitFor("r5 to run again", func() bool { return h.calls("r5") == 2 })
	go func() { time.Sleep(200 * time.Millisecond); close(release) }()
	stop() // r5 finishes during the stop and must be saved
	if b := h.batch("sk-a", id); b.RequestCounts.Completed != 12 {
		t.Fatalf("result lost on shutdown: %+v", b.RequestCounts)
	}

	h.restart()
	h.start()
	b := h.waitStatus(id, "completed")
	if out := h.resultsOf(b.OutputFileID); len(out) != 12 || b.RequestCounts != (batchCounts{12, 12, 0}) || b.ErrorFileID != nil {
		t.Fatalf("%d lines, %+v", len(out), b)
	}
	for i := range 12 {
		p, want := fmt.Sprintf("r%d", i), 1
		if i == 5 {
			want = 2
		}
		if n := h.calls(p); n != want {
			t.Errorf("%s ran %d times, want %d", p, n, want)
		}
	}
}

func TestBatchCancelDB(t *testing.T) {
	h := newBatchHarness(t)
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		if p != "r0" {
			<-r.Context().Done() // aborted by the cancel
			return
		}
		echo(w, r, p)
	})
	h.start()
	id := h.submit("sk-a", chatLines(6)).ID
	h.waitFor("the first line", func() bool { return h.batch("sk-a", id).RequestCounts.Completed == 1 && h.calls("r1") == 1 })
	b := decodeBody[batchObject](t, h.do("sk-a2", "POST", "/v1/batches/"+id+"/cancel", nil, ""), 200)
	if b.Status != "cancelling" || b.CancellingAt == nil {
		t.Fatalf("%+v", b)
	}
	start := time.Now()
	b = h.waitStatus(id, "cancelled")
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("cancel took %s", d)
	}
	out, errs := h.resultsOf(b.OutputFileID), h.resultsOf(b.ErrorFileID)
	if len(out) != 1 || len(errs) != 5 || errs["r3"].Response != nil || errs["r3"].Error.Code != "batch_cancelled" || b.RequestCounts != (batchCounts{6, 1, 5}) {
		t.Fatalf("out %v errs %v %+v", out, errs, b)
	}
	if w := h.do("sk-a", "POST", "/v1/batches/"+id+"/cancel", nil, ""); w.Code != 200 {
		t.Errorf("cancelling twice: %d %s", w.Code, w.Body)
	}
}

func TestBatchExpiryDB(t *testing.T) {
	h := newBatchHarness(t)
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		if p != "r0" {
			w.WriteHeader(503)
			return
		}
		echo(w, r, p)
	})
	id := h.submit("sk-a", chatLines(3)).ID
	late := h.submit("sk-a", chatLines(2)).ID // its window ends before the worker gets to it
	h.exec(`UPDATE batches SET expires_at = now() + interval '1500 milliseconds' WHERE id=$1`, id)
	h.exec(`UPDATE batches SET expires_at = now() - interval '1 second' WHERE id=$1`, late)
	h.start()
	b := h.waitStatus(id, "expired")
	out, errs := h.resultsOf(b.OutputFileID), h.resultsOf(b.ErrorFileID)
	if len(out) != 1 || len(errs) != 2 || errs["r2"].Error.Code != "batch_expired" || b.ExpiredAt == nil || b.RequestCounts != (batchCounts{3, 1, 2}) {
		t.Fatalf("out %v errs %v %+v", out, errs, b)
	}
	if b := h.waitStatus(late, "expired"); b.OutputFileID != nil {
		t.Errorf("%+v", b)
	}
}

func TestBatchProjectIsolationDB(t *testing.T) {
	h := newBatchHarness(t)
	b := h.submit("sk-a", chatLine("secret"))
	for _, c := range [][2]string{{"GET", "/v1/files/" + b.InputFileID}, {"DELETE", "/v1/files/" + b.InputFileID}, {"GET", "/v1/files/" + b.InputFileID + "/content"},
		{"GET", "/v1/batches/" + b.ID}, {"POST", "/v1/batches/" + b.ID + "/cancel"}, {"GET", "/v1/batches?after=" + b.ID}, {"GET", "/v1/files?after=" + b.InputFileID}} {
		if w := h.do("sk-b", c[0], c[1], nil, ""); w.Code != 404 || strings.Contains(w.Body.String(), "secret") {
			t.Errorf("other project %s %s: %d %s", c[0], c[1], w.Code, w.Body)
		}
	}
	if w := h.do("sk-b", "POST", "/v1/batches", strings.NewReader(`{"input_file_id":"`+b.InputFileID+`","endpoint":"/v1/chat/completions","completion_window":"24h"}`), ""); w.Code != 404 {
		t.Errorf("batch over another project's file: %d %s", w.Code, w.Body)
	}
	for _, p := range []string{"/v1/files", "/v1/batches"} {
		if l := decodeBody[listObject[map[string]any]](t, h.do("sk-b", "GET", p, nil, ""), 200); len(l.Data) != 0 || l.FirstID != nil {
			t.Errorf("%s of another project: %+v", p, l)
		}
		if l := decodeBody[listObject[map[string]any]](t, h.do("sk-a2", "GET", p, nil, ""), 200); len(l.Data) != 1 {
			t.Errorf("%s with another key of the project: %+v", p, l)
		}
	}

	// Cursor pagination walks every batch once.
	for range 4 {
		h.submit("sk-a", chatLine("x"))
	}
	seen, after := map[string]bool{}, ""
	for page := 0; ; page++ {
		l := decodeBody[listObject[batchObject]](t, h.do("sk-a", "GET", "/v1/batches?limit=2&after="+after, nil, ""), 200)
		for _, b := range l.Data {
			seen[b.ID] = true
		}
		if !l.HasMore {
			if page != 2 {
				t.Errorf("%d pages", page+1)
			}
			break
		}
		after = *l.LastID
	}
	if len(seen) != 5 {
		t.Errorf("paged over %d batches, want 5", len(seen))
	}

	// A used-up quota still allows fetching results; a disabled key does not.
	h.exec(`UPDATE api_keys SET token_quota=1, tokens_used=1 WHERE id='key_a'`)
	h.g.Catalog.Invalidate()
	if w := h.do("sk-a", "GET", "/v1/files/"+b.InputFileID+"/content", nil, ""); w.Code != 200 {
		t.Errorf("quota exhausted: %d %s", w.Code, w.Body)
	}
	h.exec(`UPDATE api_keys SET status='disabled' WHERE id='key_a'`)
	h.g.Catalog.Invalidate()
	if w := h.do("sk-a", "GET", "/v1/batches", nil, ""); w.Code != 401 || errorCodeOf(w) != "key_disabled" {
		t.Errorf("disabled key: %d %s", w.Code, w.Body)
	}
	// Off means off: like a path the gateway does not serve.
	h.configure(BatchConfig{Concurrency: 1})
	if w := h.do("sk-a2", "GET", "/v1/batches", nil, ""); w.Code != 404 || errorCodeOf(w) != "endpoint_not_found" {
		t.Errorf("disabled feature: %d %s", w.Code, w.Body)
	}
}

// A busy or failing model is waited for without falling back to another
// model, and the batch has its own count of the key's limits.
func TestBatchWaitsForModelDB(t *testing.T) {
	h := newBatchHarness(t)
	h.exec(`UPDATE api_keys SET max_concurrency=1 WHERE id='key_a'`)
	down := time.Now().Add(700 * time.Millisecond)
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		if time.Now().Before(down) {
			w.WriteHeader(503)
			return
		}
		time.Sleep(50 * time.Millisecond)
		echo(w, r, p)
	})
	// The interactive side of the key is at its limit all the while.
	if d := h.g.Limiter.Acquire("key_a", 0, 0, 1, time.Now()); d != DenyNone {
		t.Fatal(d)
	}
	h.start()
	b := h.waitStatus(h.submit("sk-a", chatLines(5)).ID, "completed")
	if b.RequestCounts != (batchCounts{5, 5, 0}) {
		t.Fatalf("%+v", b.RequestCounts)
	}
	for len(h.g.Recorder.ch) > 0 {
		if l := <-h.g.Recorder.ch; l.Model != "m" || l.RouteNote != nil {
			t.Errorf("batch line left its model: %s %v", l.Model, l.RouteNote)
		}
	}
}

func TestBatchKeyRevokedDB(t *testing.T) {
	for _, c := range []struct{ name, sql, code string }{
		{"disabled", `UPDATE api_keys SET status='disabled' WHERE id='key_a'`, "key_disabled"},
		{"deleted", `DELETE FROM api_keys WHERE id='key_a'`, "invalid_api_key"},
		{"quota", `UPDATE api_keys SET token_quota=1, tokens_used=1 WHERE id='key_a'`, "insufficient_quota"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newBatchHarness(t)
			id := h.submit("sk-a", chatLines(3)).ID
			h.exec(c.sql)
			h.start()
			var b batchObject
			h.waitFor("the end", func() bool { b = h.batch("sk-a2", id); return b.Status == "completed" })
			w := h.do("sk-a2", "GET", "/v1/files/"+*b.ErrorFileID+"/content", nil, "")
			if b.RequestCounts != (batchCounts{3, 0, 3}) || strings.Count(w.Body.String(), `"code":"`+c.code) != 3 || len(h.seen) != 0 {
				t.Fatalf("%+v %s", b.RequestCounts, w.Body)
			}
		})
	}
}

// Outside the daily window batches are validated but no line runs.
func TestBatchWindowDB(t *testing.T) {
	h := newBatchHarness(t)
	now := time.Now()
	h.configure(BatchConfig{Enabled: true, Concurrency: 1, WindowStart: now.Add(2 * time.Hour).Format("15:04"), WindowEnd: now.Add(3 * time.Hour).Format("15:04")})
	h.start()
	id := h.submit("sk-a", chatLines(2)).ID
	h.waitStatus(id, "in_progress")
	time.Sleep(300 * time.Millisecond)
	if len(h.seen) != 0 {
		t.Fatalf("ran outside the window: %v", h.seen)
	}
	h.configure(BatchConfig{Enabled: true, Concurrency: 1})
	h.waitStatus(id, "completed")
}

func TestBatchStorageAndSweepDB(t *testing.T) {
	h := newBatchHarness(t)
	ctx := context.Background()
	b := h.submit("sk-a", chatLine("a"))
	full := &store.BatchFile{ID: "file-full", ProjectID: "prj_a", KeyID: "key_a", Purpose: "batch", Filename: "f", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	if err := h.st.CreateBatchFile(ctx, full); err != nil {
		t.Fatal(err)
	}
	if err := h.st.AppendBatchLines(ctx, full, []store.BatchLine{{No: 1, Content: []byte("{}\n")}}, int64(len(chatLine("a")))+2); !errors.Is(err, store.ErrBatchStorageFull) {
		t.Fatalf("over the project's storage: %v", err)
	}

	old := decodeBody[fileObject](t, h.upload("sk-a", chatLine("old")), 200)
	h.exec(`UPDATE batch_files SET expires_at = now() - interval '1 second' WHERE status='processed'`)
	h.exec(`UPDATE batch_files SET created_at = now() - interval '3 hours' WHERE id='file-full'`)
	if w := h.do("sk-a", "GET", "/v1/files/"+old.ID, nil, ""); w.Code != 404 {
		t.Errorf("expired file still served: %d", w.Code)
	}
	sweep := func(want int) {
		t.Helper()
		if n, err := h.st.SweepBatches(ctx, time.Now(), time.Now().Add(-2*time.Hour)); err != nil || n != want {
			t.Fatalf("swept %d (%v), want %d", n, err, want)
		}
	}
	sweep(2) // the expired file and the abandoned upload; not the running batch's input
	h.exec(`UPDATE batches SET status='completed' WHERE id=$1`, b.ID)
	sweep(1)
	h.submit("sk-b", chatLine("b"))
	h.exec(`DELETE FROM api_keys WHERE project_id='prj_b'`)
	h.exec(`DELETE FROM projects WHERE id='prj_b'`)
	sweep(1)
	var n int
	_ = h.st.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM batch_file_lines) + (SELECT count(*) FROM batches WHERE project_id='prj_b')`).Scan(&n)
	if n != 0 {
		t.Errorf("%d rows left", n)
	}
}
