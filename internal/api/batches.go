// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Console side of the Batch API (gateway/batches.go): progress, cancelling
// and the admin setting. Creating batches and downloading their results is in
// batch_console.go.

func (s *Server) registerBatches(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/batches", s.user(s.listBatches))
	mux.HandleFunc("POST /api/batches", s.writer(s.createBatch))
	mux.HandleFunc("GET /api/batches/{id}", s.user(s.getBatch))
	mux.HandleFunc("GET /api/batches/{id}/download", s.writer(s.downloadBatch))
	mux.HandleFunc("POST /api/batches/{id}/retry", s.writer(s.retryBatch))
	mux.HandleFunc("POST /api/batches/{id}/cancel", s.writer(s.cancelBatch))
	mux.HandleFunc("GET /api/batches/settings", s.user(s.getBatchSettings))
	mux.HandleFunc("PUT /api/batches/settings", s.admin(s.putBatchSettings))
}

// maxListedBatchErrors keeps the list small; API clients get all of them.
const maxListedBatchErrors = 5

type batchItem struct {
	*store.Batch
	CanCancel bool `json:"can_cancel"`
	// Waiting is why a running batch stands still ("" = it doesn't);
	// otherwise ETASeconds is how long it will still take, if that is known.
	Waiting    string `json:"waiting"`
	ETASeconds *int64 `json:"eta_seconds"`
}

// newBatchItem hides the rest of a long error list. A batch is managed like
// the key that created it.
func (s *Server) newBatchItem(ctx context.Context, sc scope, b *store.Batch) (batchItem, error) {
	if b.Errors == nil {
		b.Errors = []store.BatchError{}
	}
	if len(b.Errors) > maxListedBatchErrors {
		b.Errors = b.Errors[:maxListedBatchErrors]
	}
	item := batchItem{Batch: b, CanCancel: canManageBatch(sc, b) && (b.Status == "validating" || b.Status == "in_progress")}
	p, err := s.Gateway.BatchProgress(ctx, b, time.Now())
	if item.Waiting = p.Waiting; p.Left > 0 {
		eta := int64(p.Left.Seconds()) + 1
		item.ETASeconds = &eta
	}
	return item, err
}

func canManageBatch(sc scope, b *store.Batch) bool {
	return sc.canManageKey(&store.APIKey{ProjectID: b.ProjectID, CreatedBy: b.KeyCreatedBy})
}

func (s *Server) listBatches(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	f := store.BatchFilter{ProjectID: r.URL.Query().Get("project_id"), Status: r.URL.Query().Get("status"), Scope: sc.ids()}
	f.Page, f.PageSize = pageParams(r)
	list, total, err := s.Store.SearchBatches(r.Context(), f)
	if err != nil {
		internalError(w, err)
		return
	}
	items := make([]batchItem, len(list))
	for i, b := range list {
		if items[i], err = s.newBatchItem(r.Context(), sc, b); err != nil {
			internalError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) cancelBatch(w http.ResponseWriter, r *http.Request) {
	b, sc, ok := s.batchOf(w, r)
	if !ok {
		return
	}
	if !canManageBatch(sc, b) {
		writeError(w, http.StatusForbidden, "forbidden", "只有管理员、项目负责人或创建该 Key 的成员可以取消批量任务")
		return
	}
	b, err := s.Gateway.CancelBatch(r.Context(), b.ID)
	switch {
	case errors.Is(err, gateway.ErrBatchEnded):
		writeError(w, http.StatusConflict, "batch_not_cancellable", "批量任务已结束，无法取消")
		return
	case err != nil:
		storeError(w, err)
		return
	}
	s.audit(r, "batch.cancel", "batch", b.ID, map[string]string{"project_id": b.ProjectID})
	item, err := s.newBatchItem(r.Context(), sc, b)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"batch": item})
}

func (s *Server) getBatchSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Gateway.BatchConfig(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) putBatchSettings(w http.ResponseWriter, r *http.Request) {
	var in gateway.BatchConfig
	if !decode(w, r, &in) {
		return
	}
	switch {
	case !in.ValidWindow():
		writeError(w, http.StatusBadRequest, "invalid", "运行时段需同时填写开始和结束时间（HH:MM），且两者不能相同")
		return
	case in.Concurrency < 1 || in.Concurrency > gateway.MaxBatchConcurrency:
		writeError(w, http.StatusBadRequest, "invalid", "批量任务并发数需在 1–64 之间")
		return
	}
	if err := s.Store.PutSetting(r.Context(), gateway.BatchSettingKey, in); err != nil {
		internalError(w, err)
		return
	}
	s.Gateway.BatchesChanged()
	s.audit(r, "batch.settings", "settings", gateway.BatchSettingKey, in)
	writeJSON(w, http.StatusOK, in)
}
