-- +goose NO TRANSACTION
-- +goose Up
-- Friendly names copied from PostgreSQL, which back the name dictionaries
-- (dict_devices, dict_interfaces, dict_subnets, dict_labels, dict_as_names)
-- that queries read at query time, so a rename also applies to past flows.
--
-- Flowalyzer fills these tables; ClickHouse never connects to PostgreSQL.
-- Each sync writes the full contents to the matching _staging table and
-- swaps the two with EXCHANGE TABLES, so the dictionaries never read a
-- half-written table. The dictionaries themselves are created by
-- Flowalyzer at startup, not here, because their source must name the
-- ClickHouse user and password, which don't belong in a migration.
--
-- MergeTree rather than Memory, so the names survive a ClickHouse restart.
CREATE TABLE names_devices
(
    device_id UInt64,
    name      String
)
ENGINE = MergeTree
ORDER BY device_id;

CREATE TABLE names_devices_staging AS names_devices;

CREATE TABLE names_interfaces
(
    device_id   UInt32,
    if_index    UInt32,
    name        String,
    description String,
    -- lan, wan, ignore, or '' when the interface has no role.
    role        String
)
ENGINE = MergeTree
ORDER BY (device_id, if_index);

CREATE TABLE names_interfaces_staging AS names_interfaces;

CREATE TABLE names_subnets
(
    -- A CIDR prefix, IPv4 ("10.0.0.0/8") or IPv6.
    prefix   String,
    label_id UInt32
)
ENGINE = MergeTree
ORDER BY prefix;

CREATE TABLE names_subnets_staging AS names_subnets;

CREATE TABLE names_labels
(
    label_id UInt64,
    name     String
)
ENGINE = MergeTree
ORDER BY label_id;

CREATE TABLE names_labels_staging AS names_labels;

CREATE TABLE names_as
(
    asn  UInt64,
    name String
)
ENGINE = MergeTree
ORDER BY asn;

CREATE TABLE names_as_staging AS names_as;

-- +goose Down
DROP DICTIONARY IF EXISTS dict_devices;
DROP DICTIONARY IF EXISTS dict_interfaces;
DROP DICTIONARY IF EXISTS dict_subnets;
DROP DICTIONARY IF EXISTS dict_labels;
DROP DICTIONARY IF EXISTS dict_as_names;
DROP TABLE IF EXISTS names_devices;
DROP TABLE IF EXISTS names_devices_staging;
DROP TABLE IF EXISTS names_interfaces;
DROP TABLE IF EXISTS names_interfaces_staging;
DROP TABLE IF EXISTS names_subnets;
DROP TABLE IF EXISTS names_subnets_staging;
DROP TABLE IF EXISTS names_labels;
DROP TABLE IF EXISTS names_labels_staging;
DROP TABLE IF EXISTS names_as;
DROP TABLE IF EXISTS names_as_staging;
