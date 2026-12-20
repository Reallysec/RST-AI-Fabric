-- Deployments on a Kubernetes cluster ask for a number of GPUs, optionally of one kind, instead of GPU indexes.
ALTER TABLE deployments ADD COLUMN gpu_count INT NOT NULL DEFAULT 0;
ALTER TABLE deployments ADD COLUMN gpu_type TEXT NOT NULL DEFAULT '';
