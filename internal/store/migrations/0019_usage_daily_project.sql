-- usage_daily rows are kept per project: when a key moves to another
-- project, the usage it made before the move stays with the old project
-- (budgets, statements) instead of following the key.
ALTER TABLE usage_daily DROP CONSTRAINT usage_daily_pkey;
ALTER TABLE usage_daily ADD PRIMARY KEY (day, key_id, project_id, model);
