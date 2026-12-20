-- License state per gateway host (active/standby): each host is activated as
-- its own node, and an offline license is bound to one host. license_state
-- keeps the state saved last by any host.
CREATE TABLE license_hosts (
    fingerprint TEXT PRIMARY KEY,
    state       JSONB NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
