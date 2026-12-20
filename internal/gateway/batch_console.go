// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Batches created in the console instead of through /v1. They become ordinary
// batches of an API key the user may use, with the same limits.

// BatchRejected is a file or batch that was not accepted. Line is the line or
// row it is about, 0 = none.
type BatchRejected struct {
	Status int
	Code   string
	Msg    string
	Line   int
}

func (e *BatchRejected) Error() string { return e.Code + ": " + e.Msg }

// NewBatch describes a file uploaded in the console.
type NewBatch struct {
	Key      *store.APIKey
	ClientIP string
	Filename string
	// Format is jsonl, csv or txt. The rest is for csv and txt only.
	Format        string
	Model, System string
	PromptColumn  int  // csv: from 0
	Header        bool // csv: the first row holds the column names
	// Confirm, if set, has the last word once the file has been received.
	Confirm func() error
}

// CreatedBatch is the result of CreateConsoleBatch: a batch, or what is wrong
// with the lines of the file.
type CreatedBatch struct {
	Batch    *store.Batch
	Lines    int
	Skipped  int   // rows without a prompt
	Wide     int   // rows with more cells than the first one, whose prompt may be cut
	WideRows []int // the first of them
	Errors   []store.BatchError
}

// BatchKeyDenial returns why a batch cannot run under k for a caller at ip:
// "", "key_disabled", "key_expired", "ip_not_allowed" or "insufficient_quota".
func (g *Gateway) BatchKeyDenial(k *store.APIKey, ip string) string {
	_, _, code, _ := g.keyDenial(k, ip, time.Now())
	return code
}

// batchModel checks that k may use a model; code is "" if it may.
func (g *Gateway) batchModel(ctx context.Context, k *store.APIKey, name string) (code, msg string, err error) {
	m, err := g.Catalog.Model(ctx, name)
	switch {
	case err != nil:
		return "", "", err
	case m == nil:
		return "model_not_found", fmt.Sprintf("model %q does not exist", truncate(name, 100)), nil
	case !modelAllowed(k, name, m):
		return "model_not_allowed", fmt.Sprintf("this API key cannot access model %q", name), nil
	}
	return "", "", nil
}

// CreateConsoleBatch stores the file, checks it and queues a batch. The error
// is a *BatchRejected if the file or the moment is at fault.
func (g *Gateway) CreateConsoleBatch(ctx context.Context, in NewBatch, src io.Reader) (*CreatedBatch, error) {
	out, err := g.createConsoleBatch(ctx, in, src)
	return out, batchRejected(err)
}

func (g *Gateway) createConsoleBatch(ctx context.Context, in NewBatch, src io.Reader) (*CreatedBatch, error) {
	done, busy := g.uploadSlot(in.Key.ProjectID)
	if busy != "" {
		return nil, &uploadError{status: http.StatusTooManyRequests, code: "rate_limit_concurrency", msg: busy}
	}
	defer done()
	var conv *batchConverter
	if in.Format != "jsonl" {
		code, msg, err := g.batchModel(ctx, in.Key, in.Model)
		if err != nil {
			return nil, err
		}
		if code != "" {
			return nil, badUpload(code, msg)
		}
		conv = &batchConverter{text: newTextReader(src), model: in.Model, system: in.System, prompt: in.PromptColumn, header: in.Header}
		if in.Format == "csv" {
			conv.rows = newCSVRows(conv.text)
		} else {
			conv.rows, conv.prompt, conv.header = newTxtRows(conv.text), 0, false
		}
		src = conv
	}

	now := time.Now()
	f := &store.BatchFile{ID: batchID("file-"), ProjectID: in.Key.ProjectID, KeyID: in.Key.ID, Purpose: "batch",
		Filename: cmp.Or(in.Filename, "file"), CreatedAt: now, ExpiresAt: now.Add(batchFileTTL)}
	if err := g.Catalog.store.CreateBatchFile(ctx, f); err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			g.dropUpload(ctx, f.ID)
		}
	}()
	if err := g.storeLines(ctx, f, src); err != nil {
		return nil, err
	}
	endpoint, err := g.batchEndpointOf(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	out := &CreatedBatch{}
	if conv != nil {
		out.Skipped, out.Wide, out.WideRows = conv.skipped, conv.wide, conv.wideRows
	}
	known := map[string][2]string{}
	out.Errors, out.Lines, err = g.checkBatchFile(ctx, ctx, f.ID, endpoint, func(name string) (string, string, error) {
		if r, ok := known[name]; ok {
			return r[0], r[1], nil
		}
		code, msg, err := g.batchModel(ctx, in.Key, name)
		known[name] = [2]string{code, msg}
		return code, msg, err
	})
	if err == nil {
		err = ctx.Err() // or the file was not checked to its end
	}
	if err != nil || len(out.Errors) > 0 {
		return out, err
	}
	if in.Confirm != nil {
		if err := in.Confirm(); err != nil {
			return nil, err
		}
	}
	if _, err := g.Catalog.store.PublishBatchFile(ctx, f.ID, f.ExpiresAt); err != nil {
		return nil, err
	}
	b := newConsoleBatch(in.Key, in.ClientIP, endpoint)
	b.InputFileID, b.InputFilename = f.ID, f.Filename
	if conv != nil {
		b.Columns = conv.columns
	}
	if err := g.Catalog.store.CreateBatch(ctx, b, maxActiveBatches, maxBatchProjectBytes); err != nil {
		return nil, err
	}
	keep = true
	out.Batch = b
	g.BatchesChanged()
	return out, nil
}

