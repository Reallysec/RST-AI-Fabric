-- vLLM deployments managed remotely through the node agent.
CREATE TABLE deployments (
    id                TEXT PRIMARY KEY,
    node_id           TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    name              TEXT NOT NULL,
    image             TEXT NOT NULL,
    model             TEXT NOT NULL,           -- HuggingFace repo id or /models/... path on the node
    served_model_name TEXT NOT NULL,
    port              INTEGER NOT NULL CHECK (port BETWEEN 1024 AND 65535),
    gpus              TEXT NOT NULL DEFAULT 'all',  -- "all" or "0,1"
    args              TEXT[] NOT NULL DEFAULT '{}', -- extra vLLM arguments
    env               JSONB NOT NULL DEFAULT '{}',
    desired_state     TEXT NOT NULL DEFAULT 'running' CHECK (desired_state IN ('running', 'stopped')),
    status            TEXT NOT NULL DEFAULT 'pending',
    status_message    TEXT NOT NULL DEFAULT '',
    logs_tail         TEXT NOT NULL DEFAULT '',
    container_id      TEXT NOT NULL DEFAULT '',
    status_at         TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (node_id, port),
    UNIQUE (node_id, name)
);
