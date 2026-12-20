-- Separation of duties: "auditor" reads the audit log, call-log metadata and
-- usage, and changes nothing.
ALTER TABLE users DROP CONSTRAINT users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('admin', 'viewer', 'member', 'auditor'));
ALTER TABLE api_tokens DROP CONSTRAINT api_tokens_role_check;
ALTER TABLE api_tokens ADD CONSTRAINT api_tokens_role_check CHECK (role IN ('admin', 'viewer', 'auditor'));

-- Log forwarding (internal/siem): how far each table has been sent (NULL =
-- never turned on) and the latest result, shown in the console.
CREATE TABLE siem_state (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    audit_cursor    BIGINT,
    call_cursor     BIGINT,
    last_success_at TIMESTAMPTZ,
    last_error      TEXT NOT NULL DEFAULT '',
    last_error_at   TIMESTAMPTZ
);
INSERT INTO siem_state (id) VALUES (1);
