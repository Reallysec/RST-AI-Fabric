-- 1.1: one sample per node per minute for the GPU node detail charts
-- (kept 7 days by the retention loop).

CREATE TABLE node_metrics (
    node_id       TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    ts            TIMESTAMPTZ NOT NULL DEFAULT now(),
    load1         DOUBLE PRECISION NOT NULL DEFAULT 0,
    mem_used_mib  DOUBLE PRECISION NOT NULL DEFAULT 0,
    mem_total_mib DOUBLE PRECISION NOT NULL DEFAULT 0,
    gpus          JSONB NOT NULL DEFAULT '[]'
);

CREATE INDEX node_metrics_node_ts ON node_metrics (node_id, ts);
CREATE INDEX node_metrics_ts ON node_metrics (ts);
