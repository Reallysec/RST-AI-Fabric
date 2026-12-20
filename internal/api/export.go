// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"encoding/csv"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// exportLimit caps one CSV export; narrow the time range for more.
const exportLimit = 100_000

// csvExport writes the response headers, a UTF-8 BOM (so Excel detects the
// encoding) and returns a writer. Headers are localized per request.
func csvExport(w http.ResponseWriter, name string, zh, en []string) *csv.Writer {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.csv"`, name, time.Now().Format("20060102-150405")))
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	cw := csv.NewWriter(w)
	if isEnglish(w) {
		_ = cw.Write(en)
	} else {
		_ = cw.Write(zh)
	}
	return cw
}

// truncatedNote is appended as the last row when the export hit the cap, so
// a spreadsheet user can't mistake a partial export for the full set.
func truncatedNote(w http.ResponseWriter) []string {
	if isEnglish(w) {
		return []string{fmt.Sprintf("Only the newest %d rows are included; narrow the time range to export the rest.", exportLimit)}
	}
	return []string{fmt.Sprintf("仅包含最新的 %d 条，请缩小时间范围导出其余记录。", exportLimit)}
}

func csvTime(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05") }

func optInt(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.Itoa(*v)
}

func optStr(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// logsExport streams request logs matching the same filters as GET /api/logs.
func (s *Server) logsExport(w http.ResponseWriter, r *http.Request) {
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
	cw := csvExport(w, "request-logs",
		[]string{"时间", "请求 ID", "Key", "Key ID", "项目", "模型", "上游", "流式", "状态码", "输入 Token", "输出 Token", "费用（元）", "延迟（ms）", "首字（ms）", "排队（ms）", "客户端 IP", "错误", "路由", "内容安全"},
		[]string{"Time", "Request ID", "Key", "Key ID", "Project", "Model", "Upstream", "Stream", "Status", "Input tokens", "Output tokens", "Cost (CNY)", "Latency (ms)", "TTFT (ms)", "Queue (ms)", "Client IP", "Error", "Routing", "Content safety"})
	n := 0
	err := s.Store.EachLog(r.Context(), f, exportLimit, func(l store.RequestLog) error {
		n++
		redactLog(sc.user, &l)
		return cw.Write([]string{csvTime(l.CreatedAt), l.RequestID, csvSafe(l.KeyName), l.KeyID, csvSafe(l.ProjectName), csvSafe(l.Model),
			l.Upstream, strconv.FormatBool(l.Stream), strconv.Itoa(l.StatusCode), strconv.Itoa(l.PromptTokens), strconv.Itoa(l.CompletionTokens),
			strconv.FormatFloat(l.Cost, 'f', 6, 64), strconv.Itoa(l.LatencyMS), optInt(l.TTFTMS), strconv.Itoa(l.QueueMS), l.ClientIP, csvSafe(optStr(l.Error)), csvSafe(optStr(l.RouteNote)), csvSafe(optStr(l.SafetyNote))})
	})
	if err != nil {
		// Headers are already sent; the truncated file is the best we can do.
		slog.Error("logs export", "err", err)
	}
	if n == exportLimit {
		_ = cw.Write(truncatedNote(w))
	}
	cw.Flush()
	s.audit(r, "logs.export", "logs", "", map[string]any{"rows": n, "key_id": f.KeyID, "project_id": f.ProjectID, "model": f.Model, "status": f.Status})
}

// auditExport streams audit entries matching the same filters as GET /api/audit.
func (s *Server) auditExport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.AuditFilter{Username: q.Get("username"), Action: q.Get("action")}
	var ok bool
	if f.From, f.To, ok = timeRange(w, r); !ok {
		return
	}
	cw := csvExport(w, "audit-log",
		[]string{"时间", "用户", "操作", "对象类型", "对象 ID", "IP", "详情"},
		[]string{"Time", "User", "Action", "Target type", "Target ID", "IP", "Detail"})
	n := 0
	err := s.Store.EachAudit(r.Context(), f, exportLimit, func(a store.Audit) error {
		n++
		return cw.Write([]string{csvTime(a.CreatedAt), csvSafe(a.Username), a.Action, a.TargetType, csvSafe(a.TargetID), a.IP, csvSafe(string(a.Detail))})
	})
	if err != nil {
		slog.Error("audit export", "err", err)
	}
	if n == exportLimit {
		_ = cw.Write(truncatedNote(w))
	}
	cw.Flush()
	s.audit(r, "audit.export", "audit", "", map[string]any{"rows": n, "username": f.Username, "action": f.Action})
}

// batchCSV streams the requests of an ended batch with their answers.
func (s *Server) batchCSV(w http.ResponseWriter, r *http.Request, b *store.Batch) {
	head := func(id string, rest ...string) []string {
		out := []string{id}
		for _, c := range b.Columns {
			out = append(out, excelCell(c, ""))
		}
		return append(out, rest...)
	}
	cw := csvExport(w, b.ID,
		head("编号", "问题", "回答", "状态", "输入 Token", "输出 Token", "错误"),
		head("ID", "Question", "Answer", "Status", "Input tokens", "Output tokens", "Error"))
	status := map[string]string{"completed": "成功", "failed": "失败", "not_run": "未运行"}
	cut := "…（内容过长，完整内容见 JSONL 文件）"
	if isEnglish(w) {
		status = map[string]string{"completed": "Succeeded", "failed": "Failed", "not_run": "Not run"}
		cut = "… (too long for a cell; see the JSONL file)"
	}
	err := s.Gateway.EachBatchRow(r.Context(), b, func(row gateway.BatchRow) error {
		cells := []string{excelCell(row.ID, cut)}
		for i := range b.Columns {
			v := ""
			if i < len(row.Columns) {
				v = row.Columns[i]
			}
			cells = append(cells, excelCell(v, cut))
		}
		return cw.Write(slices.Concat(cells, []string{excelCell(row.Question, cut), excelCell(row.Answer, cut), status[row.Status],
			strconv.Itoa(row.PromptTokens), strconv.Itoa(row.CompletionTokens), excelCell(row.Error, cut)}))
	})
	cw.Flush()
	if err != nil {
		if r.Context().Err() == nil {
			slog.Error("batch results export", "err", err, "batch", b.ID)
		}
		panic(http.ErrAbortHandler) // the download fails instead of looking complete
	}
}

// excelCell makes text safe for a spreadsheet cell: no formula, no control
// characters, and no more than a cell holds (32767 UTF-16 units), since Excel
// would spread the rest over the following rows.
func excelCell(s, cut string) string {
	const limit = 32_000
	s = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) > limit { // bytes: never fewer than UTF-16 units
		units := 0
		for i, r := range s {
			if units++; r > 0xffff {
				units++
			}
			if units > limit {
				s = s[:i] + cut
				break
			}
		}
	}
	return csvSafe(s)
}
