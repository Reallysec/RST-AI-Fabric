-- LoRA adapters a deployment serves next to its base model, see internal/store/loras.go.
ALTER TABLE deployments ADD COLUMN loras JSONB NOT NULL DEFAULT '[]';
