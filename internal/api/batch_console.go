// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Creating batches, running failed lines again and downloading results in the
// console. Files hold prompts and replies: only admins and members of the
// project get at them, and every download is in the audit log.

// maxBatchSystem bounds the system prompt, which is repeated in every line.
const maxBatchSystem = 64 << 10

// canUseBatch reports whether the user may see a batch's content.
func canUseBatch(sc scope, b *store.Batch) bool {
	return sc.user.Role == "admin" || sc.user.Role == "member" && sc.sees(b.ProjectID)
}

// batchOf loads a batch the user can see, or answers the request.
func (s *Server) batchOf(w http.ResponseWriter, r *http.Request) (*store.Batch, scope, bool) {
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return nil, sc, false
	}
	b, err := s.Store.GetBatch(r.Context(), r.PathValue("id"))
	if err == nil && !sc.sees(b.ProjectID) {
		err = store.ErrNotFound
	}
	if err != nil {
		storeError(w, err)
		return nil, sc, false
	}
	return b, sc, true
}

type batchDetail struct {
	batchItem
	// What can be downloaded, until ResultsExpireAt.
	Files struct {
		CSV    bool `json:"csv"`
		Output bool `json:"output"`
		Errors bool `json:"errors"`
	} `json:"files"`
	ResultsExpireAt *time.Time `json:"results_expire_at"`
	CanDownload     bool       `json:"can_download"`
	CanRetry        bool       `json:"can_retry"`
	RetriedBy       string     `json:"retried_by"`
}

func (s *Server) getBatch(w http.ResponseWriter, r *http.Request) {
	b, sc, ok := s.batchOf(w, r)
	if !ok {
		return
	}
	all := b.Errors // newBatchItem cuts the list
	item, err := s.newBatchItem(r.Context(), sc, b)
	d := batchDetail{batchItem: item, CanDownload: canUseBatch(sc, b)}
	if all != nil {
		b.Errors = all
	}
	if err == nil {
		d.RetriedBy, err = s.Store.BatchRetriedBy(r.Context(), b.ID)
	}
	if err == nil && b.Ended() {
		var input, output, errFile *store.BatchFile
		input, err = s.batchFile(r.Context(), b, &b.InputFileID)
		if err == nil {
			output, err = s.batchFile(r.Context(), b, b.OutputFileID)
		}
		if err == nil {
			errFile, err = s.batchFile(r.Context(), b, b.ErrorFileID)
		}
		d.Files.Output, d.Files.Errors = output != nil, errFile != nil
		d.Files.CSV = batchTable(b, input, output, errFile)
		d.CanRetry = d.CanDownload && input != nil && errFile != nil && d.RetriedBy == ""
		for _, f := range []*store.BatchFile{output, errFile} {
			if f != nil {
				d.ResultsExpireAt = &f.ExpiresAt
			}
		}
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"batch": d})
}

// batchTable tells whether the results can be shown as one table. EndBatch
// clears the id of a result file without lines, so an id without its file means
// that it was deleted or expired, and its requests would look as if never run.
func batchTable(b *store.Batch, input, output, errFile *store.BatchFile) bool {
	return input != nil && (output != nil || errFile != nil) &&
		(output != nil || b.OutputFileID == nil) && (errFile != nil || b.ErrorFileID == nil)
}

// batchFile returns a file of the batch, nil when there is none (any more).
func (s *Server) batchFile(ctx context.Context, b *store.Batch, id *string) (*store.BatchFile, error) {
	if id == nil {
		return nil, nil
	}
	f, err := s.Store.GetBatchFile(ctx, b.ProjectID, *id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return f, err
}

// batchKey returns a key the user may run batches with.
func (s *Server) batchKey(r *http.Request, sc scope, id string) (*store.APIKey, *apiErr) {
	k, err := s.Store.GetKey(r.Context(), id, period())
	if errors.Is(err, store.ErrNotFound) || err == nil && !sc.canManageKey(k) {
		return nil, &apiErr{http.StatusBadRequest, "key_not_usable", "请选择你可以使用的 Key"}
	}
	if err != nil {
		return nil, batchErr(err)
	}
	if code := s.Gateway.BatchKeyDenial(k, s.ip(r)); code != "" {
		return nil, &apiErr{http.StatusBadRequest, code, map[string]string{
			"key_disabled":       "这个 Key 已停用，请换一个",
			"key_expired":        "这个 Key 已过期，请换一个",
			"ip_not_allowed":     "这个 Key 限制了来源 IP，你当前的 IP 不在允许范围内，请换一个",
			"insufficient_quota": "这个 Key 的 Token 总额度已用完，请换一个",
		}[code]}
	}
	return k, nil
}

func (s *Server) batchesOn(w http.ResponseWriter, r *http.Request) bool {
	cfg, err := s.Gateway.BatchConfig(r.Context())
	if err != nil {
		internalError(w, err)
		return false
	}
	if !cfg.Enabled {
		writeError(w, http.StatusConflict, "batches_disabled", "批量任务未开启，请联系管理员")
	}
	return cfg.Enabled
}

// createBatch: POST /api/batches, multipart. The fields key_id and, for .csv
// and .txt files, model, system, prompt_column and header come before file.
func (s *Server) createBatch(w http.ResponseWriter, r *http.Request) {
	if !s.batchesOn(w, r) {
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	gateway.LimitBatchUpload(w, r)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusUnsupportedMediaType, "bad_content_type", "Content-Type 必须为 multipart/form-data")
		return
	}
	in, out, aerr := s.receiveBatch(r, sc, mr)
	if aerr != nil || len(out.Errors) > 0 {
		// A browser that is still sending would not read the answer.
		_, _ = io.Copy(io.Discard, r.Body)
	}
	if aerr != nil {
		aerr.write(w)
		return
	}
	if len(out.Errors) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
			"code": "invalid_batch_lines", "message": localize(w, "文件中有错误，请修改后重新选择"), "lines": out.Errors}})
		return
	}
	s.audit(r, "batch.create", "batch", out.Batch.ID, map[string]any{"project_id": out.Batch.ProjectID, "key_id": in.Key.ID, "format": in.Format, "lines": out.Lines})
	item, err := s.newBatchItem(r.Context(), sc, out.Batch)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"batch": item, "lines": out.Lines, "skipped": out.Skipped,
		"wide": out.Wide, "wide_rows": append([]int{}, out.WideRows...)})
}

