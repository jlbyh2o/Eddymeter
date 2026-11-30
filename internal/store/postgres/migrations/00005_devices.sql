-- +goose Up
-- Flow exporters (routers and switches), identified by the source address of
-- their export packets. A new exporter is added as pending; its flows are
-- discarded until an admin approves it and gives it a name.
--
-- The ID is stored with every flow in ClickHouse as a UInt32 (device_id), so
-- it is a positive 32-bit integer. IDs are never reused: flows already
-- stored keep pointing at the device they came from.
CREATE TABLE devices (
    id          integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY CHECK (id > 0),
    address     inet NOT NULL UNIQUE
                CHECK (masklen(address) = CASE family(address) WHEN 4 THEN 32 ELSE 128 END),
    name        text NOT NULL DEFAULT '',
    status      text NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'approved', 'ignored')),
    vendor_hint text NOT NULL DEFAULT '',
    -- The export protocol of the latest packet, such as "IPFIX".
    protocol    text NOT NULL DEFAULT '',
    first_seen  timestamptz NOT NULL,
    last_seen   timestamptz NOT NULL,
    -- Export packets and flow records per second, as last measured.
    packet_rate double precision NOT NULL DEFAULT 0,
    flow_rate   double precision NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    CHECK (status <> 'approved' OR name <> '')
);

-- Device names are unique regardless of case, so filters can refer to a
-- device by name.
CREATE UNIQUE INDEX devices_name_key ON devices (lower(name)) WHERE name <> '';

-- +goose Down
DROP TABLE devices;
