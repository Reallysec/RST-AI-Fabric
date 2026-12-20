// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

type keyInput struct {
	Name              *string         `json:"name"`
	Group             *string         `json:"group"`
	Note              *string         `json:"note"`
	ProjectID         *string         `json:"project_id"`
	Status            *string         `json:"status"`
	Models            []string        `json:"models"`
	Priority          *string         `json:"priority"`
	RPMLimit          *int            `json:"rpm_limit"`
	TPMLimit          *int            `json:"tpm_limit"`
	MaxConcurrency    *int            `json:"max_concurrency"`
	DailyTokenLimit   *int64          `json:"daily_token_limit"`
	MonthlyTokenLimit *int64          `json:"monthly_token_limit"`
	TokenQuota        *int64          `json:"token_quota"`
	MaxTokensCap      *int            `json:"max_tokens_cap"`
	IPAllowlist       []string        `json:"ip_allowlist"`
	ExpiresAt         json.RawMessage `json:"expires_at"`
	// MigrateUsage (update, admins only): also move the usage history the key
	// made in other projects to its (new) project. Off by default, so usage
	// already billed to a project stays there.
	MigrateUsage bool `json:"migrate_usage,omitempty"`
}

// apply merges present fields into k and validates the result.
func (in *keyInput) apply(k *store.APIKey) string {
	if in.Name != nil {
		k.Name = strings.TrimSpace(*in.Name)
	}
	if in.Group != nil {
		k.Group = strings.TrimSpace(*in.Group)
	}
	if in.Note != nil {
		k.Note = strings.TrimSpace(*in.Note)
	}
	if in.ProjectID != nil {
		k.ProjectID = strings.TrimSpace(*in.ProjectID)
		if k.ProjectID == "" {
			k.ProjectID = store.DefaultProjectID
		}
	}
	if in.Status != nil {
		k.Status = *in.Status
	}
	if in.Models != nil {
		k.Models = in.Models
	}
	if in.Priority != nil {
		k.Priority = *in.Priority
	}
	for _, p := range []struct {
		src *int
		dst *int
	}{{in.RPMLimit, &k.RPMLimit}, {in.TPMLimit, &k.TPMLimit}, {in.MaxConcurrency, &k.MaxConcurrency}, {in.MaxTokensCap, &k.MaxTokensCap}} {
		if p.src != nil {
			*p.dst = *p.src
		}
	}
	for _, p := range []struct {
		src *int64
		dst *int64
	}{{in.DailyTokenLimit, &k.DailyTokenLimit}, {in.MonthlyTokenLimit, &k.MonthlyTokenLimit}, {in.TokenQuota, &k.TokenQuota}} {
		if p.src != nil {
			*p.dst = *p.src
		}
	}
	if in.IPAllowlist != nil {
		k.IPAllowlist = []string{}
		for _, e := range in.IPAllowlist {
			if e = strings.TrimSpace(e); e == "" {
				continue
			}
			if !gateway.ValidIPEntry(e) {
				return "IP 白名单格式错误: " + e
			}
			k.IPAllowlist = append(k.IPAllowlist, e)
		}
	}
	if len(in.ExpiresAt) > 0 {
		if string(in.ExpiresAt) == "null" {
			k.ExpiresAt = nil
		} else {
			var t time.Time
			if json.Unmarshal(in.ExpiresAt, &t) != nil {
				return "expires_at 格式错误"
			}
			k.ExpiresAt = &t
		}
	}
	switch {
	case k.Name == "" || charsExceeds(k.Name, 100):
		return "名称不能为空且不超过 100 字符"
	case utf8.RuneCountInString(k.Group) > 50:
		return "分组不超过 50 字"
	case utf8.RuneCountInString(k.Note) > 500:
		return "备注不超过 500 字"
	case k.Status != "active" && k.Status != "disabled":
		return "status 只能是 active 或 disabled"
	case k.Priority != "high" && k.Priority != "normal" && k.Priority != "low":
		return "priority 只能是 high、normal 或 low"
	case k.RPMLimit < 0 || k.TPMLimit < 0 || k.MaxConcurrency < 0 || k.MaxTokensCap < 0 ||
		k.DailyTokenLimit < 0 || k.MonthlyTokenLimit < 0 || k.TokenQuota < 0:
		return "限额不能为负数"
	case len(k.IPAllowlist) > 100:
		return "IP 白名单最多 100 条"
	}
	return ""
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	keys, err := s.Store.ListKeys(r.Context(), r.URL.Query().Get("project_id"), sc.ids(), period())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": keys})
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	var in keyInput
	if !decode(w, r, &in) {
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	k, secret, kerr := s.newKey(r.Context(), sc, in)
	if kerr != nil {
		kerr.write(w)
		return
	}
	s.audit(r, "key.create", "key", k.ID, map[string]any{"name": k.Name, "project_id": k.ProjectID, "prefix": k.Prefix})
	writeJSON(w, http.StatusCreated, map[string]any{"key": k, "secret": secret})
}

// apiErr is a handler-independent error so single and bulk endpoints share
// validation and permission checks.
type apiErr struct {
	status        int
	code, message string
}

func (e *apiErr) Error() string { return e.code + ": " + e.message }

func (e *apiErr) write(w http.ResponseWriter) {
	if e.status == http.StatusInternalServerError {
		writeError(w, e.status, "internal", "服务器内部错误")
		return
	}
	writeError(w, e.status, e.code, e.message)
}

// newKey validates in for the caller's scope, stores a new key and returns
// it with its one-time secret.
func (s *Server) newKey(ctx context.Context, sc scope, in keyInput) (*store.APIKey, string, *apiErr) {
	in.Status = nil
	k := &store.APIKey{ID: newID("key_"), Status: "active", Priority: "normal", ProjectID: store.DefaultProjectID,
		Models: []string{}, IPAllowlist: []string{}}
	if sc.user.Role != "admin" {
		in.Priority = nil // only admins grant scheduling priority
		if in.ProjectID == nil {
			return nil, "", &apiErr{http.StatusBadRequest, "invalid", "请选择项目"}
		}
	}
	k.CreatedBy = sc.user.ID
	if msg := in.apply(k); msg != "" {
		return nil, "", &apiErr{http.StatusBadRequest, "invalid", msg}
	}
	if !sc.sees(k.ProjectID) {
		return nil, "", &apiErr{http.StatusForbidden, "forbidden", "不能在该项目下创建 Key"}
	}
	secret := newKeySecret()
	k.KeyHash = gateway.HashKey(secret)
	k.Prefix = secret[:11]
	k.SecretEnc = s.sealSecret(k.ID, secret)
	if err := s.Store.CreateKey(ctx, k); err != nil {
		var pgErr *pgconn.PgError
		switch {
		case errors.As(err, &pgErr) && pgErr.Code == "23505":
			return nil, "", &apiErr{http.StatusConflict, "conflict", "名称已存在"}
		case errors.As(err, &pgErr) && pgErr.Code == "23503":
			return nil, "", &apiErr{http.StatusBadRequest, "invalid_reference", "引用的项目不存在"}
		}
		slog.Error("create key", "err", err)
		return nil, "", &apiErr{status: http.StatusInternalServerError}
	}
	created, err := s.Store.GetKey(ctx, k.ID, period())
	if err != nil {
		slog.Error("create key", "err", err)
		return nil, "", &apiErr{status: http.StatusInternalServerError}
	}
	return created, secret, nil
}

func newKeySecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "sk-rst-" + base64.RawURLEncoding.EncodeToString(b)
}

