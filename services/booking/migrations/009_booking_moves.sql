-- Unmoved bookings already carry their original slot in slot_id.
ALTER TABLE bookings ADD COLUMN initial_slot_id uuid REFERENCES slots(id);

CREATE FUNCTION bump_moved_rooms() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    affected_room uuid;
BEGIN
    -- Lock both rooms in the same order, incrementing once for a same-room move.
    FOR affected_room IN
        SELECT DISTINCT room_id FROM slots WHERE id IN (OLD.slot_id, NEW.slot_id) ORDER BY room_id
    LOOP
        UPDATE rooms SET availability_version = availability_version + 1 WHERE id = affected_room;
    END LOOP;
    RETURN NULL;
END;
$$;

CREATE TRIGGER booking_moved AFTER UPDATE OF slot_id ON bookings
    FOR EACH ROW WHEN (OLD.slot_id IS DISTINCT FROM NEW.slot_id)
    EXECUTE FUNCTION bump_moved_rooms();
