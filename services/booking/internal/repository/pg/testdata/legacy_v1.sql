CREATE TABLE users (
    id uuid PRIMARY KEY,
    email text NOT NULL UNIQUE,
    role text NOT NULL CHECK (role IN ('admin', 'user')),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE rooms (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    description text,
    capacity bigint CHECK (capacity >= 0),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE schedules (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    room_id uuid NOT NULL UNIQUE REFERENCES rooms(id),
    days_of_week integer[] NOT NULL CHECK (
        days_of_week <@ ARRAY[1, 2, 3, 4, 5, 6, 7]
    ),
    start_time time NOT NULL,
    end_time time NOT NULL CHECK (end_time > start_time)
);

CREATE TABLE slots (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    room_id uuid NOT NULL REFERENCES rooms(id),
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL CHECK (ends_at = starts_at + interval '30 minutes'),
    UNIQUE (room_id, starts_at)
);

CREATE TABLE bookings (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slot_id uuid NOT NULL REFERENCES slots(id),
    user_id uuid NOT NULL REFERENCES users(id),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'cancelled')),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX bookings_active_slot ON bookings (slot_id) WHERE status = 'active';
CREATE INDEX bookings_user ON bookings (user_id);
CREATE INDEX bookings_newest ON bookings (created_at DESC, id DESC);
