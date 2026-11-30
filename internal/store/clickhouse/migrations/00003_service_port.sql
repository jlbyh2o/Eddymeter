-- +goose NO TRANSACTION
-- +goose Up
-- The service side of each conversation (the known service port of the two
-- ports, else the lower one; 0 for protocols without ports), chosen at
-- ingest. Reports group by service with it, and the hourly rollup keeps it
-- instead of both ports, so raw and rolled-up reports agree. Rows stored
-- before this column existed read as 0.
ALTER TABLE flows ADD COLUMN IF NOT EXISTS service_port UInt16 CODEC(ZSTD(1));

-- +goose Down
ALTER TABLE flows DROP COLUMN IF EXISTS service_port;
