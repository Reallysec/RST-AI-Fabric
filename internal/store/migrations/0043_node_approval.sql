-- A node token proves which node reports, not that the node may be given models
-- to run or have the gateway send requests to any address. Both are kept as
-- first reported; later changes need an administrator (store.Pending).
ALTER TABLE nodes ADD COLUMN manage_approved BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE nodes ADD COLUMN approved_host TEXT NOT NULL DEFAULT '';
-- Nodes that are managed, or still have deployments, keep working as they are.
UPDATE nodes n SET
    manage_approved = COALESCE(info->>'manage', '') = 'true' OR EXISTS (SELECT 1 FROM deployments d WHERE d.node_id = n.id),
    approved_host = CASE
        WHEN jsonb_typeof(info->'cluster') = 'object' THEN
            CASE WHEN COALESCE(info->'cluster'->>'node_port', '') = 'true' THEN COALESCE(info->>'advertise_host', '')
                 ELSE '*.' || COALESCE(info->'cluster'->>'namespace', '') || '.svc' END
        ELSE COALESCE(NULLIF(info->>'advertise_host', ''), agent_ip) END;
