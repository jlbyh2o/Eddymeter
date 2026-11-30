-- +goose Up
-- Interfaces of flow exporters, discovered from the ifIndex numbers in their
-- flows. Each interface has a role (wan, lan, or ignore) that decides the
-- direction of the traffic crossing it. ifIndex 0 means the device itself
-- and is never stored.
CREATE TABLE interfaces (
    device_id        integer NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
    ifindex          bigint NOT NULL CHECK (ifindex BETWEEN 1 AND 4294967295),
    -- The name an admin gave the interface; '' when it has none. It takes
    -- precedence over the SNMP name.
    name             text NOT NULL DEFAULT '',
    -- Read from the device over SNMP (ifName, ifAlias, and ifHighSpeed in
    -- bits per second); NULL until SNMP polling is set up.
    snmp_name        text,
    snmp_description text,
    snmp_speed       bigint CHECK (snmp_speed >= 0),
    -- The role in effect; NULL means unassigned. role_source says whether
    -- it was suggested by Flowalyzer or set by an admin.
    role             text CHECK (role IN ('wan', 'lan', 'ignore')),
    role_source      text CHECK (role_source IN ('suggested', 'manual')),
    -- The latest suggestion and why it was made, shown to admins. Without
    -- a manual role, role follows suggested_role.
    suggested_role   text CHECK (suggested_role IN ('wan', 'lan', 'ignore')),
    suggestion_reason text NOT NULL DEFAULT '',
    -- Traffic seen on the interface since it was discovered, in either
    -- direction. public_bytes and private_bytes count IPv4 bytes by the
    -- kind of address on the far side of the interface; classified_flows
    -- counts the flows they come from.
    flows            bigint NOT NULL DEFAULT 0 CHECK (flows >= 0),
    bytes            bigint NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    public_bytes     bigint NOT NULL DEFAULT 0 CHECK (public_bytes >= 0),
    private_bytes    bigint NOT NULL DEFAULT 0 CHECK (private_bytes >= 0),
    classified_flows bigint NOT NULL DEFAULT 0 CHECK (classified_flows >= 0),
    first_seen       timestamptz NOT NULL,
    last_seen        timestamptz NOT NULL,
    created_at       timestamptz NOT NULL,
    -- When an admin last changed the name or role; created_at until then.
    updated_at       timestamptz NOT NULL,
    PRIMARY KEY (device_id, ifindex),
    CHECK ((role IS NULL) = (role_source IS NULL)),
    CHECK (role_source IS DISTINCT FROM 'suggested' OR role = suggested_role)
);

-- Interface names are unique per device regardless of case, so filters can
-- refer to an interface by name.
CREATE UNIQUE INDEX interfaces_name_key ON interfaces (device_id, lower(name)) WHERE name <> '';

-- +goose Down
DROP TABLE interfaces;
