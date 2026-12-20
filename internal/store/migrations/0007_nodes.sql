-- GPU nodes reporting through rst-ai-fabric-agent.
CREATE TABLE nodes (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL UNIQUE,
    token_hash   TEXT NOT NULL UNIQUE,
    hostname     TEXT NOT NULL DEFAULT '',
    agent_ip     TEXT NOT NULL DEFAULT '',
    info         JSONB NOT NULL DEFAULT '{}',
    last_seen_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
