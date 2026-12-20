-- Feishu (飞书/Lark) login and display names for SSO users.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_auth_source_check;
ALTER TABLE users ADD CONSTRAINT users_auth_source_check CHECK (auth_source IN ('local', 'oidc', 'feishu'));
ALTER TABLE users ADD COLUMN display_name TEXT NOT NULL DEFAULT '';
