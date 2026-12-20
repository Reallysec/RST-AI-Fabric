// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	mcpProbeTimeout  = 20 * time.Second
	mcpProbeMaxTools = 1000
)

// MCPTool is a tool a server offers.
type MCPTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// MCPProbe is the outcome of a connection test.
type MCPProbe struct {
	ProtocolVersion string    `json:"protocol_version"`
	Tools           []MCPTool `json:"tools"` // all of them, before the allowlist
}

// ProbeMCP connects to s as a client and lists its tools: first with the
// stateless revision, then, as the spec describes for older servers, with the
// initialize handshake.
func (g *Gateway) ProbeMCP(ctx context.Context, s *store.MCPServer) (*MCPProbe, error) {
	ctx, cancel := context.WithTimeout(ctx, mcpProbeTimeout)
	defer cancel()
	header, value, secrets, err := g.MCP.credential(s)
	if err != nil {
		return nil, errors.New("cannot read the stored credential; enter it again")
	}
	p := &mcpProbe{g: g, server: s, authHeader: header, authValue: value, secrets: secrets, version: mcpStateless}
	out, err := p.listTools(ctx)
	if err == nil || !errors.Is(err, errOtherEra) {
		return out, err
	}
	return p.handshake(ctx)
}

// errOtherEra: the server did not take the stateless request, but may take a handshake.
var errOtherEra = errors.New("the server does not answer MCP requests at this address")

type mcpProbe struct {
	g                     *Gateway
	server                *store.MCPServer
	authHeader, authValue string
	secrets               []string
	version, session      string
	nextID                int
}

func (p *mcpProbe) handshake(ctx context.Context) (*MCPProbe, error) {
	p.version = ""
	res, err := p.call(ctx, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "rst-ai-fabric", "version": "1"}})
	if err != nil {
		return nil, err
	}
	p.version, _ = res["protocolVersion"].(string)
	if p.session != "" {
		defer func() { // do not leave a session behind on the server
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			if resp, err := p.send(ctx, http.MethodDelete, nil, ""); err == nil {
				resp.Body.Close()
			}
		}()
	}
	body, _ := marshalNoEscape(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	resp, err := p.send(ctx, http.MethodPost, body, "")
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	return p.listTools(ctx)
}

func (p *mcpProbe) listTools(ctx context.Context) (*MCPProbe, error) {
	out := &MCPProbe{ProtocolVersion: p.version, Tools: []MCPTool{}}
	cursor := ""
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		if p.version == mcpStateless {
			params["_meta"] = map[string]any{mcpMetaVersion: mcpStateless, mcpMetaCaps: map[string]any{},
				"io.modelcontextprotocol/clientInfo": map[string]any{"name": "rst-ai-fabric", "version": "1"}}
		}
		res, err := p.call(ctx, "tools/list", params)
		if err != nil {
			return nil, err
		}
		list, ok := res["tools"].([]any)
		if !ok {
			return nil, errors.New("the server's tools/list answer has no tools")
		}
		for _, t := range list {
			tool, _ := t.(map[string]any)
			name, _ := tool["name"].(string)
			desc, _ := tool["description"].(string)
			if name != "" {
				out.Tools = append(out.Tools, MCPTool{Name: name, Description: truncateRunes(desc, 300)})
			}
		}
		next, _ := res["nextCursor"].(string)
		if next == "" || next == cursor || len(list) == 0 || len(out.Tools) >= mcpProbeMaxTools {
			return out, nil
		}
		cursor = next
	}
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (p *mcpProbe) send(ctx context.Context, method string, body []byte, rpcMethod string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, p.server.URL, bytes.NewReader(body))
	if err != nil {
		return nil, withoutURL(err)
	}
	h := req.Header
	h.Set("User-Agent", "RST-AI-Fabric")
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "application/json, text/event-stream")
	if p.version != "" {
		h.Set("Mcp-Protocol-Version", p.version)
	}
	if p.version == mcpStateless {
		h.Set("Mcp-Method", rpcMethod)
	}
	if p.session != "" {
		h.Set("Mcp-Session-Id", p.session)
	}
	if p.authHeader != "" {
		h.Set(p.authHeader, p.authValue)
	}
	resp, err := p.g.mcpClient().Do(req)
	return resp, withoutURL(err)
}

// call sends one request and returns its result.
func (p *mcpProbe) call(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	p.nextID++
	body, err := marshalNoEscape(map[string]any{"jsonrpc": "2.0", "id": p.nextID, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	resp, err := p.send(ctx, http.MethodPost, body, method)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("the server refused the credential (HTTP %d)", resp.StatusCode)
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return nil, fmt.Errorf("the server redirects (HTTP %d); enter the final address", resp.StatusCode)
	}
	if method == "initialize" {
		if id := resp.Header.Get("Mcp-Session-Id"); len(id) <= mcpMaxSessionID {
			p.session = id
		}
	}
	m, err := p.answer(resp)
	switch {
	case err != nil && p.version == mcpStateless:
		return nil, errOtherEra
	case err != nil && resp.StatusCode/100 != 2:
		return nil, fmt.Errorf("%w (HTTP %d)", errOtherEra, resp.StatusCode)
	case err != nil:
		return nil, err
	case m.err != nil && p.version == mcpStateless:
		return nil, errOtherEra
	case m.err != nil:
		text, _ := redact(errorText(m), p.secrets).(string)
		return nil, errors.New(truncateRunes(text, 300))
	}
	res, ok := redact(m.result, p.secrets).(map[string]any)
	if !ok {
		return nil, errors.New("the server's answer has no result")
	}
	return res, nil
}

// answer reads the response to the last request from a JSON or SSE body.
func (p *mcpProbe) answer(resp *http.Response) (*mcpMessage, error) {
	want := fmt.Sprintf("n%d", p.nextID)
	body := io.LimitReader(resp.Body, mcpMaxMessage)
	if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt != "text/event-stream" {
		raw, err := io.ReadAll(body)
		if err != nil {
			return nil, err
		}
		msgs, _, perr := parseMessages(raw)
		if perr != nil {
			return nil, perr
		}
		if m := msgs[0]; m.isResponse() && (m.idKey() == want || m.err != nil) {
			return m, nil
		}
		return nil, errors.New("the server's answer does not match the request")
	}
	events := newSSEReader(body)
	for {
		ev, err := events.next()
		if err != nil {
			return nil, errors.New("the server's stream ended without an answer")
		}
		msgs, _, perr := parseMessages(ev.data)
		if perr != nil {
			continue
		}
		for _, m := range msgs {
			if m.isResponse() && m.idKey() == want {
				return m, nil
			}
		}
	}
}
