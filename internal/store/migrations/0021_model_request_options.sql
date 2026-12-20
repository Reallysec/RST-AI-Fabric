-- Per-model options the gateway applies before forwarding a request: the
-- thinking mode of Qwen3-style chat templates ('' follows the request, 'off'
-- or 'on' forces it), an output token cap (0 = none) and whether requests
-- with image/video or audio input are refused.
ALTER TABLE models
    ADD COLUMN thinking       TEXT    NOT NULL DEFAULT '',
    ADD COLUMN max_tokens_cap INT     NOT NULL DEFAULT 0,
    ADD COLUMN block_image    BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN block_audio    BOOLEAN NOT NULL DEFAULT false;
