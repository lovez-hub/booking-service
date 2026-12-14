CREATE TABLE room_closures (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    room_id uuid NOT NULL REFERENCES rooms(id),
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL CHECK (ends_at > starts_at),
    reason text NOT NULL,
    UNIQUE (room_id, starts_at, ends_at)
);

CREATE FUNCTION room_slot_closed(room uuid, slot_start timestamptz, slot_end timestamptz)
RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM room_closures c
        WHERE c.room_id = room AND c.starts_at < slot_end AND slot_start < c.ends_at)
$$;

-- Writers share the same room lock as maintenance. The trigger also covers old
-- API binaries during rollout and hours that had not yet been materialized.
CREATE FUNCTION check_booking_closure() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    target slots%ROWTYPE;
BEGIN
    SELECT * INTO target FROM slots WHERE id = NEW.slot_id;
    PERFORM pg_advisory_xact_lock_shared(hashtextextended('room-closures:' || target.room_id::text, 0));
    IF room_slot_closed(target.room_id, target.starts_at, target.ends_at) THEN
        RAISE EXCEPTION 'room closed during this slot' USING ERRCODE = 'P4001';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER booking_closure_guard BEFORE INSERT OR UPDATE OF slot_id ON bookings
    FOR EACH ROW WHEN (NEW.status = 'active') EXECUTE FUNCTION check_booking_closure();
