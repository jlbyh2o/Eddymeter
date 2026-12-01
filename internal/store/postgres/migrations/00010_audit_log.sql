-- +goose Up
-- The audit log: who changed what configuration, and when, plus sign-ins.
--
-- actor_id has no foreign key, and actor_name is copied from the account
-- when the entry is written, so entries keep naming the user after the
-- account is deleted. actor_id is NULL for actions without a signed-in
-- user, such as failed sign-ins; actor_name then names the account whose
-- username was tried, or is empty if no account has it.
-- client_addr is the address the request came from, or NULL if unknown.
--
-- action is a stable dotted code such as "device.approve"; target_type and
-- target_id name what changed, such as "device" and "3". summary is a short
-- description for people, which never contains secrets.
CREATE TABLE audit_log (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    time        timestamptz NOT NULL,
    actor_id    bigint,
    actor_name  text NOT NULL DEFAULT '',
    client_addr inet,
    action      text NOT NULL CHECK (action <> ''),
    target_type text NOT NULL DEFAULT '',
    target_id   text NOT NULL DEFAULT '',
    summary     text NOT NULL DEFAULT ''
);

-- Newest-first paging, time range filters, and retention.
CREATE INDEX audit_log_time_idx ON audit_log (time DESC, id DESC);

-- +goose Down
DROP TABLE audit_log;
