-- +goose Up
-- Subnet labels: friendly names for groups of networks, such as
-- "Accounting" for 10.0.20.0/24. A label is an entity with a stable ID so
-- that saved filters and views keep working when it is renamed. Names are
-- unique ignoring letter case: name_key is the name as the application
-- folds it for comparison, so the rule doesn't depend on the database's
-- collation.
CREATE TABLE subnet_labels (
    id          integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        text NOT NULL CHECK (name <> ''),
    name_key    text NOT NULL,
    description text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    CONSTRAINT subnet_labels_name_key UNIQUE (name_key)
);

-- The networks a label covers. Each network belongs to at most one label;
-- nested networks may belong to different labels, and the most specific one
-- wins. The application stores IPv4 networks as IPv4 (never IPv4-mapped
-- IPv6) with the host bits zeroed, so each network has one spelling.
CREATE TABLE subnet_label_cidrs (
    cidr     cidr PRIMARY KEY,
    label_id integer NOT NULL REFERENCES subnet_labels (id) ON DELETE CASCADE
);

CREATE INDEX subnet_label_cidrs_label_id_idx ON subnet_label_cidrs (label_id);

-- +goose Down
DROP TABLE subnet_label_cidrs;
DROP TABLE subnet_labels;
