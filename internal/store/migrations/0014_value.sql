-- 1.1: value reporting. Each model can carry a reference (public cloud)
-- price used to estimate what the same usage would have cost.

ALTER TABLE models
    ADD COLUMN ref_input_price  DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN ref_output_price DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN ref_label        TEXT NOT NULL DEFAULT '';
