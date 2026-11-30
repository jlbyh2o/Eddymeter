-- +goose Up
-- TOTP two-factor authentication. TOTP keys are encrypted by the application
-- (AES-256-GCM, with a key kept in the data directory), so a copy of the
-- database alone does not reveal them.
ALTER TABLE users
    -- The encrypted TOTP key; NULL when two-factor is off.
    ADD COLUMN totp_secret         bytea,
    -- The encrypted key of an enrollment not yet confirmed with a code.
    ADD COLUMN totp_pending_secret bytea,
    ADD COLUMN totp_enabled_at     timestamptz,
    -- The last TOTP time step whose code was accepted. A code is accepted
    -- only for a later step, so each code works once.
    ADD COLUMN totp_last_step      bigint NOT NULL DEFAULT 0;

-- Single-use recovery codes. Only their SHA-256 hashes are stored; each code
-- has 80 random bits, so a hash cannot be reversed by guessing.
CREATE TABLE recovery_codes (
    user_id   bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash bytea NOT NULL,
    used_at   timestamptz,
    PRIMARY KEY (user_id, code_hash)
);

-- +goose Down
DROP TABLE recovery_codes;
ALTER TABLE users
    DROP COLUMN totp_last_step,
    DROP COLUMN totp_enabled_at,
    DROP COLUMN totp_pending_secret,
    DROP COLUMN totp_secret;
