-- Legacy version 1 already created these tables.
CREATE TABLE IF NOT EXISTS rooms (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    description text,
    capacity bigint CHECK (capacity >= 0),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS schedules (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    room_id uuid NOT NULL UNIQUE REFERENCES rooms(id),
    days_of_week integer[] NOT NULL CHECK (
        days_of_week <@ ARRAY[1, 2, 3, 4, 5, 6, 7]
    ),
    start_time time NOT NULL,
    end_time time NOT NULL CHECK (end_time > start_time)
);

CREATE TABLE IF NOT EXISTS slots (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    room_id uuid NOT NULL REFERENCES rooms(id),
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL CHECK (ends_at = starts_at + interval '30 minutes'),
    UNIQUE (room_id, starts_at)
);
