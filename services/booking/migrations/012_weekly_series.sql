CREATE TABLE booking_series (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id),
    request_key varchar(128) NOT NULL,
    request jsonb NOT NULL,
    result jsonb,
    UNIQUE (user_id, request_key)
);

ALTER TABLE bookings ADD COLUMN series_id uuid REFERENCES booking_series(id);
