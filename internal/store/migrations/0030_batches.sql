-- OpenAI-compatible files and batches. File content is stored line by line
-- (a line keeps its own line break, so the lines concatenate to the exact
-- file). A running batch writes each finished line straight into its output or
-- error file under the input's line number: the input lines missing from both
-- are the work left to do, which is also how a batch resumes after a restart.

CREATE TABLE batch_files (
    id         TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    key_id     TEXT NOT NULL,
    purpose    TEXT NOT NULL CHECK (purpose IN ('batch', 'batch_output')),
    filename   TEXT NOT NULL,
    -- pending = upload in progress, or the output of a batch that still runs
    status     TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processed')),
    bytes      BIGINT NOT NULL DEFAULT 0,
    lines      INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX batch_files_project_idx ON batch_files (project_id, created_at DESC, id DESC);
CREATE INDEX batch_files_expires_idx ON batch_files (expires_at);

CREATE TABLE batch_file_lines (
    file_id TEXT NOT NULL REFERENCES batch_files(id) ON DELETE CASCADE,
    line_no INTEGER NOT NULL, -- 1-based
    content BYTEA NOT NULL,
    PRIMARY KEY (file_id, line_no)
);

CREATE TABLE batches (
    id                TEXT PRIMARY KEY,
    project_id        TEXT NOT NULL,
    key_id            TEXT NOT NULL,
    client_ip         TEXT NOT NULL DEFAULT '', -- checked against the key's IP allowlist when lines run
    endpoint          TEXT NOT NULL,
    completion_window TEXT NOT NULL,
    status            TEXT NOT NULL CHECK (status IN ('validating', 'failed', 'in_progress', 'finalizing',
                                                      'completed', 'expired', 'cancelling', 'cancelled')),
    input_file_id     TEXT NOT NULL,
    -- shown to clients once the batch has ended
    output_file_id    TEXT,
    error_file_id     TEXT,
    output_ttl        INTEGER NOT NULL, -- seconds the result files are kept
    errors            JSONB,
    metadata          JSONB,
    total             INTEGER NOT NULL DEFAULT 0,
    completed         INTEGER NOT NULL DEFAULT 0,
    failed            INTEGER NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL,
    expires_at        TIMESTAMPTZ NOT NULL,
    in_progress_at    TIMESTAMPTZ,
    finalizing_at     TIMESTAMPTZ,
    completed_at      TIMESTAMPTZ,
    failed_at         TIMESTAMPTZ,
    expired_at        TIMESTAMPTZ,
    cancelling_at     TIMESTAMPTZ,
    cancelled_at      TIMESTAMPTZ
);
CREATE INDEX batches_project_idx ON batches (project_id, created_at DESC, id DESC);
CREATE INDEX batches_created_idx ON batches (created_at DESC, id DESC);
CREATE INDEX batches_active_idx ON batches (created_at) WHERE status IN ('validating', 'in_progress', 'finalizing', 'cancelling');
