-- The original tables kept the revision number but not its timestamp. Existing
-- calendar entries first become available at the time this migration runs.
ALTER TABLE bookings
    ADD COLUMN calendar_updated_at timestamptz NOT NULL DEFAULT statement_timestamp();

CREATE FUNCTION stamp_calendar_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.calendar_updated_at := clock_timestamp();
    RETURN NEW;
END;
$$;

CREATE TRIGGER booking_calendar_revision BEFORE UPDATE OF slot_id, status, checked_in_at ON bookings
    FOR EACH ROW WHEN (ROW(OLD.slot_id, OLD.status, OLD.checked_in_at)
        IS DISTINCT FROM ROW(NEW.slot_id, NEW.status, NEW.checked_in_at))
    EXECUTE FUNCTION stamp_calendar_revision();
