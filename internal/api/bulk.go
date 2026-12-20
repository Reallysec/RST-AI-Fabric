// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const maxBatch = 500

// batchResult reports per-item outcomes; a batch never fails as a whole
// because one item was rejected.
type batchResult struct {
	Succeeded []string      `json:"succeeded"`
	Failed    []batchFailed `json:"failed"`
}

type batchFailed struct {
	ID    string `json:"id"`
	Code  string `json:"code"`
	Error string `json:"error"`
}

func (b *batchResult) fail(w http.ResponseWriter, id, code, msg string) {
	b.Failed = append(b.Failed, batchFailed{ID: id, Code: code, Error: localize(w, msg)})
}

type batchInput struct {
	Action string   `json:"action"`
	IDs    []string `json:"ids"`
}

func readBatch(w http.ResponseWriter, r *http.Request, actions ...string) (batchInput, bool) {
	var in batchInput
	if !decode(w, r, &in) {
		return in, false
	}
	valid := false
	for _, a := range actions {
		valid = valid || in.Action == a
	}
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid", "action 只能是 "+strings.Join(actions, "、"))
		return in, false
	}
	seen := map[string]bool{}
	ids := in.IDs[:0]
	for _, id := range in.IDs {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(ids) > maxBatch {
		writeError(w, http.StatusBadRequest, "invalid", fmt.Sprintf("一次需选择 1–%d 项", maxBatch))
		return in, false
	}
	in.IDs = ids
	return in, true
}

// batchKeys enables, disables or deletes many keys with the same rules as
// PATCH/DELETE /api/keys/{id}: members only touch keys they may manage and
// cannot re-enable a key.
func (s *Server) batchKeys(w http.ResponseWriter, r *http.Request) {
	in, ok := readBatch(w, r, "enable", "disable", "delete")
	if !ok {
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	res := batchResult{Succeeded: []string{}, Failed: []batchFailed{}}
	for _, id := range in.IDs {
		k, err := s.Store.GetKey(r.Context(), id, period())
		if errors.Is(err, store.ErrNotFound) || (err == nil && !sc.canManageKey(k)) {
			res.fail(w, id, "not_found", "记录不存在")
			continue
		}
		if err != nil {
			res.fail(w, id, "internal", "服务器内部错误")
			continue
		}
		switch in.Action {
		case "delete":
			err = s.Store.DeleteKey(r.Context(), id)
		default:
			status := map[string]string{"enable": "active", "disable": "disabled"}[in.Action]
			if status == k.Status {
				res.Succeeded = append(res.Succeeded, id)
				continue
			}
			if status == "active" && sc.user.Role != "admin" {
				res.fail(w, id, "admin_only", "只有管理员可以重新启用 Key")
				continue
			}
			k.Status = status
			err = s.Store.UpdateKey(r.Context(), k)
		}
		if err != nil {
			res.fail(w, id, "internal", "服务器内部错误")
			continue
		}
		action := "key.update"
		var detail any = map[string]any{"status": k.Status, "batch": true}
		if in.Action == "delete" {
			action, detail = "key.delete", map[string]any{"batch": true}
		}
		s.audit(r, action, "key", id, detail)
		res.Succeeded = append(res.Succeeded, id)
	}
	s.Catalog.Invalidate()
	writeJSON(w, http.StatusOK, res)
}

// bulkCreateKeys creates count keys named <prefix>-001… with the same
// settings, e.g. one per employee or per downstream system. Secrets are
// returned once, for the console to offer as a CSV download.
func (s *Server) bulkCreateKeys(w http.ResponseWriter, r *http.Request) {
	var in struct {
		keyInput
		Count      int    `json:"count"`
		NamePrefix string `json:"name_prefix"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.NamePrefix = strings.TrimSpace(in.NamePrefix)
	switch {
	case in.Count < 1 || in.Count > maxBatch:
		writeError(w, http.StatusBadRequest, "invalid", fmt.Sprintf("数量需在 1–%d 之间", maxBatch))
		return
	case in.NamePrefix == "" || utf8.RuneCountInString(in.NamePrefix) > 90:
		writeError(w, http.StatusBadRequest, "invalid", "名称前缀不能为空且不超过 90 字符")
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	type created struct {
		Key    *store.APIKey `json:"key"`
		Secret string        `json:"secret"`
	}
	out := make([]created, 0, in.Count)
	width := len(fmt.Sprint(in.Count))
	if width < 3 {
		width = 3
	}
	for i := 1; i <= in.Count; i++ {
		ki := in.keyInput
		name := fmt.Sprintf("%s-%0*d", in.NamePrefix, width, i)
		ki.Name = &name
		k, secret, kerr := s.newKey(r.Context(), sc, ki)
		if kerr != nil {
			if len(out) == 0 { // nothing created yet: a plain validation error
				kerr.write(w)
				return
			}
			// Partial: return what exists so the secrets aren't lost.
			s.audit(r, "key.bulk_create", "key", "", map[string]any{"prefix": in.NamePrefix, "requested": in.Count, "created": len(out), "error": kerr.message})
			writeJSON(w, http.StatusCreated, map[string]any{"items": out, "error": localize(w, kerr.message)})
			return
		}
		out = append(out, created{k, secret})
	}
	s.audit(r, "key.bulk_create", "key", "", map[string]any{"prefix": in.NamePrefix, "created": len(out),
		"project_id": out[0].Key.ProjectID})
	writeJSON(w, http.StatusCreated, map[string]any{"items": out})
}

// batchUsers enables, disables or deletes many users with the same
// safeguards as the single-user endpoints: never yourself, never the last
// active admin.
func (s *Server) batchUsers(w http.ResponseWriter, r *http.Request) {
	in, ok := readBatch(w, r, "enable", "disable", "delete")
	if !ok {
		return
	}
	me := currentUser(r).ID
	res := batchResult{Succeeded: []string{}, Failed: []batchFailed{}}
	for _, id := range in.IDs {
		if id == me && in.Action != "enable" {
			res.fail(w, id, "self", map[string]string{"disable": "不能禁用自己", "delete": "不能删除自己"}[in.Action])
			continue
		}
		u, err := s.Store.GetUser(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) {
			res.fail(w, id, "not_found", "记录不存在")
			continue
		}
		if err != nil {
			res.fail(w, id, "internal", "服务器内部错误")
			continue
		}
		if in.Action == "enable" && !u.Disabled {
			res.Succeeded = append(res.Succeeded, id)
			continue
		}
		if in.Action != "enable" && u.Role == "admin" && !u.Disabled {
			if n, err := s.Store.CountActiveAdmins(r.Context(), u.ID); err != nil || n == 0 {
				res.fail(w, id, "last_admin", "系统至少需要一个可用的管理员")
				continue
			}
		}
		switch in.Action {
		case "delete":
			if err = s.Store.DeleteUser(r.Context(), id); err == nil {
				s.audit(r, "user.delete", "user", id, map[string]any{"username": u.Username, "batch": true})
			}
		default:
			u.Disabled = in.Action == "disable"
			if err = s.Store.UpdateUser(r.Context(), u.ID, store.UserChange{Disabled: &u.Disabled}); err == nil {
				if u.Disabled {
					_ = s.Store.DeleteUserSessions(r.Context(), u.ID, "")
				}
				s.audit(r, "user.update", "user", id, map[string]any{"username": u.Username, "disabled": u.Disabled, "batch": true})
			}
		}
		if err != nil {
			res.fail(w, id, "internal", "服务器内部错误")
			continue
		}
		res.Succeeded = append(res.Succeeded, id)
	}
	writeJSON(w, http.StatusOK, res)
}
