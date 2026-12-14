CREATE FUNCTION schedule_includes(days integer[], opens time, closes time, instant timestamptz)
RETURNS boolean LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT extract(isodow FROM utc_start)::int = ANY(days)
       AND utc_start >= utc_start::date + opens
       AND utc_start + interval '30 minutes' <= utc_start::date + closes
       AND mod(extract(epoch FROM utc_start - (utc_start::date + opens)), 1800) = 0
    FROM (SELECT instant AT TIME ZONE 'UTC' AS utc_start) utc
$$;

-- Keep physical slots for booking history and idempotent replays. Standalone
-- slots in legacy rooms with no schedule keep their original availability.
CREATE VIEW scheduled_slots AS
    SELECT sl.* FROM slots sl LEFT JOIN schedules sc ON sc.room_id = sl.room_id
    WHERE sc.id IS NULL OR schedule_includes(sc.days_of_week, sc.start_time, sc.end_time, sl.starts_at);

CREATE TRIGGER schedule_updated AFTER UPDATE OF days_of_week, start_time, end_time ON schedules
    FOR EACH ROW WHEN ((OLD.days_of_week, OLD.start_time, OLD.end_time)
        IS DISTINCT FROM (NEW.days_of_week, NEW.start_time, NEW.end_time))
    EXECUTE FUNCTION bump_schedule_version();

-- The existing booking trigger covers both inserts and moves, including
-- writers still running the previous application version during a rollout.
CREATE OR REPLACE FUNCTION check_booking_closure() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    target slots%ROWTYPE;
BEGIN
    SELECT * INTO target FROM slots WHERE id = NEW.slot_id;
    PERFORM pg_advisory_xact_lock_shared(hashtextextended('room-closures:' || target.room_id::text, 0));
    IF EXISTS (SELECT 1 FROM schedules sc WHERE sc.room_id = target.room_id
        AND NOT schedule_includes(sc.days_of_week, sc.start_time, sc.end_time, target.starts_at)) THEN
        RAISE EXCEPTION 'slot outside room schedule' USING ERRCODE = 'P4002';
    END IF;
    IF room_slot_closed(target.room_id, target.starts_at, target.ends_at) THEN
        RAISE EXCEPTION 'room closed during this slot' USING ERRCODE = 'P4001';
    END IF;
    RETURN NEW;
END;
$$;
