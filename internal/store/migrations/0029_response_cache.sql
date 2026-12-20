-- Response cache, per model: mode ('' off, 'exact', 'reworded') and how long an
-- answer is served (seconds).
ALTER TABLE models
    ADD COLUMN cache_mode TEXT NOT NULL DEFAULT '',
    ADD COLUMN cache_ttl  INT  NOT NULL DEFAULT 3600;

-- How the cache answered a request ('' = it did not, 'hit', 'reworded-hit')
-- and the tokens that saved. Hits log 0 tokens and 0 cost.
ALTER TABLE request_logs
    ADD COLUMN cache        TEXT NOT NULL DEFAULT '',
    ADD COLUMN cache_tokens INT  NOT NULL DEFAULT 0;
