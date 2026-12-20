// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	tokenPrefix    = "fab_"
	settingSafety  = "content_safety"
	maxSafetyWords = 10000
)

// tokenUser authenticates "Authorization: Bearer fab_..." for automation.
func (s *Server) tokenUser(ctx context.Context, r *http.Request) (*store.User, bool, error) {
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(secret, tokenPrefix) {
		return nil, false, nil
	}
	t, err := s.Store.TokenByHash(ctx, gateway.HashKey(strings.TrimSpace(secret)))
	if errors.Is(err, store.ErrNotFound) {
		return nil, true, nil
	}
	if err != nil {
		return nil, true, err
	}
	return &store.User{ID: "token:" + t.ID, Username: "token:" + t.Name, Role: t.Role, MFAEnabled: true}, true, nil
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListTokens(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name      string     `json:"name"`
		Role      string     `json:"role"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	switch {
	case in.Name == "" || charsExceeds(in.Name, 100):
		writeError(w, http.StatusBadRequest, "invalid", "名称不能为空且不超过 100 字符")
		return
	case in.Role != "admin" && in.Role != "viewer" && in.Role != "auditor":
		writeError(w, http.StatusBadRequest, "invalid", "角色只能是 admin、viewer 或 auditor")
		return
	case in.ExpiresAt != nil && in.ExpiresAt.Before(time.Now()):
		writeError(w, http.StatusBadRequest, "invalid", "到期时间必须晚于现在")
		return
	}
	if !s.assignable(w, in.Role) {
		return
	}
	// Bind the token to the human admin behind this request; a token created
	// with another token inherits that token's owner.
	u := currentUser(r)
	ownerID := u.ID
	if tokID, ok := strings.CutPrefix(u.ID, "token:"); ok {
		id, err := s.Store.TokenOwner(r.Context(), tokID)
		if err != nil {
			internalError(w, err)
			return
		}
		ownerID = id
	}
	b := make([]byte, 30)
	_, _ = rand.Read(b)
	secret := tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	t := &store.APIToken{ID: newID("tok_"), Name: in.Name, TokenHash: gateway.HashKey(secret), Prefix: secret[:10],
		Role: in.Role, CreatedBy: u.Username, CreatedByID: ownerID, ExpiresAt: in.ExpiresAt, Active: true}
	if err := s.Store.CreateToken(r.Context(), t); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "token.create", "token", t.ID, map[string]string{"name": t.Name, "role": t.Role})
	writeJSON(w, http.StatusCreated, map[string]any{"token": t, "secret": secret})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteToken(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "token.delete", "token", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- content safety ----------

// LoadSafety applies the stored content-safety policy to the gateway.
func (s *Server) LoadSafety(ctx context.Context) error {
	c := gateway.SafetyConfig{Action: "block", Words: []string{}}
	if err := s.Store.GetSetting(ctx, settingSafety, &c); err != nil {
		return err
	}
	s.applySafety(c)
	return nil
}

func (s *Server) getSafety(w http.ResponseWriter, r *http.Request) {
	c := gateway.SafetyConfig{Action: "block", Words: []string{}}
	if err := s.Store.GetSetting(r.Context(), settingSafety, &c); err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewSafety(c))
}

func (s *Server) putSafety(w http.ResponseWriter, r *http.Request) {
	var body safetyInput
	if !decode(w, r, &body) {
		return
	}
	in, code, msg, err := s.mergeGuard(r.Context(), body) // guard.go
	if err != nil {
		internalError(w, err)
		return
	}
	if msg != "" {
		writeError(w, http.StatusBadRequest, code, msg)
		return
	}
	if ok, err := s.keepAdvanced(r.Context(), &in); err != nil {
		internalError(w, err)
		return
	} else if !ok {
		writeError(w, http.StatusForbidden, "license_required", "这是企业版功能，需要有效的 License")
		return
	}
	if in.Action != "block" && in.Action != "mask" {
		writeError(w, http.StatusBadRequest, "invalid", "action 只能是 block 或 mask")
		return
	}
	words := []string{}
	seen := map[string]bool{}
	for _, wd := range in.Words {
		if wd = strings.TrimSpace(wd); wd != "" && !seen[wd] {
			seen[wd] = true
			words = append(words, wd)
		}
	}
	if len(words) > maxSafetyWords {
		writeError(w, http.StatusBadRequest, "invalid", "敏感词最多 "+strconv.Itoa(maxSafetyWords)+" 个")
		return
	}
	in.Words = words
	if msg, err := s.normalizePII(r.Context(), &in); err != nil || msg != "" {
		if err != nil {
			internalError(w, err)
		} else {
			writeError(w, http.StatusBadRequest, "invalid", msg)
		}
		return
	}
	if err := s.Store.PutSetting(r.Context(), settingSafety, in); err != nil {
		internalError(w, err)
		return
	}
	s.applySafety(in)
	s.audit(r, "content_safety.update", "settings", settingSafety, guardAudit(map[string]any{"enabled": in.Enabled, "action": in.Action, "words": len(words), "pii": piiAudit(in.PII)}, in))
	writeJSON(w, http.StatusOK, viewSafety(in))
}

// ---------- conversation content ----------

func (s *Server) logContent(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "无效的日志 ID")
		return
	}
	c, err := s.Store.LogContent(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "该请求没有留存内容")
			return
		}
		internalError(w, err)
		return
	}
	s.audit(r, "log.view_content", "log", r.PathValue("id"), nil)
	writeJSON(w, http.StatusOK, c)
}
