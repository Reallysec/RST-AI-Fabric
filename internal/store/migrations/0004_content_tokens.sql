-- 1.0 round 3: per-project conversation retention, admin API tokens.

ALTER TABLE projects ADD COLUMN record_content BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE request_logs ADD COLUMN request_id TEXT NOT NULL DEFAULT '';

CREATE TABLE request_contents (
    request_id TEXT PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    request    TEXT NOT NULL,
    response   TEXT NOT NULL,
    truncated  BOOLEAN NOT NULL DEFAULT false
);
CREATE INDEX request_contents_created_idx ON request_contents (created_at);
CREATE INDEX request_logs_request_id_idx ON request_logs (request_id) WHERE request_id <> '';

CREATE TABLE api_tokens (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    prefix       TEXT NOT NULL,
    role         TEXT NOT NULL CHECK (role IN ('admin', 'viewer')),
    created_by   TEXT NOT NULL DEFAULT '',
    last_used_at TIMESTAMPTZ,
    expires_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
