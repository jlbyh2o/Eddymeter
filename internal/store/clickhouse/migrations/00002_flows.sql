-- +goose NO TRANSACTION
-- +goose Up
-- Raw flow records, one row per record as exported, after enrichment.
--
-- Layout, chosen for time-range reports grouped by device and by direction
-- (which is derived from the in_if/out_if interface roles at query time):
--
-- * PARTITION BY day. Retention is a TTL on time_received, and with
--   ttl_only_drop_parts expired days are dropped as whole parts instead of
--   being rewritten. A year of retention is 365 partitions, which is fine.
-- * ORDER BY (device_id, 5-minute bucket, in_if, out_if). A typical site has
--   one to a few devices, so the device prefix costs little when a query
--   covers all devices and lets per-device queries skip the others. The
--   5-minute bucket lets "last 15 minutes" read only a few granules per
--   device, and sorting by interface pair inside each bucket groups rows of
--   the same direction together, which also compresses well.
-- * Addresses are IPv6; IPv4 addresses are stored IPv4-mapped
--   (::ffff:a.b.c.d), so one code path handles both. The unspecified address
--   :: means "not present" (for example, NAT columns when the exporter
--   doesn't send post-NAT addresses).
-- * bytes and packets are stored as received from ingest, which has already
--   scaled them by sampling_rate.
-- * The TTL starts at 30 days; Flowalyzer changes it at startup and when the
--   retention setting changes (ALTER TABLE flows MODIFY TTL).
-- * non_replicated_deduplication_window lets the batch writer retry an
--   insert with the same insert_deduplication_token without storing the
--   batch twice if the first attempt actually succeeded.
CREATE TABLE flows
(
    time_received      DateTime('UTC') CODEC(Delta, ZSTD(1)),
    flow_start         DateTime64(3, 'UTC') CODEC(Delta, ZSTD(1)),
    flow_end           DateTime64(3, 'UTC') CODEC(Delta, ZSTD(1)),

    exporter_addr      IPv6 CODEC(ZSTD(1)),
    observation_domain UInt32 CODEC(ZSTD(1)),
    device_id          UInt32,
    in_if              UInt32,
    out_if             UInt32,

    src_addr           IPv6 CODEC(ZSTD(1)),
    dst_addr           IPv6 CODEC(ZSTD(1)),
    src_port           UInt16 CODEC(ZSTD(1)),
    dst_port           UInt16 CODEC(ZSTD(1)),
    protocol           UInt8 CODEC(ZSTD(1)),
    tcp_flags          UInt8 CODEC(ZSTD(1)),

    nat_src_addr       IPv6 CODEC(ZSTD(1)),
    nat_dst_addr       IPv6 CODEC(ZSTD(1)),
    nat_src_port       UInt16 CODEC(ZSTD(1)),
    nat_dst_port       UInt16 CODEC(ZSTD(1)),

    src_vlan           UInt16 CODEC(ZSTD(1)),
    dst_vlan           UInt16 CODEC(ZSTD(1)),
    -- MAC addresses as 48-bit integers; MACNumToString() formats them.
    src_mac            UInt64 CODEC(ZSTD(1)),
    dst_mac            UInt64 CODEC(ZSTD(1)),

    src_as             UInt32 CODEC(ZSTD(1)),
    dst_as             UInt32 CODEC(ZSTD(1)),
    src_country        LowCardinality(String),
    dst_country        LowCardinality(String),

    bytes              UInt64 CODEC(T64, ZSTD(1)),
    packets            UInt64 CODEC(T64, ZSTD(1)),
    sampling_rate      UInt32 CODEC(ZSTD(1))
)
ENGINE = MergeTree
PARTITION BY toYYYYMMDD(time_received)
ORDER BY (device_id, toStartOfFiveMinutes(time_received), in_if, out_if)
TTL time_received + INTERVAL 30 DAY
SETTINGS
    ttl_only_drop_parts = 1,
    materialize_ttl_recalculate_only = 1,
    non_replicated_deduplication_window = 1000;

-- +goose Down
DROP TABLE flows;
