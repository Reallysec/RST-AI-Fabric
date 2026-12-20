-- Prepaid wallets: projects in "prepaid" mode spend a CNY balance.
ALTER TABLE projects
    ADD COLUMN billing_mode TEXT NOT NULL DEFAULT 'none' CHECK (billing_mode IN ('none', 'prepaid')),
    ADD COLUMN balance      NUMERIC(18, 6) NOT NULL DEFAULT 0;

CREATE TABLE wallet_transactions (
    id            BIGSERIAL PRIMARY KEY,
    project_id    TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    amount        NUMERIC(18, 6) NOT NULL,      -- positive = credit, negative = debit
    balance_after NUMERIC(18, 6) NOT NULL,
    note          TEXT NOT NULL DEFAULT '',
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX wallet_transactions_project_idx ON wallet_transactions (project_id, id DESC);
