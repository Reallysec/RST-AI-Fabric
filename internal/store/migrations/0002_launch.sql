-- 1.0: users management, projects & budgets, multi-upstream models, cost, audit.

ALTER TABLE users
    ADD COLUMN disabled      BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN last_login_at TIMESTAMPTZ;

CREATE TABLE projects (
    id                   TEXT PRIMARY KEY,
    name                 TEXT NOT NULL UNIQUE,
    description          TEXT NOT NULL DEFAULT '',
    daily_token_budget   BIGINT NOT NULL DEFAULT 0,
    monthly_token_budget BIGINT NOT NULL DEFAULT 0,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO projects (id, name, description) VALUES ('prj_default', '默认项目', '未指定项目的 Key 归入此项目');

ALTER TABLE api_keys
    ADD COLUMN project_id          TEXT NOT NULL DEFAULT 'prj_default' REFERENCES projects(id),
    ADD COLUMN daily_token_limit   BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN monthly_token_limit BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN priority            TEXT NOT NULL DEFAULT 'normal' CHECK (priority IN ('high', 'normal', 'low')),
    ADD COLUMN ip_allowlist        TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN max_tokens_cap      INTEGER NOT NULL DEFAULT 0;
CREATE INDEX api_keys_project_idx ON api_keys (project_id);

CREATE TABLE model_upstreams (
    id             TEXT PRIMARY KEY,
    model_id       TEXT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    position       INTEGER NOT NULL DEFAULT 0,
    url            TEXT NOT NULL,
    upstream_model TEXT NOT NULL,
    api_key        TEXT NOT NULL DEFAULT '',
    weight         INTEGER NOT NULL DEFAULT 1 CHECK (weight >= 1),
    enabled        BOOLEAN NOT NULL DEFAULT true
);
CREATE INDEX model_upstreams_model_idx ON model_upstreams (model_id, position);
INSERT INTO model_upstreams (id, model_id, url, upstream_model, api_key)
    SELECT 'ups_' || substr(md5(id), 1, 16), id, upstream_url, upstream_model, upstream_api_key FROM models;
ALTER TABLE models
    DROP COLUMN upstream_url,
    DROP COLUMN upstream_model,
    DROP COLUMN upstream_api_key,
    ADD COLUMN max_concurrency     INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN priority_scheduling BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN aliases             TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN fallback_model      TEXT NOT NULL DEFAULT '';

ALTER TABLE request_logs
    ADD COLUMN project_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN upstream   TEXT NOT NULL DEFAULT '',
    ADD COLUMN cost       DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN queue_ms   INTEGER NOT NULL DEFAULT 0;
CREATE INDEX request_logs_project_idx ON request_logs (project_id, created_at DESC);

-- Per local day rollup: budgets, reports and billing read this instead of request_logs.
CREATE TABLE usage_daily (
    day               DATE NOT NULL,
    key_id            TEXT NOT NULL,
    project_id        TEXT NOT NULL,
    model             TEXT NOT NULL,
    requests          BIGINT NOT NULL DEFAULT 0,
    errors            BIGINT NOT NULL DEFAULT 0,
    prompt_tokens     BIGINT NOT NULL DEFAULT 0,
    completion_tokens BIGINT NOT NULL DEFAULT 0,
    cost              DOUBLE PRECISION NOT NULL DEFAULT 0,
    PRIMARY KEY (day, key_id, model)
);
CREATE INDEX usage_daily_project_idx ON usage_daily (project_id, day);
INSERT INTO usage_daily (day, key_id, project_id, model, requests, errors, prompt_tokens, completion_tokens)
    SELECT (created_at AT TIME ZONE 'Asia/Shanghai')::date, key_id, 'prj_default', model, count(*),
           count(*) FILTER (WHERE status_code >= 400), sum(prompt_tokens), sum(completion_tokens)
    FROM request_logs GROUP BY 1, 2, 4;

CREATE TABLE audit_logs (
    id          BIGSERIAL PRIMARY KEY,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    user_id     TEXT NOT NULL DEFAULT '',
    username    TEXT NOT NULL DEFAULT '',
    action      TEXT NOT NULL,
    target_type TEXT NOT NULL DEFAULT '',
    target_id   TEXT NOT NULL DEFAULT '',
    detail      JSONB NOT NULL DEFAULT '{}',
    ip          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX audit_logs_created_idx ON audit_logs (created_at DESC);
