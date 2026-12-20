-- API keys can be viewed again by their creator or an admin: the secret is
-- kept AES-256-GCM encrypted (internal/keyvault). The encryption key is not
-- in the database. NULL = not viewable (created before 1.2.1, created while
-- viewing was turned off, or cleared when an admin turned it off).
ALTER TABLE api_keys ADD COLUMN secret_enc TEXT;
