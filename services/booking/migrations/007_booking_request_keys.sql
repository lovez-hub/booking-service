ALTER TABLE bookings
    ADD COLUMN request_key varchar(128),
    ADD COLUMN conference_requested boolean NOT NULL DEFAULT false;

CREATE UNIQUE INDEX bookings_user_request_key
    ON bookings (user_id, request_key) WHERE request_key IS NOT NULL;