func (s *Server) receiveBatch(r *http.Request, sc scope, mr *multipart.Reader) (in gateway.NewBatch, out *gateway.CreatedBatch, aerr *apiErr) {
	fields, part, err := batchForm(mr)
	if err != nil {
		return in, nil, &apiErr{http.StatusBadRequest, "bad_request", "请求体不是合法的 multipart"}
	}
	if part == nil {
		return in, nil, &apiErr{http.StatusBadRequest, "missing_file", "请选择文件"}
	}
	in = gateway.NewBatch{ClientIP: s.ip(r), Filename: part.FileName(), Model: fields["model"],
		System: strings.TrimSpace(fields["system"]), Header: fields["header"] == "true"}
	in.Format = strings.ToLower(strings.TrimPrefix(filepath.Ext(in.Filename), "."))
	if !slices.Contains([]string{"jsonl", "csv", "txt"}, in.Format) {
		return in, nil, &apiErr{http.StatusBadRequest, "unsupported_file_type", "只支持 .csv、.txt 和 .jsonl 文件"}
	}
	if v := fields["prompt_column"]; v != "" {
		if in.PromptColumn, err = strconv.Atoi(v); err != nil {
			in.PromptColumn = -1 // refused like a column the file does not have
		}
	}
	if len(in.System) > maxBatchSystem {
		return in, nil, &apiErr{http.StatusBadRequest, "system_too_long", "系统提示词不能超过 64 KB"}
	}
	if in.Key, aerr = s.batchKey(r, sc, fields["key_id"]); aerr != nil {
		return in, nil, aerr
	}
	// The upload can take minutes, and the user may have lost the key or the account since.
	in.Confirm = func() error {
		if err := signedIn(r); err != nil {
			return err
		}
		now, err := s.scopeOf(r)
		if err != nil {
			return err
		}
		if _, aerr := s.batchKey(r, now, in.Key.ID); aerr != nil {
			return aerr
		}
		return nil
	}
	if out, err = s.Gateway.CreateConsoleBatch(r.Context(), in, part); err != nil {
		if errors.As(err, &aerr) {
			return in, nil, aerr
		}
		return in, nil, batchErr(err)
	}
	return in, out, nil
}

// batchForm reads the fields up to the file, which is left to be read.
func batchForm(mr *multipart.Reader) (map[string]string, *multipart.Part, error) {
	fields := map[string]string{}
	for range 10 {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return fields, nil, nil
		}
		if err != nil || part.FormName() == "file" {
			return fields, part, err
		}
		v, err := io.ReadAll(io.LimitReader(part, 2*maxBatchSystem))
		if err != nil {
			return nil, nil, err
		}
		fields[part.FormName()] = string(v)
	}
	return nil, nil, errors.New("too many fields")
}

