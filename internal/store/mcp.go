// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// MCPServer is an MCP server reached through the gateway at /mcp/{Name}.
type MCPServer struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	URL         string `json:"url"`
	AuthType    string `json:"auth_type"`   // none | bearer | header
	AuthHeader  string `json:"auth_header"` // header name when AuthType is header
	// CredentialEnc is the sealed token or header value; never in API responses.
	CredentialEnc string `json:"-"`
	HasCredential bool   `json:"has_credential"`
	Enabled       bool   `json:"enabled"`
	// AllowedTools limits which tools can be listed and called; nil = all.
	AllowedTools []string  `json:"allowed_tools"`
	ProjectIDs   []string  `json:"project_ids"` // empty = no project may use it
	CreatedAt    time.Time `json:"created_at"`
}

const mcpServerSelect = `SELECT s.id, s.name, s.description, s.url, s.auth_type, s.auth_header, s.credential_enc, s.enabled, s.allowed_tools, s.created_at,
	ARRAY(SELECT project_id FROM mcp_server_projects p WHERE p.server_id = s.id ORDER BY project_id) FROM mcp_servers s`

func scanMCPServer(row pgx.Row) (*MCPServer, error) {
	var m MCPServer
	err := row.Scan(&m.ID, &m.Name, &m.Description, &m.URL, &m.AuthType, &m.AuthHeader, &m.CredentialEnc, &m.Enabled,
		&m.AllowedTools, &m.CreatedAt, &m.ProjectIDs)
	m.HasCredential = m.CredentialEnc != ""
	return &m, notFound(err)
}

