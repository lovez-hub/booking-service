BEGIN;

INSERT INTO rooms (id, name, description, capacity)
VALUES ('00000000-0000-4000-8000-000000000101', 'Атлас', 'Переговорная на первом этаже', 6)
ON CONFLICT (id) DO NOTHING;

INSERT INTO schedules (room_id, days_of_week, start_time, end_time)
VALUES ('00000000-0000-4000-8000-000000000101', ARRAY[1, 2, 3, 4, 5], '09:00', '18:00')
ON CONFLICT (room_id) DO NOTHING;

COMMIT;