// regenerateKey gives a key a new secret and returns it once; the old secret
// stops working at once. The key keeps its ID, settings and usage. Like
// viewing a secret, only the key's creator or an admin may do it: a member
// managing the project must not obtain a working secret for a key an admin
// configured.
func (s *Server) regenerateKey(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	k, err := s.Store.GetKey(r.Context(), r.PathValue("id"), period())
	if errors.Is(err, store.ErrNotFound) || (err == nil && !sc.canManageKey(k)) {
		writeError(w, http.StatusNotFound, "not_found", "记录不存在")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	if sc.user.Role != "admin" && k.CreatedBy != sc.user.ID {
		writeError(w, http.StatusForbidden, "not_creator", "只有 Key 的创建者和管理员可以重新生成")
		return
	}
	secret := newKeySecret()
	if err := s.Store.SetKeySecret(r.Context(), k.ID, gateway.HashKey(secret), secret[:11], s.sealSecret(k.ID, secret)); err != nil {
		storeError(w, err)
		return
	}
	s.Catalog.Invalidate() // the old secret must stop authenticating now
	updated, err := s.Store.GetKey(r.Context(), k.ID, period())
	if err != nil {
		internalError(w, err)
		return
	}
	s.audit(r, "key.regenerate", "key", k.ID, map[string]string{"name": k.Name, "old_prefix": k.Prefix, "prefix": updated.Prefix})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"key": updated, "secret": secret})
}

