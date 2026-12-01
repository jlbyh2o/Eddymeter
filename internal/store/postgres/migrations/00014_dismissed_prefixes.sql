-- +goose Up
-- Prefixes an admin dismissed from a device's internal-network suggestion
-- (a health check for devices that derive direction from addresses), so
-- the device's health card doesn't suggest them again.
CREATE TABLE device_dismissed_prefixes (
    device_id    integer NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
    prefix       cidr NOT NULL,
    dismissed_at timestamptz NOT NULL,
    PRIMARY KEY (device_id, prefix)
);

-- +goose Down
DROP TABLE device_dismissed_prefixes;
