-- API keys get a free-form group label (filter and sort keys inside a
-- project, e.g. by department or environment) and a note for whatever the
-- name does not say (owner, purpose, ticket). Both are display-only: the
-- gateway never reads them. Empty = not set.
ALTER TABLE api_keys
  ADD COLUMN group_name TEXT NOT NULL DEFAULT '',
  ADD COLUMN note TEXT NOT NULL DEFAULT '';