func newConsoleBatch(k *store.APIKey, ip, endpoint string) *store.Batch {
	now := time.Now()
	return &store.Batch{ID: batchID("batch_"), ProjectID: k.ProjectID, KeyID: k.ID, KeyName: k.Name, KeyCreatedBy: k.CreatedBy, ClientIP: ip,
		Endpoint: endpoint, CompletionWindow: "24h", Status: "validating", OutputTTL: int(batchFileTTL.Seconds()),
		CreatedAt: now, ExpiresAt: now.Add(batchWindow)}
}

// batchEndpointOf takes the endpoint from a file's first line. One that names
// none is checked as a chat file, which reports the line.
func (g *Gateway) batchEndpointOf(ctx context.Context, fileID string) (string, error) {
	page, err := g.Catalog.store.BatchFilePage(ctx, fileID, 0, 1)
	if err != nil || len(page) == 0 {
		return batchEndpoints[0], err
	}
	in, _ := parseBatchLine(page[0].Content)
	if slices.Contains(batchEndpoints, in.URL) {
		return in.URL, nil
	}
	return batchEndpoints[0], nil
}

// RetryBatch queues the lines of an ended batch that failed or never ran as a
// new batch under key k, which must belong to the batch's project.
func (g *Gateway) RetryBatch(ctx context.Context, orig *store.Batch, k *store.APIKey, ip string) (*store.Batch, error) {
	b := newConsoleBatch(k, ip, orig.Endpoint)
	f := &store.BatchFile{ID: batchID("file-"), Filename: cmp.Or(orig.InputFilename, "file"), CreatedAt: b.CreatedAt, ExpiresAt: b.CreatedAt.Add(batchFileTTL)}
	b.InputFilename = f.Filename
	if err := g.Catalog.store.RetryBatch(ctx, orig, b, f, maxActiveBatches, maxBatchProjectBytes); err != nil {
		return nil, batchRejected(err)
	}
	g.BatchesChanged()
	return b, nil
}

func batchRejected(err error) error {
	var ue *uploadError
	switch {
	case errors.As(err, &ue):
		return &BatchRejected{ue.status, ue.code, ue.msg, ue.line}
	case errors.Is(err, store.ErrBatchStorageFull):
		return &BatchRejected{http.StatusRequestEntityTooLarge, codeStorageFull, storageFullMessage, 0}
	case errors.Is(err, store.ErrTooManyBatches):
		return &BatchRejected{http.StatusTooManyRequests, "batch_limit_exceeded", fmt.Sprintf("the project already has %d batches that have not ended", maxActiveBatches), 0}
	}
	return err
}

// ---------- results as a table ----------

