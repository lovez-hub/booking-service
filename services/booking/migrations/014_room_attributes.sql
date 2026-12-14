ALTER TABLE rooms
    ADD COLUMN building text,
    ADD COLUMN building_key text,
    ADD COLUMN equipment text[] NOT NULL DEFAULT '{}';
CREATE INDEX rooms_building_key ON rooms (building_key) WHERE building_key IS NOT NULL;
CREATE INDEX rooms_equipment ON rooms USING gin (equipment);

ALTER TABLE room_subscriptions
    ADD COLUMN building_key text,
    ADD COLUMN equipment text[] NOT NULL DEFAULT '{}';
DROP INDEX room_subscriptions_live;
CREATE UNIQUE INDEX room_subscriptions_live ON room_subscriptions
    (user_id, starts_at, min_capacity, building_key, equipment) NULLS NOT DISTINCT
    WHERE removed_at IS NULL;
