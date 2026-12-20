// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func (h *batchHarness) key(id string) *store.APIKey {
	h.t.Helper()
	k, err := h.st.GetKey(context.Background(), id, store.PeriodAt(time.Now()))
	if err != nil {
		h.t.Fatal(err)
	}
	return k
}

func (h *batchHarness) stored(id string) *store.Batch {
	h.t.Helper()
	b, err := h.st.GetBatch(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return b
}

func (h *batchHarness) rows(b *store.Batch) (out []BatchRow) {
	h.t.Helper()
	if err := h.g.EachBatchRow(context.Background(), b, func(r BatchRow) error { out = append(out, r); return nil }); err != nil {
		h.t.Fatal(err)
	}
	return out
}

func (h *batchHarness) count(q string) (n int) {
	h.t.Helper()
	if err := h.st.DB.QueryRow(context.Background(), q).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// From a spreadsheet to its results, and the failed rows once more.
func TestConsoleBatchDB(t *testing.T) {
	h := newBatchHarness(t)
	ctx := context.Background()
	down := true
	h.setReply(func(w http.ResponseWriter, r *http.Request, p string) {
		if down && p != "good" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"nope"}}`))
			return
		}
		echo(w, r, p)
	})
	out, err := h.g.CreateConsoleBatch(ctx, NewBatch{Key: h.key("key_a"), ClientIP: "10.0.0.1", Filename: "ask.csv", Format: "csv", Model: "m",
		PromptColumn: 1, Header: true}, strings.NewReader("id,q\n7,good\n8,bad\n9,worse\n"))
	if err != nil || out.Lines != 3 || len(out.Errors) != 0 {
		t.Fatal(out, err)
	}
	h.start()
	h.waitStatus(out.Batch.ID, "completed")
	b := h.stored(out.Batch.ID)
	if b.Completed != 1 || b.Failed != 2 || b.PromptTokens != 5 || b.CompletionTokens != 3 || b.InputFilename != "ask.csv" {
		t.Fatalf("batch %+v", b)
	}
	if rows := h.rows(b); len(rows) != 3 ||
		rows[0].ID != "row-2" || rows[0].Question != "good" || rows[0].Answer != "<good>" || rows[0].Status != "completed" || rows[0].PromptTokens != 5 || !slices.Equal(rows[0].Columns, []string{"7"}) ||
		rows[1].ID != "row-3" || rows[1].Status != "failed" || rows[1].Error != "nope" || rows[1].Answer != "" || !slices.Equal(rows[1].Columns, []string{"8"}) {
		t.Fatalf("rows %+v", rows)
	}

	// A result file deleted while the table is being written ends it with an
	// error: the rest would look as if never run.
	gone := *b
	gone.OutputFileID = new(string)
	if err := h.g.EachBatchRow(ctx, &gone, func(BatchRow) error { return nil }); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("table without the output file: %v", err)
	}

	down = false
	again, err := h.g.RetryBatch(ctx, b, h.key("key_a2"), "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.g.RetryBatch(ctx, b, h.key("key_a2"), "10.0.0.1"); !errors.Is(err, store.ErrBatchRetried) {
		t.Errorf("run again twice: %v", err)
	}
	h.waitStatus(again.ID, "completed")
	n := h.stored(again.ID)
	if n.Total != 2 || n.Completed != 2 || n.RetryOf == nil || *n.RetryOf != b.ID || n.KeyID != "key_a2" || !slices.Equal(n.Columns, []string{"id"}) {
		t.Fatalf("second batch %+v", n)
	}
	if rows := h.rows(n); len(rows) != 2 || rows[0].ID != "row-3" || rows[0].Answer != "<bad>" || !slices.Equal(rows[1].Columns, []string{"9"}) {
		t.Fatalf("second rows %+v", rows)
	}
	if h.calls("good") != 1 {
		t.Error("a row that had succeeded ran again")
	}
	if _, err := h.g.RetryBatch(ctx, n, h.key("key_a"), ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("nothing failed: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM batch_files f WHERE f.bytes <> (SELECT COALESCE(sum(octet_length(content)), 0) FROM batch_file_lines WHERE file_id=f.id)
		OR f.lines <> (SELECT count(*) FROM batch_file_lines WHERE file_id=f.id)`); n != 0 {
		t.Errorf("%d files with a wrong size", n)
	}
}

// A cancelled batch runs its remaining lines in the new one.
func TestRetryCancelledBatchDB(t *testing.T) {
	h := newBatchHarness(t)
	h.configure(BatchConfig{Enabled: true, Concurrency: 1, WindowStart: time.Now().Add(2 * time.Hour).Format("15:04"), WindowEnd: time.Now().Add(3 * time.Hour).Format("15:04")})
	h.start()
	b := h.submit("sk-a", chatLines(3))
	h.waitStatus(b.ID, "in_progress")
	if p, err := h.g.BatchProgress(context.Background(), h.stored(b.ID), time.Now()); err != nil || p.Waiting != WaitWindow || p.Left != 0 {
		t.Errorf("outside the window: %+v %v", p, err)
	}
	h.do("sk-a", "POST", "/v1/batches/"+b.ID+"/cancel", nil, "")
	h.waitStatus(b.ID, "cancelled")
	if rows := h.rows(h.stored(b.ID)); len(rows) != 3 || rows[2].Status != "not_run" || rows[2].ID != "r2" {
		t.Errorf("rows %+v", rows)
	}
	h.configure(BatchConfig{Enabled: true, Concurrency: 4})
	again, err := h.g.RetryBatch(context.Background(), h.stored(b.ID), h.key("key_a"), "")
	if err != nil {
		t.Fatal(err)
	}
	if b := h.waitStatus(again.ID, "completed"); b.RequestCounts != (batchCounts{3, 3, 0}) {
		t.Errorf("%+v", b.RequestCounts)
	}
}

// What is wrong is reported at once and leaves no file behind.
func TestConsoleBatchRejectedDB(t *testing.T) {
	h := newBatchHarness(t)
	h.exec(`UPDATE api_keys SET models='{m}' WHERE id='key_a'`)
	ctx := context.Background()
	create := func(format, model, content string) (*CreatedBatch, string) {
		t.Helper()
		out, err := h.g.CreateConsoleBatch(ctx, NewBatch{Key: h.key("key_a"), Filename: "f." + format, Format: format, Model: model, Header: true}, strings.NewReader(content))
		var rejected *BatchRejected
		if err != nil && !errors.As(err, &rejected) {
			t.Fatal(err)
		}
		if rejected != nil {
			return nil, rejected.Code
		}
		return out, ""
	}
	for _, c := range []struct{ format, model, content, code string }{
		{"csv", "cloud", "q\na\n", "model_not_allowed"},
		{"csv", "nope", "q\na\n", "model_not_found"},
		{"csv", "m", "q\n\n", "empty_file"},
		{"csv", "m", "q\n\"a\n", "invalid_csv"},
		{"jsonl", "", "\n", "empty_file"},
	} {
		if _, code := create(c.format, c.model, c.content); code != c.code {
			t.Errorf("%+v: %s", c, code)
		}
	}
	out, _ := create("jsonl", "", chatLine("a")+"\n{oops\n"+strings.Replace(chatLine("b"), `"m"`, `"cloud"`, 1)+"\n"+chatLine("a")+"\n")
	var got []string
	for _, e := range out.Errors {
		got = append(got, e.Code)
	}
	if out.Batch != nil || !slices.Equal(got, []string{"invalid_json_line", "model_not_allowed", "duplicate_custom_id"}) || *out.Errors[1].Line != 3 {
		t.Errorf("errors %v of %+v", got, out)
	}
	// The same storage limit as on /v1.
	h.exec(`INSERT INTO batch_files (id, project_id, key_id, purpose, filename, bytes, created_at, expires_at) VALUES ('file-big', 'prj_a', 'key_a', 'batch', 'big', $1, now(), now())`, int64(maxBatchProjectBytes))
	if _, code := create("txt", "m", "a\n"); code != codeStorageFull {
		t.Errorf("full storage: %s", code)
	}
	h.exec(`DELETE FROM batch_files WHERE id='file-big'`)
	if n := h.count(`SELECT count(*) FROM batch_files`); n != 0 {
		t.Errorf("%d files left behind", n)
	}
	// And the same upload slots.
	for range maxProjectUploads {
		done, _ := h.g.uploadSlot("prj_a")
		defer done()
	}
	if _, code := create("txt", "m", "a\n"); code != "rate_limit_concurrency" {
		t.Errorf("no free slot: %s", code)
	}
}

// An embeddings file runs as one, without being told.
func TestConsoleBatchEndpointDB(t *testing.T) {
	h := newBatchHarness(t)
	out, err := h.g.CreateConsoleBatch(context.Background(), NewBatch{Key: h.key("key_a"), Filename: "e.jsonl", Format: "jsonl"},
		strings.NewReader(`{"custom_id":"a","method":"POST","url":"/v1/embeddings","body":{"model":"m","input":["x","y"]}}`))
	if err != nil || len(out.Errors) > 0 || out.Batch.Endpoint != "/v1/embeddings" {
		t.Fatal(out, err)
	}
	if rows := h.rows(out.Batch); rows[0].Question != "x\ny" || rows[0].Status != "not_run" {
		t.Errorf("%+v", rows)
	}
}

// While the model's server is down the batch says so, and no longer once it is back.
func TestBatchSaysWhyItWaitsDB(t *testing.T) {
	h := newBatchHarness(t)
	h.exec(`UPDATE model_upstreams SET url='http://127.0.0.1:1/v1'`)
	h.start()
	b := h.submit("sk-a", chatLines(3))
	waiting := func() string {
		p, err := h.g.BatchProgress(context.Background(), h.stored(b.ID), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return p.Waiting
	}
	h.waitFor("the reason", func() bool { return waiting() == WaitModelDown })
	h.configure(BatchConfig{Concurrency: 4})
	if r := waiting(); r != WaitDisabled {
		t.Errorf("switched off: %q", r)
	}
}
