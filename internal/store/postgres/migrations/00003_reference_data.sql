-- +goose Up
-- Status of each reference dataset: the AS and country databases and the IANA
-- registries. The data itself lives in files in the data directory.
CREATE TABLE reference_data (
    name       text PRIMARY KEY,
    source     text NOT NULL,
    version    text NOT NULL DEFAULT '',
    -- Outcome of the last update check: pending, ok, offline, or error.
    status     text NOT NULL,
    message    text NOT NULL DEFAULT '',
    -- When the data last changed.
    updated_at timestamptz,
    -- When an update was last attempted.
    checked_at timestamptz
);

-- +goose Down
DROP TABLE reference_data;
