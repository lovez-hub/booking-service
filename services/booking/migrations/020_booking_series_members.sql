CREATE INDEX bookings_series_members ON bookings (series_id, id) WHERE series_id IS NOT NULL;
