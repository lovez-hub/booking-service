ALTER TABLE rooms ADD COLUMN availability_version bigint NOT NULL DEFAULT 0;

CREATE FUNCTION bump_schedule_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE rooms SET availability_version = availability_version + 1 WHERE id = NEW.room_id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER schedule_created AFTER INSERT ON schedules
    FOR EACH ROW EXECUTE FUNCTION bump_schedule_version();

CREATE FUNCTION bump_booking_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE rooms SET availability_version = availability_version + 1
    WHERE id = (SELECT room_id FROM slots WHERE id = NEW.slot_id);
    RETURN NULL;
END;
$$;

CREATE TRIGGER booking_created AFTER INSERT ON bookings
    FOR EACH ROW EXECUTE FUNCTION bump_booking_version();
CREATE TRIGGER booking_status_changed AFTER UPDATE OF status ON bookings
    FOR EACH ROW WHEN (OLD.status IS DISTINCT FROM NEW.status)
    EXECUTE FUNCTION bump_booking_version();
