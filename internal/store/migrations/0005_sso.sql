-- SSO: users linked to an OpenID Connect subject (no local password).
ALTER TABLE users
    ADD COLUMN auth_source TEXT NOT NULL DEFAULT 'local' CHECK (auth_source IN ('local', 'oidc')),
    ADD COLUMN sso_subject TEXT;
CREATE UNIQUE INDEX users_sso_subject_idx ON users (sso_subject) WHERE sso_subject IS NOT NULL;
