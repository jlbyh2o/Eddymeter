-- +goose NO TRANSACTION
-- +goose Up
-- Baseline migration: starts schema version tracking. Flow tables are added
-- in later migrations.
SELECT 1;

-- +goose Down
SELECT 1;
