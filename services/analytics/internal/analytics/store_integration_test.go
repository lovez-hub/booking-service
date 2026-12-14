//go:build integration

package analytics

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"room-booking/internal/events"
)

func TestClickHouseReplayAndLateDelivery(t *testing.T) {
	addr := os.Getenv("TEST_CLICKHOUSE_ADDR")
	if addr == "" {
		t.Skip("set TEST_CLICKHOUSE_ADDR to run the projection test")
	}
	database := os.Getenv("TEST_CLICKHOUSE_DATABASE")
	if database == "" {
		t.Fatal("TEST_CLICKHOUSE_DATABASE must name a test database")
	}
	user := os.Getenv("TEST_CLICKHOUSE_USER")
	if user == "" {
		user = "default"
	}
	store, err := Open(addr, database, user, os.Getenv("TEST_CLICKHOUSE_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	active := sampleState()
	cancelled := active
	cancelled.EventID, cancelled.Revision, cancelled.Status = uuid.NewString(), 2, "cancelled"
	rebooked := sampleState()
	rebooked.RoomID, rebooked.SlotID = active.RoomID, active.SlotID
	moved := rebooked
	moved.RoomID, moved.SlotID, moved.EventID = uuid.NewString(), uuid.NewString(), uuid.NewString()
	moved.SlotStart, moved.Revision = time.Now().UTC().Add(-24*time.Hour), 257
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := store.conn.Exec(ctx, "ALTER TABLE booking_states DELETE WHERE room_id IN (toUUID(?), toUUID(?)) SETTINGS mutations_sync = 1", active.RoomID, moved.RoomID); err != nil {
			t.Errorf("remove test rows: %v", err)
		}
	})
	for _, batch := range [][]events.BookingState{{cancelled, rebooked}, {cancelled}, {active, rebooked}, {active}} {
		if err := store.Save(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(day time.Time, want RoomDaily) {
		t.Helper()
		rows, err := store.Daily(ctx, day)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.RoomID == want.RoomID {
				if row != want {
					t.Fatalf("day %s: got %+v, want %+v", day, row, want)
				}
				return
			}
		}
		t.Fatal("projected room missing from report")
	}
	expect(active.SlotStart, RoomDaily{RoomID: active.RoomID, Bookings: 2, Active: 1, Cancelled: 1})
	save := func(states ...events.BookingState) {
		t.Helper()
		if err := store.Save(ctx, states); err != nil {
			t.Fatal(err)
		}
	}
	save(moved, moved, rebooked)
	expect(active.SlotStart, RoomDaily{RoomID: active.RoomID, Bookings: 1, Cancelled: 1})
	expect(moved.SlotStart, RoomDaily{RoomID: moved.RoomID, Bookings: 1, Active: 1, Unconfirmed: 1})
	marked := moved
	marked.EventID, marked.Revision, marked.CheckedInAt = uuid.NewString(), 258, &moved.SlotStart
	save(marked, moved, marked)
	expect(moved.SlotStart, RoomDaily{RoomID: moved.RoomID, Bookings: 1, Active: 1, CheckedIn: 1})
	revoked := marked
	revoked.EventID, revoked.Revision, revoked.Status = uuid.NewString(), 259, "cancelled"
	save(revoked, marked, rebooked)
	expect(moved.SlotStart, RoomDaily{RoomID: moved.RoomID, Bookings: 1, Cancelled: 1})

	// Older ClickHouse inserts contained only a day. They remain reportable
	// even without a complete Kafka replay to supply the original slot time.
	legacy := sampleState()
	if err := store.conn.Exec(ctx, `INSERT INTO booking_states
		(slot_day, room_id, booking_id, slot_id, event_id, status, revision)
		VALUES (?, ?, ?, ?, ?, 'active', 1)`, moved.SlotStart.Format(time.DateOnly), moved.RoomID, legacy.BookingID, legacy.SlotID, legacy.EventID); err != nil {
		t.Fatal(err)
	}
	expect(moved.SlotStart, RoomDaily{RoomID: moved.RoomID, Bookings: 2, Active: 1, Cancelled: 1, Unconfirmed: 1})
}
