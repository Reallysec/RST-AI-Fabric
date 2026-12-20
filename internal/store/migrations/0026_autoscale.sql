-- Load-based scaling of a model's prepared deployments (internal/autoscale).
-- No row (or enabled = false) means the model is not scaled.
CREATE TABLE model_autoscale (
    model_id           TEXT PRIMARY KEY REFERENCES models(id) ON DELETE CASCADE,
    enabled            BOOLEAN NOT NULL DEFAULT false,
    min_replicas       INT NOT NULL CHECK (min_replicas >= 1),
    max_replicas       INT NOT NULL CHECK (max_replicas >= min_replicas),
    scale_up_load      INT NOT NULL,          -- running + queued requests per replica
    scale_up_seconds   INT NOT NULL,          -- how long the load must last
    scale_down_seconds INT NOT NULL,          -- how long the model must be idle enough
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Rotation state of the deployments the controller manages. Kept apart from
-- model_upstreams.enabled, which stays the admin's own switch, and persisted
-- so that a restart neither sends traffic to a stopped or draining replica
-- nor forgets to finish a drain. upstream_id has no foreign key: saving a
-- model rewrites its upstream rows under the same ids.
CREATE TABLE autoscale_replicas (
    deployment_id TEXT PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,
    model_id      TEXT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    upstream_id   TEXT NOT NULL UNIQUE,
    state         TEXT NOT NULL CHECK (state IN ('active', 'starting', 'draining', 'stopped')),
    manual        BOOLEAN NOT NULL DEFAULT false, -- started or stopped by hand: left alone
    state_since   TIMESTAMPTZ NOT NULL,
    failures      INT NOT NULL DEFAULT 0,         -- failed starts in a row
    retry_at      TIMESTAMPTZ,                    -- no automatic start before this
    note          TEXT NOT NULL DEFAULT ''        -- why the last start failed
);

-- Recent scaling actions on the model page.
CREATE INDEX audit_logs_autoscale_idx ON audit_logs (target_id, id DESC) WHERE action LIKE 'autoscale.%';
