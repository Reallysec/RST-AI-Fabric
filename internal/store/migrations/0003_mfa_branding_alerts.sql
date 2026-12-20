-- 1.0 round 2: TOTP 2FA, key/value settings (branding, SMTP, alert rules), alerting.

ALTER TABLE users
    ADD COLUMN mfa_secret  TEXT NOT NULL DEFAULT '',
    ADD COLUMN mfa_enabled BOOLEAN NOT NULL DEFAULT false;

CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value      JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE alert_channels (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    type       TEXT NOT NULL CHECK (type IN ('webhook', 'feishu', 'wecom', 'dingtalk', 'email')),
    target     TEXT NOT NULL,
    secret     TEXT NOT NULL DEFAULT '',
    enabled    BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE alert_events (
    id         BIGSERIAL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    kind       TEXT NOT NULL,
    dedupe_key TEXT NOT NULL DEFAULT '',
    title      TEXT NOT NULL,
    message    TEXT NOT NULL,
    channels   TEXT[] NOT NULL DEFAULT '{}',
    error      TEXT
);
CREATE INDEX alert_events_created_idx ON alert_events (created_at DESC);
-- One alert per dedupe key (e.g. "budget_warn:project:prj_x:2026-11") survives restarts.
CREATE UNIQUE INDEX alert_events_dedupe_idx ON alert_events (dedupe_key) WHERE dedupe_key <> '';