// BatchRow is one request of a batch with its answer. Status is completed,
// failed or not_run.
type BatchRow struct {
	ID                             string
	Columns                        []string
	Question, Answer               string
	Status, Error                  string
	PromptTokens, CompletionTokens int
}

// EachBatchRow passes the requests of an ended batch to fn, in input order.
// It ends with ErrNotFound if one of the batch's files was deleted: what it
// passed on may then lack answers.
func (g *Gateway) EachBatchRow(ctx context.Context, b *store.Batch, fn func(BatchRow) error) error {
	for after, seen := 0, 0; ; {
		page, err := g.Catalog.store.BatchResultPage(ctx, b, after, batchPageBytes)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			if seen < b.Total {
				return store.ErrNotFound
			}
			// EndBatch clears the id of a result file without lines.
			for _, id := range []*string{b.OutputFileID, b.ErrorFileID} {
				if id == nil {
					continue
				}
				if _, err := g.Catalog.store.GetBatchFile(ctx, b.ProjectID, *id); err != nil {
					return err
				}
			}
			return nil
		}
		for _, l := range page {
			if err := fn(newBatchRow(l, len(b.Columns) > 0)); err != nil {
				return err
			}
		}
		after, seen = page[len(page)-1].No, seen+len(page)
	}
}

func newBatchRow(l store.BatchResultLine, converted bool) BatchRow {
	in, _ := parseBatchLine(l.Input)
	row := BatchRow{ID: in.CustomID, Question: batchQuestion(in.Body), Status: "not_run"}
	if converted {
		var line convertedLine
		_ = json.Unmarshal(l.Input, &line)
		row.Columns = line.Columns
	}
	result := l.Output
	if result == nil {
		result = l.Error
	}
	var res batchResult
	if result == nil || json.Unmarshal(result, &res) != nil {
		return row
	}
	if res.Error != nil {
		row.Error = res.Error.Message
		if !slices.Contains([]string{"batch_cancelled", "batch_expired", codeStorageFull}, res.Error.Code) {
			row.Status = "failed"
		}
		return row
	}
	if res.Response == nil {
		return row
	}
	var body struct {
		Choices []struct {
			Text    string `json:"text"`
			Message struct {
				Content   any             `json:"content"`
				ToolCalls json.RawMessage `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Error any   `json:"error"`
		Usage usage `json:"usage"`
	}
	_ = json.Unmarshal(res.Response.Body, &body)
	row.PromptTokens, row.CompletionTokens = body.Usage.PromptTokens, body.Usage.CompletionTokens
	if l.Output == nil {
		row.Status, row.Error = "failed", fmt.Sprintf("HTTP %d", res.Response.StatusCode)
		if e, ok := body.Error.(map[string]any); ok {
			if msg, _ := e["message"].(string); msg != "" {
				row.Error = msg
			}
		}
		return row
	}
	row.Status = "completed"
	if len(body.Choices) > 0 {
		c := body.Choices[0]
		row.Answer = cmp.Or(contentText(c.Message.Content), c.Text)
		if row.Answer == "" && len(c.Message.ToolCalls) > 0 && string(c.Message.ToolCalls) != "null" {
			row.Answer = string(c.Message.ToolCalls)
		}
	}
	return row
}

// batchQuestion is the text a request asks about: the last user message, or
// the prompt or input.
func batchQuestion(raw json.RawMessage) string {
	var body struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
		Prompt any `json:"prompt"`
		Input  any `json:"input"`
	}
	_ = json.Unmarshal(raw, &body)
	for _, m := range slices.Backward(body.Messages) {
		if m.Role == "user" {
			return contentText(m.Content)
		}
	}
	return cmp.Or(contentText(body.Prompt), contentText(body.Input))
}

// contentText is the text of a message: a string, or a list of strings or of
// parts, of which only the text ones count.
func contentText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case []any:
		var out []string
		for _, p := range v {
			if m, ok := p.(map[string]any); ok {
				p = m["text"]
			}
			if s, _ := p.(string); s != "" {
				out = append(out, s)
			}
		}
		return strings.Join(out, "\n")
	}
	return ""
}
