-- The original successful representation must survive reopening (which deletes
-- the active closure). Different keys can refer to the same active interval.
CREATE TABLE room_closure_requests (
    admin_id uuid NOT NULL REFERENCES users(id),
    request_key text NOT NULL,
    closure_id uuid NOT NULL,
    room_id uuid NOT NULL,
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    reason text NOT NULL,
    PRIMARY KEY (admin_id, request_key)
);
