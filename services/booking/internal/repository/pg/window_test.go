//go:build integration

package pg

import (
	"testing"
	"time"

	"room-booking/services/booking/internal/domain"
)

func checkVersion(t *testing.T, s *Store, roomID string, want int64) {
	t.Helper()
	got, err := s.SlotsVersion(t.Context(), roomID)
	if err != nil || got != want {
		t.Fatalf("slot version = %d, want %d, error %v", got, want, err)
	}
}

func TestSevenDayWindowAndVersions(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	room, err := s.CreateRoom(ctx, domain.RoomInput{Name: "Week"})
	if err != nil {
		t.Fatal(err)
	}
	if version, err := s.RoomsVersion(ctx); err != nil || version != 1 {
		t.Fatalf("room list version = %d, want 1: %v", version, err)
	}
	checkVersion(t, s, room.ID, 0)
	_, err = s.CreateSchedule(ctx, domain.Schedule{
		RoomID: room.ID, DaysOfWeek: []int{1, 2, 3, 4, 5, 6, 7}, StartTime: "08:05", EndTime: "09:20",
	})
	if err != nil {
		t.Fatal(err)
	}
	checkVersion(t, s, room.ID, 1)

	// Inspect storage directly so read-through materialization cannot hide an empty window.
	var count int
	var first, last time.Time
	err = s.pool.QueryRow(ctx, `SELECT count(*), min(starts_at), max(starts_at) FROM slots WHERE room_id = $1`, room.ID).Scan(&count, &first, &last)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	expected := day.Add(8*time.Hour + 5*time.Minute)
	if count != 14 || !first.Equal(expected) || !last.Equal(expected.AddDate(0, 0, 6).Add(30*time.Minute)) {
		t.Fatalf("unexpected generated window: %d slots, starts %s to %s", count, first, last)
	}
	slots, err := s.Slots(ctx, room.ID, day.AddDate(0, 0, 2))
	if err != nil || len(slots) != 2 {
		t.Fatalf("unexpected slots: %+v, %v", slots, err)
	}
	if err := s.EnsureWindow(ctx); err != nil {
		t.Fatal(err)
	}
	checkVersion(t, s, room.ID, 1)
	again, err := s.Slots(ctx, room.ID, day.AddDate(0, 0, 2))
	if err != nil || len(again) != len(slots) || again[0].ID != slots[0].ID || again[1].ID != slots[1].ID {
		t.Fatalf("slot IDs changed after refresh: %+v, %v", again, err)
	}
	booked, err := s.CreateBooking(ctx, domain.UserID, domain.BookingRequest{SlotID: slots[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	checkVersion(t, s, room.ID, 2)
	for range 2 {
		if _, err := s.CancelBooking(ctx, domain.UserID, booked.ID); err != nil {
			t.Fatal(err)
		}
		checkVersion(t, s, room.ID, 3)
	}
}
