CREATE TABLE closure_outbox (
    event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    closure_id uuid NOT NULL,
    booking_id uuid NOT NULL,
    recipient_email text NOT NULL,
    room_id uuid NOT NULL,
    room_name text NOT NULL,
    slot_start timestamptz NOT NULL,
    slot_end timestamptz NOT NULL,
    closure_start timestamptz NOT NULL,
    closure_end timestamptz NOT NULL,
    reason text NOT NULL,
    queued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    lease_until timestamptz NOT NULL DEFAULT '-infinity',
    lease_token uuid,
    UNIQUE (closure_id, booking_id)
);

CREATE INDEX closure_outbox_oldest ON closure_outbox (queued_at, event_id);

-- Only an actual insertion emits mail. Replaying a request for the same
-- closure, even after its outbox rows have been published, creates no rows.
CREATE FUNCTION enqueue_closure_notices() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO closure_outbox (
        closure_id, booking_id, recipient_email, room_id, room_name, slot_start, slot_end,
        closure_start, closure_end, reason
    )
    SELECT NEW.id, b.id, u.email, r.id, left(r.name, 256), s.starts_at, s.ends_at,
           NEW.starts_at, NEW.ends_at, NEW.reason
    FROM slots s
    JOIN rooms r ON r.id = s.room_id
    JOIN bookings b ON b.slot_id = s.id
    JOIN users u ON u.id = b.user_id
    WHERE s.room_id = NEW.room_id AND b.status = 'active' AND u.password_hash IS NOT NULL
      AND s.ends_at > statement_timestamp()
      AND s.starts_at < NEW.ends_at AND NEW.starts_at < s.ends_at
    ORDER BY b.id
    FOR SHARE OF b;
    RETURN NULL;
END;
$$;

CREATE TRIGGER room_closure_added AFTER INSERT ON room_closures
    FOR EACH ROW EXECUTE FUNCTION enqueue_closure_notices();
