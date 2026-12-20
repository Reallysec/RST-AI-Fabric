-- Cross-model routing: an ordered fallback chain replaces the single
-- fallback model, models can declare their context window and a model to
-- take over requests that do not fit, and request logs record why a request
-- was routed away from the model it asked for.

ALTER TABLE models
    ADD COLUMN fallback_models    TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN context_window     INT    NOT NULL DEFAULT 0,
    ADD COLUMN long_context_model TEXT   NOT NULL DEFAULT '';

UPDATE models SET fallback_models = ARRAY[fallback_model] WHERE fallback_model <> '';

ALTER TABLE models DROP COLUMN fallback_model;

ALTER TABLE request_logs ADD COLUMN route_note TEXT;
