-- The bootstrap admin created with a generated (logged) password must pick
-- a new one before the console accepts any other change.
ALTER TABLE users ADD COLUMN must_change_password BOOLEAN NOT NULL DEFAULT false;