// batchRejections are the gateway's answers in the console's words.
var batchRejections = map[string]string{
	"rate_limit_concurrency": "正在上传的文件过多，请稍后重试",
	"batch_limit_exceeded":   "这个项目未结束的批量任务已达 20 个，请等待完成后再创建",
	"file_storage_full":      "这个项目的批量文件和结果已占满 5 GB，请等待旧文件到期，或通过 API 删除",
	"file_too_large":         "文件转换后的大小不能超过 200 MB，请拆分后再上传",
	"too_many_lines":         "一个文件最多 50000 条请求，请拆分后再上传",
	"line_too_long":          "内容超过 8 MB",
	"empty_file":             "文件里没有请求",
	"bad_encoding":           "无法识别文字编码，请另存为“CSV UTF-8”或 UTF-8 文本",
	"invalid_csv":            "引号不成对，请用 Excel 重新另存为 CSV",
	"too_many_columns":       "最多支持 200 列，请删除不需要的列",
	"invalid_prompt_column":  "文件中没有所选的问题列",
	"model_not_found":        "模型不存在或已停用",
	"model_not_allowed":      "这个 Key 不能使用所选模型",
	"invalid_multipart":      "上传中断，请重试",
}

// batchErr turns a failure to create a batch into the console's answer.
func batchErr(err error) *apiErr {
	var e *gateway.BatchRejected
	if !errors.As(err, &e) {
		slog.Error("create batch", "err", err)
		return &apiErr{status: http.StatusInternalServerError}
	}
	msg := batchRejections[e.Code]
	if msg == "" {
		msg = e.Msg
	}
	if e.Line > 0 {
		msg = fmt.Sprintf("第 %d 行：", e.Line) + msg
	}
	return &apiErr{e.Status, e.Code, msg}
}

// retryBatch: POST /api/batches/{id}/retry {key_id?}. Without key_id the new
// batch runs under the old key.
func (s *Server) retryBatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		KeyID string `json:"key_id"`
	}
	if !decode(w, r, &in) || !s.batchesOn(w, r) {
		return
	}
	orig, sc, ok := s.batchOf(w, r)
	if !ok {
		return
	}
	if !orig.Ended() {
		writeError(w, http.StatusConflict, "batch_not_ended", "批量任务还没有结束")
		return
	}
	if in.KeyID == "" {
		in.KeyID = orig.KeyID
	}
	k, aerr := s.batchKey(r, sc, in.KeyID)
	if aerr != nil {
		aerr.write(w)
		return
	}
	if k.ProjectID != orig.ProjectID {
		writeError(w, http.StatusBadRequest, "key_not_usable", "请选择同一项目的 Key")
		return
	}
	b, err := s.Gateway.RetryBatch(r.Context(), orig, k, s.ip(r))
	switch {
	case errors.Is(err, store.ErrBatchRetried):
		writeError(w, http.StatusConflict, "batch_already_retried", "失败的请求已经重新运行过")
		return
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusConflict, "batch_files_gone", "没有失败的请求，或文件已过期")
		return
	case err != nil:
		batchErr(err).write(w)
		return
	}
	s.audit(r, "batch.retry", "batch", b.ID, map[string]string{"project_id": b.ProjectID, "key_id": k.ID, "retry_of": orig.ID})
	item, err := s.newBatchItem(r.Context(), sc, b)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"batch": item})
}

// downloadBatch: GET /api/batches/{id}/download?file=csv|output|errors.
func (s *Server) downloadBatch(w http.ResponseWriter, r *http.Request) {
	b, sc, ok := s.batchOf(w, r)
	if !ok {
		return
	}
	if !canUseBatch(sc, b) {
		writeError(w, http.StatusForbidden, "forbidden", "只有项目成员和管理员可以下载结果")
		return
	}
	kind := r.URL.Query().Get("file")
	if !slices.Contains([]string{"csv", "output", "errors"}, kind) {
		writeError(w, http.StatusBadRequest, "invalid", "file 只能是 csv、output 或 errors")
		return
	}
	files := map[string]*store.BatchFile{}
	if b.Ended() && b.Total > 0 { // until then the results are still being written
		for name, id := range map[string]*string{"input": &b.InputFileID, "output": b.OutputFileID, "errors": b.ErrorFileID} {
			f, err := s.batchFile(r.Context(), b, id)
			if err != nil {
				internalError(w, err)
				return
			}
			files[name] = f
		}
	}
	file := files[kind]
	if kind == "csv" && batchTable(b, files["input"], files["output"], files["errors"]) {
		file = files["input"]
	}
	if file == nil && kind == "csv" && (files["output"] != nil || files["errors"] != nil) {
		writeError(w, http.StatusNotFound, "batch_files_gone", "任务的部分文件已被删除，无法生成结果表格，请下载其余的 JSONL 文件")
		return
	}
	if file == nil {
		writeError(w, http.StatusNotFound, "batch_files_gone", "结果还没有生成，或已过期")
		return
	}
	// Before the content: what can't be recorded isn't handed out.
	if s.audit(r, "batch.download", "batch", b.ID, map[string]string{"project_id": b.ProjectID, "file": kind}) == 0 {
		writeError(w, http.StatusInternalServerError, "internal", "服务器内部错误")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if kind != "csv" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.jsonl"`, b.ID, kind))
		s.Gateway.WriteBatchFile(w, r, file)
		return
	}
	s.batchCSV(w, r, b)
}
