CREATE TABLE booking_outbox (
    event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id uuid NOT NULL,
    room_id uuid NOT NULL,
    slot_id uuid NOT NULL,
    slot_start timestamptz NOT NULL,
    status text NOT NULL CHECK (status IN ('active', 'cancelled')),
    revision smallint GENERATED ALWAYS AS (CASE WHEN status = 'active' THEN 1 ELSE 2 END) STORED,
    queued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    lease_until timestamptz NOT NULL DEFAULT '-infinity',
    lease_token uuid,
    UNIQUE (booking_id, revision)
);

CREATE INDEX booking_outbox_oldest ON booking_outbox (queued_at, event_id);

CREATE FUNCTION enqueue_booking_state() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO booking_outbox (booking_id, room_id, slot_id, slot_start, status)
    SELECT NEW.id, s.room_id, s.id, s.starts_at, NEW.status
    FROM slots AS s WHERE s.id = NEW.slot_id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER booking_event_created AFTER INSERT ON bookings
    FOR EACH ROW EXECUTE FUNCTION enqueue_booking_state();
CREATE TRIGGER booking_event_changed AFTER UPDATE OF status ON bookings
    FOR EACH ROW WHEN (OLD.status IS DISTINCT FROM NEW.status)
    EXECUTE FUNCTION enqueue_booking_state();

-- This transaction already holds the table lock taken by CREATE TRIGGER.
-- Backfill the known current state, including bookings cancelled before the upgrade.
INSERT INTO booking_outbox (booking_id, room_id, slot_id, slot_start, status)
SELECT b.id, s.room_id, s.id, s.starts_at, b.status
FROM bookings AS b JOIN slots AS s ON s.id = b.slot_id;
