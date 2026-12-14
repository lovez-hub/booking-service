-- Legacy version 1 already created the bookings table and indexes.
CREATE TABLE IF NOT EXISTS bookings (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slot_id uuid NOT NULL REFERENCES slots(id),
    user_id uuid NOT NULL REFERENCES users(id),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'cancelled')),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS bookings_active_slot ON bookings (slot_id) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS bookings_user ON bookings (user_id);
CREATE INDEX IF NOT EXISTS bookings_newest ON bookings (created_at DESC, id DESC);
