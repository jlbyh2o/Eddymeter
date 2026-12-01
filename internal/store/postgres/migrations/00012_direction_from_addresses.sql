-- +goose Up
-- How a device's traffic direction is derived: from the roles of each
-- record's input and output interfaces ("interfaces", the default), or from
-- whether its source and destination are internal addresses ("addresses"),
-- for exporters that don't report usable interfaces. Applied at query time,
-- so changing it also changes historical reports.
ALTER TABLE devices ADD COLUMN direction_from text NOT NULL DEFAULT 'interfaces'
    CHECK (direction_from IN ('interfaces', 'addresses'));

-- Whether a subnet label's networks are internal, for devices that derive
-- direction from addresses. Existing labels stay internal.
ALTER TABLE subnet_labels ADD COLUMN internal boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE subnet_labels DROP COLUMN internal;
ALTER TABLE devices DROP COLUMN direction_from;
