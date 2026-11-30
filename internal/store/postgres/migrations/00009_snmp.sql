-- +goose Up
-- Optional SNMP polling of each device's interface names, descriptions, and
-- speeds. Secrets (the v2c community and the v3 keys) are encrypted by
-- Flowalyzer with a key kept outside the database; NULL means not set.
CREATE TABLE device_snmp (
    device_id      integer PRIMARY KEY REFERENCES devices (id) ON DELETE CASCADE,
    enabled        boolean NOT NULL DEFAULT false,
    version        text NOT NULL CHECK (version IN ('v2c', 'v3')),
    port           integer NOT NULL DEFAULT 161 CHECK (port BETWEEN 1 AND 65535),
    -- The address to poll; NULL means the device's exporter address.
    target         inet CHECK (target IS NULL OR
                   masklen(target) = CASE family(target) WHEN 4 THEN 32 ELSE 128 END),
    community      bytea,
    -- SNMPv3 settings; '' when not used.
    security_level text NOT NULL DEFAULT ''
                   CHECK (security_level IN ('', 'noAuthNoPriv', 'authNoPriv', 'authPriv')),
    username       text NOT NULL DEFAULT '',
    auth_protocol  text NOT NULL DEFAULT '',
    auth_key       bytea,
    priv_protocol  text NOT NULL DEFAULT '',
    priv_key       bytea,
    -- The latest poll: when it ran, when a poll last succeeded, its error
    -- ('' on success), and how many interfaces it found.
    last_poll      timestamptz,
    last_success   timestamptz,
    last_error     text NOT NULL DEFAULT '',
    last_count     integer NOT NULL DEFAULT 0 CHECK (last_count >= 0),
    updated_at     timestamptz NOT NULL
);

-- Interfaces found by SNMP may never have carried flows, so they have no
-- first and last seen times.
ALTER TABLE interfaces
    ALTER COLUMN first_seen DROP NOT NULL,
    ALTER COLUMN last_seen DROP NOT NULL;

-- +goose Down
DELETE FROM interfaces WHERE first_seen IS NULL OR last_seen IS NULL;
ALTER TABLE interfaces
    ALTER COLUMN first_seen SET NOT NULL,
    ALTER COLUMN last_seen SET NOT NULL;
DROP TABLE device_snmp;
