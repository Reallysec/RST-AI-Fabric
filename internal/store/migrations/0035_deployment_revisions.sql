-- One row per saved configuration of a deployment, to compare and restore.
CREATE TABLE deployment_revisions (
    deployment_id TEXT NOT NULL REFERENCES deployments(id) ON DELETE CASCADE,
    number        INTEGER NOT NULL,
    spec          JSONB NOT NULL,             -- secrets masked, see store.SpecRevision
    changed_by    TEXT NOT NULL DEFAULT '',
    restored_from INTEGER NOT NULL DEFAULT 0, -- 0 = not a restore
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (deployment_id, number)
);
