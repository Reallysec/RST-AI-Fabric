-- MCP gateway: registered MCP servers, the projects that may use them, and
-- the history of tool calls.
CREATE TABLE mcp_servers (
    id             TEXT PRIMARY KEY,
    name           TEXT NOT NULL UNIQUE,          -- slug in /mcp/{name}
    description    TEXT NOT NULL DEFAULT '',
    url            TEXT NOT NULL,
    auth_type      TEXT NOT NULL DEFAULT 'none' CHECK (auth_type IN ('none', 'bearer', 'header')),
    auth_header    TEXT NOT NULL DEFAULT '',      -- header name, auth_type 'header' only
    credential_enc TEXT NOT NULL DEFAULT '',      -- sealed with the keyvault Box
    enabled        BOOLEAN NOT NULL DEFAULT true,
    allowed_tools  TEXT[],                        -- NULL = every tool, '{}' = none
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- No row = the project may not use the server.
CREATE TABLE mcp_server_projects (
    server_id  TEXT NOT NULL REFERENCES mcp_servers(id) ON DELETE CASCADE,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    PRIMARY KEY (server_id, project_id)
);

CREATE TABLE mcp_calls (
    id             BIGSERIAL PRIMARY KEY,
    created_at     TIMESTAMPTZ NOT NULL,
    request_id     TEXT NOT NULL DEFAULT '',
    key_id         TEXT NOT NULL,
    project_id     TEXT NOT NULL,
    server_id      TEXT NOT NULL,
    server_name    TEXT NOT NULL,                 -- kept after the server is deleted
    tool           TEXT NOT NULL,
    status         TEXT NOT NULL,                 -- ok | tool_error | error | denied | canceled
    error          TEXT NOT NULL DEFAULT '',
    duration_ms    INTEGER NOT NULL,
    request_bytes  INTEGER NOT NULL,
    response_bytes INTEGER NOT NULL,
    client_ip      TEXT NOT NULL DEFAULT '',
    arguments      TEXT,                          -- only for projects with record_content
    truncated      BOOLEAN NOT NULL DEFAULT false
);
CREATE INDEX mcp_calls_created_idx ON mcp_calls (created_at DESC);
