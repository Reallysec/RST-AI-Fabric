-- Benchmarks by request rate, and ShareGPT datasets as their prompts, see internal/bench.
ALTER TABLE benchmarks ADD COLUMN best_rate DOUBLE PRECISION NOT NULL DEFAULT 0; -- requests per second, rate mode

-- An uploaded ShareGPT file, reduced to its first questions. Kept while a
-- benchmark refers to it (config->>'dataset_id'), so that a run can be repeated.
CREATE TABLE benchmark_datasets (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    prompts    JSONB NOT NULL,              -- array of strings, at most 1000
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
