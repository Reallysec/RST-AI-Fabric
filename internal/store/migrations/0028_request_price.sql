-- Price per generated image or audio call (CNY), charged on top of tokens by
-- the /v1/images and /v1/audio endpoints: many media servers report no tokens.
ALTER TABLE models
    ADD COLUMN request_price DOUBLE PRECISION NOT NULL DEFAULT 0;
