-- Load tests of a model, see internal/bench.
CREATE TABLE benchmarks (
    id          TEXT PRIMARY KEY,
    model_id    TEXT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    config      JSONB NOT NULL,
    upstreams   INTEGER NOT NULL,            -- in rotation when it started
    status      TEXT NOT NULL DEFAULT 'running'
                CHECK (status IN ('running', 'done', 'stopped', 'failed', 'interrupted')),
    error       TEXT NOT NULL DEFAULT '',
    levels      JSONB NOT NULL DEFAULT '[]',
    best        INTEGER NOT NULL DEFAULT 0,  -- highest concurrency that met the target
    started_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ
);
CREATE INDEX benchmarks_model_idx ON benchmarks (model_id, created_at DESC);
