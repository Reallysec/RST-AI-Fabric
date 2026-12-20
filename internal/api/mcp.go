// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// registerMCP mounts the console side of the MCP gateway (gateway/mcp.go).
func (s *Server) registerMCP(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mcp/servers", s.user(s.listMCPServers))
	mux.HandleFunc("POST /api/mcp/servers", s.admin(s.createMCPServer))
	mux.HandleFunc("PATCH /api/mcp/servers/{id}", s.admin(s.updateMCPServer))
	mux.HandleFunc("DELETE /api/mcp/servers/{id}", s.admin(s.deleteMCPServer))
	mux.HandleFunc("POST /api/mcp/servers/{id}/test", s.admin(s.testMCPServer))
	mux.HandleFunc("GET /api/mcp/calls", s.admin(s.listMCPCalls))
	mux.HandleFunc("GET /api/mcp/calls/{id}/arguments", s.admin(s.mcpCallArguments))
}

// listMCPServers returns every server to admins and viewers. Members see the
// enabled servers their projects may use, without address and credentials.
func (s *Server) listMCPServers(w http.ResponseWriter, r *http.Request) {
	if currentUser(r).Role == "auditor" { // reviews activity, has nothing to connect
		writeError(w, http.StatusForbidden, "forbidden", "需要管理员权限")
		return
	}
	sc, ok := s.scopeOr500(w, r)
	if !ok {
		return
	}
	list, err := s.Store.ListMCPServers(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	if !hidesInfrastructure(sc.user) {
		if sc.user.Role != "admin" {
			for _, m := range list {
				m.URL, _, _ = strings.Cut(m.URL, "?") // some servers take a token there
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": list})
		return
	}
	items := []*store.MCPServer{}
	for _, m := range list {
		mine := slices.DeleteFunc(slices.Clone(m.ProjectIDs), func(id string) bool { return !sc.sees(id) })
		if m.Enabled && len(mine) > 0 {
			items = append(items, &store.MCPServer{ID: m.ID, Name: m.Name, Description: m.Description, Enabled: true,
				AllowedTools: m.AllowedTools, ProjectIDs: mine, CreatedAt: m.CreatedAt})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type mcpServerInput struct {
	Name         *string         `json:"name"`
	Description  *string         `json:"description"`
	URL          *string         `json:"url"`
	AuthType     *string         `json:"auth_type"`
	AuthHeader   *string         `json:"auth_header"`
	Credential   *string         `json:"credential"` // write-only; absent or "" keeps the stored one
	Enabled      *bool           `json:"enabled"`
	AllowedTools json.RawMessage `json:"allowed_tools"` // null = every tool
	ProjectIDs   []string        `json:"project_ids"`
}

var (
	mcpNameRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	headerRE    = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]{1,100}$`)
	printableRE = regexp.MustCompile(`^[\x20-\x7e]+$`)
	// Headers the gateway sets itself, or that change how a request is read.
	mcpReservedHeaders = []string{"accept", "accept-encoding", "connection", "content-encoding", "content-length", "content-type", "host",
		"last-event-id", "te", "trailer", "transfer-encoding", "upgrade", "user-agent"}
)

// apply merges the input into m and validates the result ("" = valid).
func (in *mcpServerInput) apply(m *store.MCPServer) string {
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = strings.TrimSpace(*src)
		}
	}
	set(&m.Name, in.Name)
	set(&m.Description, in.Description)
	set(&m.URL, in.URL)
	set(&m.AuthType, in.AuthType)
	set(&m.AuthHeader, in.AuthHeader)
	if in.Enabled != nil {
		m.Enabled = *in.Enabled
	}
	if in.ProjectIDs != nil {
		m.ProjectIDs = in.ProjectIDs
	}
	if len(in.AllowedTools) > 0 {
		m.AllowedTools = nil
		if json.Unmarshal(in.AllowedTools, &m.AllowedTools) != nil {
			return "allowed_tools 必须是工具名数组或 null"
		}
	}
	if m.AuthType != "header" {
		m.AuthHeader = ""
	}
	u, err := url.Parse(m.URL)
	header := strings.ToLower(m.AuthHeader)
	switch {
	case !mcpNameRE.MatchString(m.Name):
		return "名称只能用小写字母、数字和 -，以字母或数字开头，最多 63 个字符"
	case charsExceeds(m.Description, 500):
		return "说明不超过 500 个字符"
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(m.URL) > 2000:
		return "MCP 服务地址必须是 http(s) URL，例如 http://10.0.0.8:3000/mcp"
	case u.User != nil:
		return "MCP 服务地址里不能带用户名和密码，请填到认证信息"
	case m.AuthType != "none" && m.AuthType != "bearer" && m.AuthType != "header":
		return "认证方式只能是 none、bearer 或 header"
	case m.AuthType == "header" && !headerRE.MatchString(m.AuthHeader):
		return "请填写有效的请求头名称，例如 X-Api-Key"
	case slices.Contains(mcpReservedHeaders, header) || strings.HasPrefix(header, "mcp-"):
		return "这个请求头由网关使用，不能作为认证请求头"
	case len(m.AllowedTools) > 1000 || len(m.ProjectIDs) > 1000:
		return "工具或项目数量过多"
	}
	for _, t := range m.AllowedTools {
		if t == "" || charsExceeds(t, 200) {
			return "工具名不能为空，且不超过 200 个字符"
		}
	}
	return ""
}

func (s *Server) saveMCPServer(w http.ResponseWriter, r *http.Request, m *store.MCPServer, create bool) {
	var in mcpServerInput
	if !decode(w, r, &in) {
		return
	}
	old := *m
	if msg := in.apply(m); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	credential := ""
	if in.Credential != nil {
		credential = strings.TrimSpace(*in.Credential)
	}
	switch {
	case m.AuthType == "none":
		m.CredentialEnc = ""
	case credential != "":
		// Short values would also be cut out of ordinary text when the
		// gateway removes the credential from answers.
		if len(credential) < 8 || len(credential) > 4096 || !printableRE.MatchString(credential) {
			writeError(w, http.StatusBadRequest, "invalid", "认证信息需为 8–4096 个可打印的 ASCII 字符")
			return
		}
		if s.Secrets == nil {
			writeError(w, http.StatusServiceUnavailable, "vault_unavailable", "加密密钥不可用，无法保存认证信息，请检查服务日志")
			return
		}
		m.CredentialEnc = s.Secrets.Seal(credential, gateway.MCPCredentialAAD(m.ID))
	case m.CredentialEnc == "":
		writeError(w, http.StatusBadRequest, "secret_required", "请填写认证信息")
		return
	case !keepSecretFor(old.CredentialEnc, mcpEndpoint(&old), mcpEndpoint(m)):
		writeError(w, http.StatusBadRequest, "secret_required", "服务地址或认证方式已更改，请重新填写认证信息")
		return
	}
	if err := s.Store.SaveMCPServer(r.Context(), m, create); err != nil {
		storeError(w, err)
		return
	}
	s.Gateway.MCP.Invalidate()
	action, status := "mcp_server.update", http.StatusOK
	if create {
		action, status = "mcp_server.create", http.StatusCreated
	}
	// The query is left out: some servers take a token there.
	address, _, _ := strings.Cut(m.URL, "?")
	s.audit(r, action, "mcp_server", m.ID, map[string]any{"name": m.Name, "url": address, "auth_type": m.AuthType, "enabled": m.Enabled,
		"allowed_tools": m.AllowedTools, "project_ids": m.ProjectIDs, "credential_changed": m.CredentialEnc != old.CredentialEnc})
	saved, err := s.Store.GetMCPServer(r.Context(), m.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, status, map[string]any{"server": saved})
}

// mcpEndpoint is what a credential was entered for (see keepSecretFor).
func mcpEndpoint(m *store.MCPServer) string {
	u, err := url.Parse(m.URL)
	if err != nil {
		return ""
	}
	return strings.Join([]string{u.Scheme, u.Host, m.AuthType, strings.ToLower(m.AuthHeader)}, "\n")
}

func (s *Server) createMCPServer(w http.ResponseWriter, r *http.Request) {
	s.saveMCPServer(w, r, &store.MCPServer{ID: newID("mcp_"), AuthType: "none", Enabled: true, ProjectIDs: []string{}}, true)
}

func (s *Server) updateMCPServer(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.GetMCPServer(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	s.saveMCPServer(w, r, m, false)
}

func (s *Server) deleteMCPServer(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.GetMCPServer(r.Context(), r.PathValue("id"))
	if err == nil {
		err = s.Store.DeleteMCPServer(r.Context(), m.ID)
	}
	if err != nil {
		storeError(w, err)
		return
	}
	s.Gateway.MCP.Invalidate()
	s.audit(r, "mcp_server.delete", "mcp_server", m.ID, map[string]string{"name": m.Name})
	w.WriteHeader(http.StatusNoContent)
}

// testMCPServer connects to a saved server and lists all its tools, so an
// admin can pick the ones to allow.
func (s *Server) testMCPServer(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.GetMCPServer(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	start := time.Now()
	probe, err := s.Gateway.ProbeMCP(r.Context(), m)
	out := map[string]any{"ok": err == nil, "latency_ms": time.Since(start).Milliseconds(), "tools": []gateway.MCPTool{}, "protocol_version": ""}
	if err != nil {
		out["error"] = err.Error()
	} else {
		out["tools"], out["protocol_version"] = probe.Tools, probe.ProtocolVersion
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listMCPCalls(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.MCPCallFilter{ServerID: q.Get("server_id"), ProjectID: q.Get("project_id"), Status: q.Get("status")}
	f.Page, f.PageSize = pageParams(r)
	var ok bool
	if f.From, f.To, ok = timeRange(w, r); !ok {
		return
	}
	items, total, err := s.Store.ListMCPCalls(r.Context(), f)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) mcpCallArguments(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "无效的日志 ID")
		return
	}
	args, truncated, err := s.Store.MCPCallArguments(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	s.audit(r, "mcp_call.view_content", "mcp_call", r.PathValue("id"), nil)
	writeJSON(w, http.StatusOK, map[string]any{"arguments": args, "truncated": truncated})
}
