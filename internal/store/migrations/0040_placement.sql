-- Deployments the gateway placed on a node itself, and whether it may move them
-- when that node goes offline (see store.Placement). '{}' = chosen by hand.
ALTER TABLE deployments ADD COLUMN placement JSONB NOT NULL DEFAULT '{}';
-- Labels the admin gives a node (zone=a), to limit where automatic placement goes.
ALTER TABLE nodes ADD COLUMN labels JSONB NOT NULL DEFAULT '{}';
