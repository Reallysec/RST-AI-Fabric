// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/release"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// updateResponse is GET /api/system/update: the checker status plus the
// release notes in the caller's language.
type updateResponse struct {
	release.Status
	Notes string `json:"notes"`
	// Versions are the notes of every version after the current one, newest first.
	Versions []release.NotesView `json:"versions,omitempty"`
}

func (s *Server) updateStatus(w http.ResponseWriter, st release.Status) updateResponse {
	if s.Updates == nil {
		st = release.Status{Current: s.System.Version}
	}
	resp := updateResponse{Status: st}
	if st.Manifest != nil {
		resp.Notes = st.Manifest.Notes(isEnglish(w))
		if st.UpdateAvailable {
			resp.Versions = release.NotesViews(st.Manifest.NotesSince(st.Current), isEnglish(w))
		}
	}
	return resp
}

// getUpdate: GET /api/system/update. Never makes a network request.
func (s *Server) getUpdate(w http.ResponseWriter, r *http.Request) {
	var st release.Status
	if s.Updates != nil {
		st = s.Updates.Status()
	}
	writeJSON(w, http.StatusOK, s.updateStatus(w, st))
}

// checkUpdate: POST /api/system/update/check. Fetches the signed manifest now
// (rate-limited); with RST_FABRIC_UPDATE_URL empty it makes no request.
func (s *Server) checkUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Updates == nil || !s.Updates.Enabled() {
		writeError(w, http.StatusConflict, "update_check_disabled", "在线更新检查已关闭（RST_FABRIC_UPDATE_URL 为空）")
		return
	}
	st, ok := s.Updates.ForceCheck(r.Context())
	if !ok {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "检查过于频繁，请稍后再试")
		return
	}
	s.audit(r, "system.update_check", "system", "update", map[string]any{
		"latest": st.Latest, "update_available": st.UpdateAvailable, "error_code": st.ErrorCode,
	})
	writeJSON(w, http.StatusOK, s.updateStatus(w, st))
}

// agentUpdate is advertised in the heartbeat response.
type agentUpdate struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	// ReleaseSig binds version, os, arch and sha256 (release.PurposeAgent);
	// agents from 1.2.8 on refuse an update without it. Older agents ignore it.
	ReleaseSig string `json:"release_sig,omitempty"`
}

// agentUpdateFor offers the bundled, signed agent binary for the node's
// platform when its version differs from what the agent runs. The agent
// itself decides whether to take it (it only moves forward).
func agentUpdateFor(b *release.AgentBundle, info store.NodeInfo) *agentUpdate {
	if info.Cluster != nil { // updated with its Helm chart
		return nil
	}
	bin := b.For(info.OS, info.Arch)
	if bin == nil || info.AgentVersion == "" || bin.Version == info.AgentVersion {
		return nil
	}
	return &agentUpdate{Version: bin.Version, SHA256: bin.SHA256, Size: bin.Size, ReleaseSig: bin.ReleaseSig}
}

// nodeByToken resolves the node token in the Authorization header.
func (s *Server) nodeByToken(w http.ResponseWriter, r *http.Request) *store.Node {
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	secret = strings.TrimSpace(secret)
	if !ok || !strings.HasPrefix(secret, nodeTokenPrefix) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "missing node token")
		return nil
	}
	lookup := s.lookupNode
	if lookup == nil {
		lookup = s.Store.NodeByToken
	}
	n, err := lookup(r.Context(), gateway.HashKey(secret))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "unknown node token")
		return nil
	}
	if err != nil {
		internalError(w, err)
		return nil
	}
	return n
}

func (s *Server) agentBinaryFor(w http.ResponseWriter, r *http.Request) *release.AgentBinary {
	if s.nodeByToken(w, r) == nil {
		return nil
	}
	q := r.URL.Query()
	bin := s.Agents.For(q.Get("os"), q.Get("arch"))
	if bin == nil {
		writeError(w, http.StatusNotFound, "not_found", "no signed agent binary for this platform")
		return nil
	}
	w.Header().Set("X-Agent-Version", bin.Version)
	w.Header().Set("X-Agent-SHA256", bin.SHA256)
	w.Header().Set("Cache-Control", "no-store")
	return bin
}

// agentBinary: GET /api/agent/binary?os=&arch= (node token). Streams the
// bundled agent binary; the agent verifies size, SHA-256 and signature.
func (s *Server) agentBinary(w http.ResponseWriter, r *http.Request) {
	bin := s.agentBinaryFor(w, r)
	if bin == nil {
		return
	}
	f, err := os.Open(bin.Path)
	if err != nil {
		internalError(w, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// agentBinarySig: GET /api/agent/binary.sig?os=&arch= (node token).
func (s *Server) agentBinarySig(w http.ResponseWriter, r *http.Request) {
	bin := s.agentBinaryFor(w, r)
	if bin == nil {
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(bin.Sig)
}

// nodeLookup is the token lookup used by agent endpoints (tests replace it).
type nodeLookup func(ctx context.Context, tokenHash string) (*store.Node, error)