func (s *Store) ListMCPServers(ctx context.Context) ([]*MCPServer, error) {
	rows, err := s.DB.Query(ctx, mcpServerSelect+` ORDER BY s.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*MCPServer{}
	for rows.Next() {
		m, err := scanMCPServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetMCPServer(ctx context.Context, id string) (*MCPServer, error) {
	return scanMCPServer(s.DB.QueryRow(ctx, mcpServerSelect+` WHERE s.id = $1`, id))
}

// SaveMCPServer creates or updates a server and replaces its project list.
func (s *Store) SaveMCPServer(ctx context.Context, m *MCPServer, create bool) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		q := `UPDATE mcp_servers SET name=$2, description=$3, url=$4, auth_type=$5, auth_header=$6, credential_enc=$7, enabled=$8, allowed_tools=$9 WHERE id=$1`
		if create {
			q = `INSERT INTO mcp_servers (id, name, description, url, auth_type, auth_header, credential_enc, enabled, allowed_tools)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`
		}
		tag, err := tx.Exec(ctx, q, m.ID, m.Name, m.Description, m.URL, m.AuthType, m.AuthHeader, m.CredentialEnc, m.Enabled, m.AllowedTools)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mcp_server_projects WHERE server_id=$1`, m.ID); err != nil {
			return err
		}
		for _, p := range m.ProjectIDs {
			if _, err := tx.Exec(ctx, `INSERT INTO mcp_server_projects (server_id, project_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, m.ID, p); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) DeleteMCPServer(ctx context.Context, id string) error {
	tag, err := s.DB.Exec(ctx, `DELETE FROM mcp_servers WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// MCPCall is one tools/call made (or refused) through the gateway.
type MCPCall struct {
	ID            int64     `json:"id"`
	CreatedAt     time.Time `json:"created_at"`
	RequestID     string    `json:"request_id"`
	KeyID         string    `json:"key_id"`
	KeyName       string    `json:"key_name"`
	ProjectID     string    `json:"project_id"`
	ProjectName   string    `json:"project_name"`
	ServerID      string    `json:"server_id"`
	ServerName    string    `json:"server_name"`
	Tool          string    `json:"tool"`
	Status        string    `json:"status"` // ok | tool_error | error | denied | canceled
	Error         string    `json:"error"`
	DurationMS    int       `json:"duration_ms"`
	RequestBytes  int       `json:"request_bytes"`
	ResponseBytes int       `json:"response_bytes"`
	ClientIP      string    `json:"client_ip"`
	HasArguments  bool      `json:"has_arguments"`
	// Arguments is set only for projects with record_content; read it with MCPCallArguments.
	Arguments *string `json:"-"`
	Truncated bool    `json:"-"`
}

func (s *Store) InsertMCPCalls(ctx context.Context, calls []MCPCall) error {
	rows := make([][]any, len(calls))
	for i, c := range calls {
		if c.Arguments != nil {
			a := cleanText(*c.Arguments, 0)
			c.Arguments = &a
		}
		rows[i] = []any{c.CreatedAt, c.RequestID, c.KeyID, c.ProjectID, c.ServerID, c.ServerName, cleanText(c.Tool, 200), c.Status,
			cleanText(c.Error, 500), c.DurationMS, c.RequestBytes, c.ResponseBytes, cleanText(c.ClientIP, 64), c.Arguments, c.Truncated}
	}
	_, err := s.DB.CopyFrom(ctx, pgx.Identifier{"mcp_calls"}, []string{"created_at", "request_id", "key_id", "project_id", "server_id", "server_name",
		"tool", "status", "error", "duration_ms", "request_bytes", "response_bytes", "client_ip", "arguments", "truncated"}, pgx.CopyFromRows(rows))
	return err
}

type MCPCallFilter struct {
	Page, PageSize              int
	ServerID, ProjectID, Status string
	From, To                    *time.Time
}

func (s *Store) ListMCPCalls(ctx context.Context, f MCPCallFilter) ([]MCPCall, int, error) {
	where, args := []string{"true"}, []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.ServerID != "" {
		add("c.server_id = $%d", f.ServerID)
	}
	if f.ProjectID != "" {
		add("c.project_id = $%d", f.ProjectID)
	}
	if f.Status != "" {
		add("c.status = $%d", f.Status)
	}
	if f.From != nil {
		add("c.created_at >= $%d", *f.From)
	}
	if f.To != nil {
		add("c.created_at < $%d", *f.To)
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM mcp_calls c WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := s.DB.Query(ctx, fmt.Sprintf(`SELECT c.id, c.created_at, c.request_id, c.key_id, COALESCE(k.name, ''), c.project_id, COALESCE(p.name, ''),
		c.server_id, c.server_name, c.tool, c.status, c.error, c.duration_ms, c.request_bytes, c.response_bytes, c.client_ip, c.arguments IS NOT NULL
		FROM mcp_calls c LEFT JOIN api_keys k ON k.id = c.key_id LEFT JOIN projects p ON p.id = c.project_id
		WHERE %s ORDER BY c.created_at DESC, c.id DESC LIMIT $%d OFFSET $%d`, cond, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []MCPCall{}
	for rows.Next() {
		var c MCPCall
		if err := rows.Scan(&c.ID, &c.CreatedAt, &c.RequestID, &c.KeyID, &c.KeyName, &c.ProjectID, &c.ProjectName, &c.ServerID, &c.ServerName,
			&c.Tool, &c.Status, &c.Error, &c.DurationMS, &c.RequestBytes, &c.ResponseBytes, &c.ClientIP, &c.HasArguments); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// MCPCallArguments returns the retained arguments of a call (ErrNotFound when none were kept).
func (s *Store) MCPCallArguments(ctx context.Context, id int64) (arguments string, truncated bool, err error) {
	err = s.DB.QueryRow(ctx, `SELECT arguments, truncated FROM mcp_calls WHERE id=$1 AND arguments IS NOT NULL`, id).Scan(&arguments, &truncated)
	return arguments, truncated, notFound(err)
}

// deleteMCPCallsBefore applies the log retention to the tool call history
// (called by DeleteLogsBefore).
func (s *Store) deleteMCPCallsBefore(ctx context.Context, t time.Time) error {
	for {
		tag, err := s.DB.Exec(ctx, `DELETE FROM mcp_calls WHERE id IN
			(SELECT id FROM mcp_calls WHERE created_at < $1 LIMIT $2)`, t, deleteBatch)
		if err != nil || tag.RowsAffected() < int64(deleteBatch) {
			return err
		}
	}
}
