CREATE TABLE room_subscriptions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id),
    starts_at timestamptz NOT NULL,
    min_capacity bigint CHECK (min_capacity > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    removed_at timestamptz,
    matched_slot_id uuid REFERENCES slots(id),
    notified_at timestamptz,
    CHECK ((matched_slot_id IS NULL) = (notified_at IS NULL))
);

CREATE UNIQUE INDEX room_subscriptions_live ON room_subscriptions (user_id, starts_at, min_capacity)
    NULLS NOT DISTINCT WHERE removed_at IS NULL;
CREATE INDEX room_subscriptions_pending ON room_subscriptions (starts_at)
    WHERE removed_at IS NULL AND notified_at IS NULL;
