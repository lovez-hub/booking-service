//go:build integration

package pg

import (
	_ "embed"
	"testing"

	"github.com/jackc/pgx/v5"

	"room-booking/services/booking/internal/domain"
)

//go:embed testdata/legacy_v1.sql
var legacySchema string

func TestMigrateLegacyDatabase(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	var roomID, slotID, bookedID, cancelledID string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, legacySchema); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE schema_migrations (version integer PRIMARY KEY);
			INSERT INTO schema_migrations VALUES (1)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, role) VALUES ($1,'user@example.test','user')`, domain.UserID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "INSERT INTO rooms (name) VALUES ('Legacy') RETURNING id").Scan(&roomID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schedules (room_id, days_of_week, start_time, end_time)
			VALUES ($1, ARRAY[1], '09:00', '09:30')`, roomID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO slots (room_id, starts_at, ends_at)
			VALUES ($1, '2000-01-03T09:00Z', '2000-01-03T09:30Z') RETURNING id`, roomID).Scan(&slotID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "INSERT INTO bookings (slot_id, user_id, status) VALUES ($1,$2,'cancelled') RETURNING id", slotID, domain.UserID).Scan(&cancelledID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "INSERT INTO bookings (slot_id, user_id) VALUES ($1,$2) RETURNING id", slotID, domain.UserID).Scan(&bookedID)
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rooms, err := s.Rooms(ctx, domain.RoomFilter{})
	if err != nil || len(rooms) != 1 || rooms[0].ID != roomID || rooms[0].Building != nil || len(rooms[0].Equipment) != 0 {
		t.Fatalf("migrated room attributes: %+v, %v", rooms, err)
	}
	withScreen, err := s.Rooms(ctx, domain.RoomFilter{Equipment: []string{"screen"}})
	if err != nil || len(withScreen) != 0 {
		t.Fatalf("legacy room unexpectedly matched equipment: %+v, %v", withScreen, err)
	}
	var backfilled int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM booking_outbox
		WHERE slot_id = $1 AND room_id = $2 AND wire_version = 1 AND (
			(booking_id = $3 AND status = 'active' AND revision = 1) OR
			(booking_id = $4 AND status = 'cancelled' AND revision = 2))`,
		slotID, roomID, bookedID, cancelledID).Scan(&backfilled); err != nil || backfilled != 2 {
		t.Fatalf("expected both historical booking states in the outbox: %d, %v", backfilled, err)
	}
	b, total, err := s.Bookings(ctx, 1, 10)
	if err != nil || len(b) != 2 || total != 2 {
		t.Fatalf("migrated booking: %v, total %d, error %v", b, total, err)
	}
	wantStatus := map[string]string{bookedID: "active", cancelledID: "cancelled"}
	for _, booking := range b {
		if booking.SlotID != slotID || booking.Status != wantStatus[booking.ID] {
			t.Fatalf("incorrect migrated booking: %+v", booking)
		}
	}
	// Legacy schedules did not prefill the next week. Startup fills the gap.
	if err := s.EnsureWindow(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	err = s.pool.QueryRow(ctx, `SELECT count(*) FROM slots WHERE room_id = $1 AND id <> $2`, roomID, slotID).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("expected one generated Monday after upgrade; got %d: %v", count, err)
	}
	if _, err := s.CancelBooking(ctx, domain.UserID, bookedID); err != nil {
		t.Fatal(err)
	}
	checkVersion(t, s, roomID, 1)
}
