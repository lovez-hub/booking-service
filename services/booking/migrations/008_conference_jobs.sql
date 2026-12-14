ALTER TABLE bookings ADD COLUMN conference_link text;

CREATE TABLE conference_jobs (
    booking_id uuid PRIMARY KEY REFERENCES bookings(id) ON DELETE CASCADE,
    available_at timestamptz NOT NULL DEFAULT now(),
    lease_token uuid,
    attempts integer NOT NULL DEFAULT 0
);
CREATE INDEX conference_jobs_available ON conference_jobs (available_at, booking_id);
