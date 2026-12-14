CREATE TABLE IF NOT EXISTS mail_deliveries (
    subscription_id uuid PRIMARY KEY,
    event_id uuid NOT NULL UNIQUE,
    recipient text NOT NULL,
    room_name text NOT NULL,
    slot_id uuid NOT NULL,
    slot_start timestamptz NOT NULL,
    status text NOT NULL CHECK (status IN ('pending', 'sent', 'expired')),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    attempts integer NOT NULL DEFAULT 0,
    lease_token uuid,
    sent_at timestamptz
);
CREATE INDEX IF NOT EXISTS mail_deliveries_ready ON mail_deliveries (next_attempt_at, subscription_id)
    WHERE status='pending';
CREATE INDEX IF NOT EXISTS mail_deliveries_expired ON mail_deliveries (subscription_id) WHERE status='expired';

-- Separate jobs keep older availability-only workers from claiming closure mail during a rollout.
CREATE TABLE IF NOT EXISTS closure_mail_deliveries (
    event_id uuid PRIMARY KEY,
    closure_id uuid NOT NULL,
    booking_id uuid NOT NULL,
    notice jsonb NOT NULL,
    status text NOT NULL CHECK (status IN ('pending', 'sent', 'expired')),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    attempts integer NOT NULL DEFAULT 0,
    lease_token uuid,
    sent_at timestamptz,
    UNIQUE (closure_id, booking_id)
);
CREATE INDEX IF NOT EXISTS closure_mail_deliveries_ready ON closure_mail_deliveries (next_attempt_at, event_id)
    WHERE status='pending';
CREATE INDEX IF NOT EXISTS closure_mail_deliveries_expired ON closure_mail_deliveries (event_id) WHERE status='expired';
