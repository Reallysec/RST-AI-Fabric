-- Deployments can run other inference engines than vLLM.
ALTER TABLE deployments
    ADD COLUMN engine      TEXT NOT NULL DEFAULT 'vllm',
    ADD COLUMN health_path TEXT NOT NULL DEFAULT ''; -- custom engine only; '' = /health
