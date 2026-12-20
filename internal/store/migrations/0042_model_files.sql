-- Model files on managed nodes (see store/modelfiles.go): download and delete
-- tasks the agent runs in a container, and the models it last found in its cache.
CREATE TABLE model_file_tasks (
    id          TEXT PRIMARY KEY,
    node_id     TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    action      TEXT NOT NULL,              -- download | delete
    source      TEXT NOT NULL,              -- huggingface | modelscope
    model       TEXT NOT NULL,
    revision    TEXT NOT NULL DEFAULT '',
    image       TEXT NOT NULL DEFAULT '',   -- '' = the agent picks an allowed image
    hf_endpoint TEXT NOT NULL DEFAULT '',
    hf_token    TEXT NOT NULL DEFAULT '',   -- cleared when the task ends
    state       TEXT NOT NULL DEFAULT 'queued',
    bytes       BIGINT NOT NULL DEFAULT 0,
    message     TEXT NOT NULL DEFAULT '',
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ
);
CREATE INDEX model_file_tasks_node_idx ON model_file_tasks (node_id, created_at DESC);
CREATE TABLE node_model_cache (
    node_id    TEXT PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
    models     JSONB NOT NULL DEFAULT '[]',
    scanned_at TIMESTAMPTZ NOT NULL
);
