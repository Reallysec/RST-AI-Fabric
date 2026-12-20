// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Response cache settings of a model, and clearing its cache (the cache
// itself is gateway/respcache.go).

func (s *Server) registerCache(mux *http.ServeMux) {
	mux.HandleFunc("DELETE /api/models/{id}/cache", s.admin(s.clearModelCache))
}

// cacheInput is the cache part of modelInput.
type cacheInput struct {
	CacheMode *string `json:"cache_mode"`
	CacheTTL  *int    `json:"cache_ttl"`
}

// apply sets the given fields on m and checks the result.
func (in *cacheInput) apply(m *store.Model) string {
	if in.CacheMode != nil {
		m.CacheMode = strings.TrimSpace(*in.CacheMode)
	}
	if in.CacheTTL != nil {
		m.CacheTTL = *in.CacheTTL
	} else if m.CacheTTL == 0 { // a new model
		m.CacheTTL = gateway.DefaultCacheTTL
	}
	switch {
	case m.CacheMode != "" && m.CacheMode != gateway.CacheExact && m.CacheMode != gateway.CacheReworded:
		return "缓存模式只能是空（关闭）、exact 或 reworded"
	case m.CacheTTL < gateway.MinCacheTTL || m.CacheTTL > gateway.MaxCacheTTL:
		return fmt.Sprintf("缓存有效期需在 %d–%d 秒之间", gateway.MinCacheTTL, gateway.MaxCacheTTL)
	}
	return ""
}

// clearModelCache drops the answers cached for one model.
func (s *Server) clearModelCache(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.GetModel(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	n := s.Gateway.Cache.PurgeModel(m.ID)
	s.audit(r, "model.cache_clear", "model", m.ID, map[string]any{"name": m.Name, "cleared": n})
	writeJSON(w, http.StatusOK, map[string]int{"cleared": n})
}
