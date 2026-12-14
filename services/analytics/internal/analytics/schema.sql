CREATE TABLE IF NOT EXISTS booking_states (
    slot_day FixedString(10),
    room_id UUID,
    booking_id UUID,
    slot_id UUID,
    event_id UUID,
    status Enum8('active' = 1, 'cancelled' = 2),
    revision UInt64,
    slot_start_us Nullable(Int64),
    checked_in UInt8 DEFAULT 0
) ENGINE = ReplacingMergeTree(revision)
ORDER BY (slot_day, room_id, booking_id)
