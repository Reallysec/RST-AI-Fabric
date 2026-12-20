-- Batches created, followed and run again in the console.
ALTER TABLE batches
    -- of the finished lines; attempts that were repeated are not included
    ADD COLUMN prompt_tokens     BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN completion_tokens BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN cost              DOUBLE PRECISION NOT NULL DEFAULT 0,
    -- names of the spreadsheet columns that the lines of a converted file carry along
    ADD COLUMN columns           JSONB,
    -- the batch whose failed lines this one runs again
    ADD COLUMN retry_of          TEXT;
CREATE INDEX batches_retry_idx ON batches (retry_of) WHERE retry_of IS NOT NULL;
