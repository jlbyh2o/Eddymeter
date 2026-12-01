-- +goose Up
-- The AS and country datasets can come from DB-IP Lite, MaxMind GeoLite, or
-- IPinfo Lite, so their names no longer name DB-IP. The status column can
-- also be "rejected": the source refused the configured credentials.
UPDATE reference_data SET name = 'asn' WHERE name = 'dbip-asn';
UPDATE reference_data SET name = 'country' WHERE name = 'dbip-country';

-- +goose Down
UPDATE reference_data SET name = 'dbip-asn' WHERE name = 'asn';
UPDATE reference_data SET name = 'dbip-country' WHERE name = 'country';
