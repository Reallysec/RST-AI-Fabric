-- Latency signals and time windows for autoscaling (0 / [] = not used), and
-- the history of what it decided.
ALTER TABLE model_autoscale
    ADD COLUMN scale_up_queue_ms     INT NOT NULL DEFAULT 0,
    ADD COLUMN scale_up_ttft_ms      INT NOT NULL DEFAULT 0,
    ADD COLUMN schedule              JSONB NOT NULL DEFAULT '[]', -- [{days, from, to, min_replicas}]
    ADD COLUMN schedule_lead_minutes INT NOT NULL DEFAULT 10;

-- One row per decision. A start or a stop stays pending until the replica
-- serves or is stopped, and then gets its outcome. Names are copied: the row
-- outlives the deployment.
CREATE TABLE autoscale_history (
    id             BIGSERIAL PRIMARY KEY,
    model_id       TEXT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    deployment_id  TEXT NOT NULL,
    deployment     TEXT NOT NULL,
    node           TEXT NOT NULL,
    action         TEXT NOT NULL CHECK (action IN ('start', 'stop', 'restore')),
    reason         TEXT NOT NULL,
    value          DOUBLE PRECISION,          -- what was measured
    limit_value    DOUBLE PRECISION,          -- and what it was compared with
    outcome        TEXT NOT NULL CHECK (outcome IN ('pending', 'done', 'failed', 'cancelled')),
    outcome_reason TEXT NOT NULL DEFAULT '',  -- why it failed or was cancelled
    message        TEXT NOT NULL DEFAULT '',  -- the agent's error
    created_at     TIMESTAMPTZ NOT NULL,
    finished_at    TIMESTAMPTZ
);
CREATE INDEX autoscale_history_model_idx ON autoscale_history (model_id, id DESC);
CREATE INDEX autoscale_history_pending_idx ON autoscale_history (deployment_id) WHERE outcome = 'pending';
