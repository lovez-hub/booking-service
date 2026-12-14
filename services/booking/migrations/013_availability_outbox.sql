CREATE TABLE availability_outbox (
    event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    subscription_id uuid NOT NULL UNIQUE,
    recipient_email text NOT NULL,
    room_id uuid NOT NULL,
    room_name text NOT NULL,
    slot_id uuid NOT NULL,
    slot_start timestamptz NOT NULL,
    queued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    lease_until timestamptz NOT NULL DEFAULT '-infinity',
    lease_token uuid
);

CREATE INDEX availability_outbox_oldest ON availability_outbox (queued_at, event_id);

CREATE FUNCTION enqueue_availability_match() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Retain the delivery details at the instant of the match. Limit the display
    -- name so an oversized room description in its name cannot block publication.
    INSERT INTO availability_outbox (subscription_id, recipient_email, room_id, room_name, slot_id, slot_start)
    SELECT NEW.id, u.email, r.id, left(r.name, 256), s.id, s.starts_at
    FROM slots AS s JOIN rooms AS r ON r.id = s.room_id
    JOIN users AS u ON u.id = NEW.user_id
    WHERE s.id = NEW.matched_slot_id;
    RETURN NULL;
END;
$$;

-- A subscription always starts unmatched. Both initial signup and release
-- delivery use the same UPDATE to record its first available slot.
CREATE TRIGGER subscription_first_match AFTER UPDATE OF matched_slot_id ON room_subscriptions
    FOR EACH ROW WHEN (OLD.matched_slot_id IS NULL AND NEW.matched_slot_id IS NOT NULL)
    EXECUTE FUNCTION enqueue_availability_match();
