-- 1.1: API tokens are bound to the admin who created them (by user id, since
-- usernames can be reused). A token stops working once its creator is
-- deleted, disabled or no longer an admin.

ALTER TABLE api_tokens ADD COLUMN created_by_id TEXT NOT NULL DEFAULT '';

UPDATE api_tokens t SET created_by_id = u.id FROM users u WHERE u.username = t.created_by;
