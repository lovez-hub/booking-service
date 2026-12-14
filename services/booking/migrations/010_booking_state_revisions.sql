-- Existing Kafka snapshots used revision 1 for active and 2 for cancelled.
ALTER TABLE bookings
    ADD COLUMN state_revision bigint NOT NULL DEFAULT 1 CHECK (state_revision > 0),
    ADD COLUMN checked_in_at timestamptz;
UPDATE bookings SET state_revision = 2 WHERE status = 'cancelled';

-- Preserve the event IDs, leases and wire version of messages still awaiting delivery.
ALTER TABLE booking_outbox ALTER COLUMN revision DROP EXPRESSION;
ALTER TABLE booking_outbox
    ALTER COLUMN revision TYPE bigint,
    ALTER COLUMN revision SET NOT NULL,
    ADD COLUMN wire_version smallint NOT NULL DEFAULT 1,
    ADD COLUMN checked_in_at timestamptz,
    ADD COLUMN previous_slot_id uuid;
ALTER TABLE booking_outbox ALTER COLUMN wire_version SET DEFAULT 2;

CREATE FUNCTION set_booking_state_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        NEW.state_revision := CASE WHEN NEW.status = 'cancelled' THEN 2 ELSE 1 END;
    ELSIF ROW(NEW.slot_id, NEW.status, NEW.checked_in_at)
            IS DISTINCT FROM ROW(OLD.slot_id, OLD.status, OLD.checked_in_at) THEN
        NEW.state_revision := OLD.state_revision + 1;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER booking_state_revision BEFORE INSERT OR UPDATE OF slot_id, status, checked_in_at ON bookings
    FOR EACH ROW EXECUTE FUNCTION set_booking_state_revision();

CREATE OR REPLACE FUNCTION enqueue_booking_state() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO booking_outbox
        (booking_id, room_id, slot_id, slot_start, status, revision, checked_in_at, previous_slot_id)
    SELECT NEW.id, s.room_id, s.id, s.starts_at, NEW.status, NEW.state_revision, NEW.checked_in_at,
           CASE WHEN TG_OP = 'UPDATE' AND NEW.slot_id <> OLD.slot_id THEN OLD.slot_id END
    FROM slots AS s WHERE s.id = NEW.slot_id;
    RETURN NULL;
END;
$$;

DROP TRIGGER booking_event_changed ON bookings;
CREATE TRIGGER booking_event_changed AFTER UPDATE OF slot_id, status, checked_in_at ON bookings
    FOR EACH ROW WHEN (OLD.state_revision <> NEW.state_revision)
    EXECUTE FUNCTION enqueue_booking_state();
