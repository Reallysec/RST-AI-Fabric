-- Video generation jobs: which upstream has one, see internal/gateway/video.go.
CREATE TABLE videos (
    id                TEXT PRIMARY KEY,
    project_id        TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    model_id          TEXT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    upstream_id       TEXT NOT NULL,
    upstream_video_id TEXT NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX videos_created_idx ON videos (created_at);