func (s *Server) updateKey(w http.ResponseWriter, r *http.Request) {
	var in keyInput
	if !decode(w, r, &in) {
		return
	}
	k, err := s.Store.GetKey(r.Context(), r.PathValue("id"), period())
	if err != nil {
		storeError(w, err)
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	if !sc.canManageKey(k) {
		writeError(w, http.StatusNotFound, "not_found", "记录不存在")
		return
	}
	old := *k
	if in.MigrateUsage && sc.user.Role != "admin" {
		writeError(w, http.StatusForbidden, "admin_only", "只有管理员可以迁移历史用量")
		return
	}
	if sc.user.Role != "admin" {
		in.Priority = nil
	}
	if msg := in.apply(k); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	if sc.user.Role != "admin" {
		if msg := tightenOnly(&old, k); msg != "" {
			writeError(w, http.StatusForbidden, "admin_only", msg)
			return
		}
	}
	if !sc.sees(k.ProjectID) {
		writeError(w, http.StatusForbidden, "forbidden", "不能把 Key 移到该项目")
		return
	}
	if err := s.Store.UpdateKey(r.Context(), k); err != nil {
		storeError(w, err)
		return
	}
	s.Catalog.Invalidate()
	s.audit(r, "key.update", "key", k.ID, in)
	if in.MigrateUsage {
		moved, err := s.Store.MoveKeyUsage(r.Context(), k.ID, k.ProjectID)
		if moved.DailyRows > 0 || moved.Logs > 0 {
			s.audit(r, "key.usage_migrate", "key", k.ID, map[string]any{
				"from_projects": moved.FromProjects, "to_project": k.ProjectID, "old_project": old.ProjectID,
				"daily_rows": moved.DailyRows, "logs": moved.Logs, "tokens": moved.Tokens, "cost": moved.Cost,
				"complete": err == nil,
			})
		}
		if err != nil {
			slog.Error("key usage migrate", "key", k.ID, "err", err)
			writeError(w, http.StatusInternalServerError, "migrate_failed", "Key 已保存，但迁移历史用量未完成，请重新保存并勾选迁移历史用量")
			return
		}
	}
	updated, err := s.Store.GetKey(r.Context(), k.ID, period())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": updated})
}

func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	k, err := s.Store.GetKey(r.Context(), id, period())
	if err != nil {
		storeError(w, err)
		return
	}
	if !sc.canManageKey(k) {
		writeError(w, http.StatusNotFound, "not_found", "记录不存在")
		return
	}
	if err := s.Store.DeleteKey(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	s.Catalog.Invalidate()
	s.audit(r, "key.delete", "key", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

// tightenOnly reports why a non-admin change loosens a limit an admin set:
// members may disable, restrict or lower, never re-enable, widen or raise.
func tightenOnly(old, k *store.APIKey) string {
	if old.Status == "disabled" && k.Status == "active" {
		return "只有管理员可以重新启用 Key"
	}
	if len(old.Models) > 0 {
		if len(k.Models) == 0 {
			return "不能放开模型限制"
		}
		for _, m := range k.Models {
			if !slices.Contains(old.Models, m) {
				return "不能增加可用模型：" + m
			}
		}
	}
	if len(old.IPAllowlist) > 0 {
		if len(k.IPAllowlist) == 0 {
			return "不能取消 IP 白名单"
		}
		for _, e := range k.IPAllowlist {
			if !slices.Contains(old.IPAllowlist, e) {
				return "不能向 IP 白名单添加地址：" + e
			}
		}
	}
	for _, l := range []struct {
		name     string
		old, new int64
	}{
		{"每分钟请求数", int64(old.RPMLimit), int64(k.RPMLimit)}, {"每分钟 Token 数", int64(old.TPMLimit), int64(k.TPMLimit)},
		{"最大并发", int64(old.MaxConcurrency), int64(k.MaxConcurrency)}, {"单次最大输出", int64(old.MaxTokensCap), int64(k.MaxTokensCap)},
		{"日预算", old.DailyTokenLimit, k.DailyTokenLimit}, {"月预算", old.MonthlyTokenLimit, k.MonthlyTokenLimit},
		{"总额度", old.TokenQuota, k.TokenQuota},
	} {
		if l.old > 0 && (l.new == 0 || l.new > l.old) {
			return "不能调高或取消" + l.name + "（只能调低）"
		}
	}
	if old.ExpiresAt != nil && (k.ExpiresAt == nil || k.ExpiresAt.After(*old.ExpiresAt)) {
		return "不能延长或取消到期时间"
	}
	return ""
}
