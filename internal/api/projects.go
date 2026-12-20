// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"net/http"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

type projectInput struct {
	Name               *string `json:"name"`
	Description        *string `json:"description"`
	RecordContent      *bool   `json:"record_content"`
	BillingMode        *string `json:"billing_mode"`
	DailyTokenBudget   *int64  `json:"daily_token_budget"`
	MonthlyTokenBudget *int64  `json:"monthly_token_budget"`
}

func (in *projectInput) apply(p *store.Project) string {
	if in.Name != nil {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		p.Description = strings.TrimSpace(*in.Description)
	}
	if in.DailyTokenBudget != nil {
		p.DailyTokenBudget = *in.DailyTokenBudget
	}
	if in.MonthlyTokenBudget != nil {
		p.MonthlyTokenBudget = *in.MonthlyTokenBudget
	}
	if in.RecordContent != nil {
		p.RecordContent = *in.RecordContent
	}
	if in.BillingMode != nil {
		p.BillingMode = *in.BillingMode
	}
	switch {
	case p.Name == "" || charsExceeds(p.Name, 100):
		return "项目名不能为空且不超过 100 字符"
	case charsExceeds(p.Description, 500):
		return "描述不超过 500 字符"
	case p.DailyTokenBudget < 0 || p.MonthlyTokenBudget < 0:
		return "预算不能为负数"
	case p.BillingMode != "none" && p.BillingMode != "prepaid":
		return "计费模式只能是 none 或 prepaid"
	}
	return ""
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	list, err := s.Store.ListProjects(r.Context(), period(), sc.ids())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var in projectInput
	if !decode(w, r, &in) {
		return
	}
	p := &store.Project{ID: newID("prj_"), BillingMode: "none"}
	if msg := in.apply(p); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	if p.BillingMode == "prepaid" && !s.Gateway.Prepaid() {
		writeError(w, http.StatusForbidden, "license_required", "这是企业版功能，需要有效的 License")
		return
	}
	if err := s.Store.CreateProject(r.Context(), p); err != nil {
		storeError(w, err)
		return
	}
	s.Catalog.Invalidate()
	s.audit(r, "project.create", "project", p.ID, in)
	writeJSON(w, http.StatusCreated, map[string]any{"project": p})
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	var in projectInput
	if !decode(w, r, &in) {
		return
	}
	p, err := s.Store.GetProject(r.Context(), r.PathValue("id"), period())
	if err != nil {
		storeError(w, err)
		return
	}
	mode := p.BillingMode
	if msg := in.apply(p); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	if p.BillingMode == "prepaid" && mode != "prepaid" && !s.Gateway.Prepaid() {
		writeError(w, http.StatusForbidden, "license_required", "这是企业版功能，需要有效的 License")
		return
	}
	if err := s.Store.UpdateProject(r.Context(), p); err != nil {
		storeError(w, err)
		return
	}
	s.Catalog.Invalidate()
	s.audit(r, "project.update", "project", p.ID, in)
	writeJSON(w, http.StatusOK, map[string]any{"project": p})
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteProject(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	s.Catalog.Invalidate()
	s.audit(r, "project.delete", "project", id, nil)
	w.WriteHeader(http.StatusNoContent)
}
