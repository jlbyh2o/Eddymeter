-- +goose Up
-- What each device's SNMP agent last said about itself: sysObjectID.0, in
-- dotted form, and sysDescr.0. Eddymeter detects the device's vendor from
-- them; '' until a poll reads them.
ALTER TABLE device_snmp
    ADD COLUMN sys_object_id text NOT NULL DEFAULT '',
    ADD COLUMN sys_descr text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE device_snmp
    DROP COLUMN sys_descr,
    DROP COLUMN sys_object_id;
