-- 1.2: upstream provider. openai = OpenAI-compatible (vLLM, SGLang, Ollama,
-- OpenAI, DeepSeek, DashScope, GLM ...); azure, anthropic and gemini are
-- translated by the gateway.

ALTER TABLE model_upstreams
    ADD COLUMN provider TEXT NOT NULL DEFAULT 'openai';
