// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// scope describes which projects the current user can see.
type scope struct {
	user     *store.User
	all      bool
	projects map[string]string // project id -> owner|member (members only)
}

func (s *Server) scopeOf(r *http.Request) (scope, error) {
	u := currentUser(r)
	if u.Role != "member" {
		return scope{user: u, all: true}, nil
	}
	if strings.HasPrefix(u.ID, "token:") {
		return scope{user: u, projects: map[string]string{}}, nil
	}
	p, err := s.Store.MemberProjects(r.Context(), u.ID)
	return scope{user: u, projects: p}, err
}

// ids returns nil for "all projects", else the visible project ids.
func (sc scope) ids() []string {
	if sc.all {
		return nil
	}
	out := make([]string, 0, len(sc.projects))
	for id := range sc.projects {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (sc scope) sees(projectID string) bool {
	if sc.all {
		return true
	}
	_, ok := sc.projects[projectID]
	return ok
}

func (sc scope) owns(projectID string) bool {
	return sc.user.Role == "admin" || sc.projects[projectID] == "owner"
}

// canManageKey: admins all; project owners every key in their project;
// members the keys they created.
func (sc scope) canManageKey(k *store.APIKey) bool {
	switch {
	case sc.user.Role == "admin":
		return true
	case sc.user.Role != "member":
		return false
	case sc.projects[k.ProjectID] == "owner":
		return true
	case sc.projects[k.ProjectID] == "member":
		return k.CreatedBy == sc.user.ID
	}
	return false
}

// writer allows admins and project members; handlers check project rights.
func (s *Server) writer(h http.HandlerFunc) http.HandlerFunc {
	return s.user(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		switch u.Role {
		case "admin":
			if u.MFASetupRequired {
				writeError(w, http.StatusForbidden, "mfa_setup_required", "请先为账号开启双因素认证")
				return
			}
		case "member":
		default:
			writeError(w, http.StatusForbidden, "forbidden", "没有写权限")
			return
		}
		h(w, r)
	})
}

func (s *Server) scopeOr500(w http.ResponseWriter, r *http.Request) (scope, bool) {
	sc, err := s.scopeOf(r)
	if err != nil {
		internalError(w, err)
		return sc, false
	}
	return sc, true
}

// ---------- project members ----------

func (s *Server) listMembers(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	pid := r.PathValue("id")
	if !sc.sees(pid) {
		writeError(w, http.StatusNotFound, "not_found", "记录不存在")
		return
	}
	list, err := s.Store.ListMembers(r.Context(), pid)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Server) putMember(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	pid := r.PathValue("id")
	if !sc.owns(pid) {
		writeError(w, http.StatusForbidden, "forbidden", "只有管理员或项目负责人可以管理成员")
		return
	}
	var in struct{ Username, Role string }
	if !decode(w, r, &in) {
		return
	}
	if in.Role != "owner" && in.Role != "member" {
		writeError(w, http.StatusBadRequest, "invalid", "角色只能是 owner 或 member")
		return
	}
	if _, err := s.Store.GetProject(r.Context(), pid, period()); err != nil {
		storeError(w, err)
		return
	}
	u, err := s.Store.UserByUsername(r.Context(), strings.TrimSpace(in.Username))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		internalError(w, err)
		return
	}
	if err != nil || u.Role != "member" {
		// One message for both cases so owners can't probe which accounts exist.
		writeError(w, http.StatusBadRequest, "invalid", "无法添加：用户不存在，或不是“项目成员”角色（管理员和只读账号本来就能看到全部项目）")
		return
	}
	if err := s.Store.PutMember(r.Context(), pid, u.ID, in.Role); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "project.member_put", "project", pid, map[string]string{"username": u.Username, "role": in.Role})
	s.listMembers(w, r)
}

func (s *Server) removeMember(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	pid, uid := r.PathValue("id"), r.PathValue("user_id")
	if !sc.owns(pid) {
		writeError(w, http.StatusForbidden, "forbidden", "只有管理员或项目负责人可以管理成员")
		return
	}
	if err := s.Store.RemoveMember(r.Context(), pid, uid); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "project.member_remove", "project", pid, map[string]string{"user_id": uid})
	w.WriteHeader(http.StatusNoContent)
}
