-- +goose NO TRANSACTION
-- +goose Up
-- What queries need to derive direction from addresses: each device's
-- setting and exporter address (dict_devices), and whether each subnet
-- label network is internal or external (dict_subnets). Eddymeter recreates the
-- dictionaries with the new attributes at startup and fills the tables on
-- its next sync. Until then devices read as interface mode and label
-- networks as internal, which matches the PostgreSQL defaults.
ALTER TABLE names_devices ADD COLUMN IF NOT EXISTS address IPv6 DEFAULT '::';
ALTER TABLE names_devices ADD COLUMN IF NOT EXISTS direction_from String DEFAULT '';
ALTER TABLE names_devices_staging ADD COLUMN IF NOT EXISTS address IPv6 DEFAULT '::';
ALTER TABLE names_devices_staging ADD COLUMN IF NOT EXISTS direction_from String DEFAULT '';
-- scope: 1 for internal networks, 2 for external ones.
ALTER TABLE names_subnets ADD COLUMN IF NOT EXISTS scope UInt8 DEFAULT 1;
ALTER TABLE names_subnets_staging ADD COLUMN IF NOT EXISTS scope UInt8 DEFAULT 1;

-- +goose Down
ALTER TABLE names_subnets_staging DROP COLUMN IF EXISTS scope;
ALTER TABLE names_subnets DROP COLUMN IF EXISTS scope;
ALTER TABLE names_devices_staging DROP COLUMN IF EXISTS direction_from;
ALTER TABLE names_devices_staging DROP COLUMN IF EXISTS address;
ALTER TABLE names_devices DROP COLUMN IF EXISTS direction_from;
ALTER TABLE names_devices DROP COLUMN IF EXISTS address;
