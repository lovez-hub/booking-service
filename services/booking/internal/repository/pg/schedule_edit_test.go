//go:build integration

package pg

import (
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"room-booking/services/booking/internal/cache"
	"room-booking/services/booking/internal/domain"
)

func TestScheduleReadAndEdit(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	room, err := s.CreateRoom(ctx, domain.RoomInput{Name: "Design"})
	if err != nil {
		t.Fatal(err)
	}
	input := domain.Schedule{RoomID: room.ID, DaysOfWeek: []int{1, 2, 3, 4, 5, 6, 7}, StartTime: "08:05", EndTime: "09:05"}
	if _, err := s.GetSchedule(ctx, uuid.NewString()); !errors.Is(err, domain.ErrRoomNotFound) {
		t.Fatalf("unknown room: %v", err)
	}
	if _, err := s.GetSchedule(ctx, room.ID); !errors.Is(err, domain.ErrScheduleNotFound) {
		t.Fatalf("missing schedule: %v", err)
	}
	if _, err := s.UpdateSchedule(ctx, input); !errors.Is(err, domain.ErrScheduleNotFound) {
		t.Fatalf("edit without a schedule: %v", err)
	}
	saved, err := s.CreateSchedule(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSchedule(ctx, room.ID)
	if err != nil || got.ID != saved.ID || got.RoomID != room.ID || got.StartTime != input.StartTime ||
		got.EndTime != input.EndTime || !slices.Equal(got.DaysOfWeek, input.DaysOfWeek) {
		t.Fatalf("read schedule = %+v, %v", got, err)
	}

	reader := cache.NewRooms(s, nil, "")
	if addr := os.Getenv("TEST_REDIS_ADDR"); addr != "" {
		client := cache.NewClient(addr)
		t.Cleanup(func() { _ = client.Close() })
		if err := client.Ping(ctx).Err(); err != nil {
			t.Fatal(err)
		}
		reader = cache.NewRooms(s, client, uuid.NewString())
	}
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 45)
	read := func(n int) []domain.Slot {
		t.Helper()
		slots, err := reader.Slots(ctx, room.ID, day)
		if err != nil || len(slots) != n {
			t.Fatalf("day has %d slots, want %d: %v", len(slots), n, err)
		}
		return slots
	}
	old := read(2)
	original, err := s.CreateBooking(ctx, domain.UserID, domain.BookingRequest{SlotID: old[0].ID, IdempotencyKey: "original"})
	if err != nil {
		t.Fatal(err)
	}
	shifted := input
	shifted.StartTime, shifted.EndTime = "08:15", "09:45"
	if _, err := s.UpdateSchedule(ctx, shifted); !errors.Is(err, domain.ErrScheduleConflict) {
		t.Fatalf("overlapping shifted grid accepted despite a booking: %v", err)
	}
	checkVersion(t, s, room.ID, 2)
	if _, err := s.CancelBooking(ctx, domain.UserID, original.ID); err != nil {
		t.Fatal(err)
	}
	read(2) // Warm the cache at the revision immediately preceding the edit.
	pendingStart := day.Add(8*time.Hour + 15*time.Minute)
	sub, err := s.Subscribe(ctx, domain.UserID, pendingStart, domain.RoomFilter{})
	if err != nil || sub.NotifiedAt != nil {
		t.Fatalf("subscription before edit: %+v, %v", sub, err)
	}
	for range 2 {
		got, err = s.UpdateSchedule(ctx, shifted)
		if err != nil || got.ID != saved.ID {
			t.Fatalf("edit or replay changed schedule identity: %+v, %v", got, err)
		}
		checkVersion(t, s, room.ID, 4)
	}
	fresh := read(3)
	if !fresh[0].Start.Equal(pendingStart) {
		t.Fatalf("cache returned a stale grid: %+v", fresh)
	}
	notices, err := s.Notifications(ctx, domain.UserID)
	if err != nil || len(notices) != 1 || notices[0].SlotID != fresh[0].ID {
		t.Fatalf("new interval did not match exactly once: %+v, %v", notices, err)
	}
	if _, err := s.CreateBooking(ctx, domain.UserID, domain.BookingRequest{SlotID: old[0].ID}); !errors.Is(err, domain.ErrSlotNotFound) {
		t.Fatalf("creation used a stale slot: %v", err)
	}
	replayed, err := s.CreateBooking(ctx, domain.UserID, domain.BookingRequest{SlotID: old[0].ID, IdempotencyKey: "original"})
	if err != nil || replayed.ID != original.ID {
		t.Fatalf("historical replay: %+v, %v", replayed, err)
	}
	b, err := s.CreateBooking(ctx, domain.UserID, domain.BookingRequest{SlotID: fresh[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reschedule(ctx, domain.UserID, b.ID, b.SlotID, old[1].ID); !errors.Is(err, domain.ErrSlotNotFound) {
		t.Fatalf("move used a stale slot: %v", err)
	}
	matches, err := s.Search(ctx, old[0].Start, domain.RoomFilter{})
	if err != nil || len(matches) != 0 {
		t.Fatalf("search exposed a stale slot: %+v, %v", matches, err)
	}
	occ, err := s.PreviewSeries(ctx, room.ID, []time.Time{old[1].Start, fresh[1].Start})
	if err != nil || len(occ) != 2 || occ[0].Status != "unscheduled" || occ[1].Status != "available" {
		t.Fatalf("series preview: %+v, %v", occ, err)
	}
	sub, err = s.Subscribe(ctx, domain.UserID, old[1].Start, domain.RoomFilter{})
	if err != nil || sub.NotifiedAt != nil {
		t.Fatalf("subscription matched a stale slot: %+v, %v", sub, err)
	}
	if _, err := s.CancelBooking(ctx, domain.UserID, b.ID); err != nil {
		t.Fatal(err)
	}
	input.EndTime = "10:05" // Retain original IDs and add slots to an already materialized day.
	if _, err := s.UpdateSchedule(ctx, input); err != nil {
		t.Fatal(err)
	}
	matches, err = s.Search(ctx, day.Add(9*time.Hour+35*time.Minute), domain.RoomFilter{})
	if err != nil || len(matches) != 1 {
		t.Fatalf("extended day is absent from search: %+v, %v", matches, err)
	}
	restored := read(4)
	if restored[0].ID != old[0].ID || restored[1].ID != old[1].ID {
		t.Fatal("original slot IDs changed after restoration")
	}
}

func TestScheduleEditRacesBooking(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	room, slots := subscriptionSlots(t, s)
	shifted := domain.Schedule{RoomID: room.ID, DaysOfWeek: []int{1, 2, 3, 4, 5, 6, 7}, StartTime: "08:15", EndTime: "09:15"}
	start := make(chan struct{})
	created, updated := make(chan error, 1), make(chan error, 1)
	go func() {
		<-start
		_, err := s.CreateBooking(ctx, domain.UserID, domain.BookingRequest{SlotID: slots[0].ID})
		created <- err
	}()
	go func() {
		<-start
		_, err := s.UpdateSchedule(ctx, shifted)
		updated <- err
	}()
	close(start)
	bookErr, editErr := <-created, <-updated
	if bookErr == nil && errors.Is(editErr, domain.ErrScheduleConflict) {
		return
	}
	if editErr == nil && errors.Is(bookErr, domain.ErrSlotNotFound) {
		return
	}
	t.Fatalf("inconsistent race result: booking %v, edit %v", bookErr, editErr)
}

func TestScheduleEditProtectsMeetingUntilItEnds(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	room, err := s.CreateRoom(ctx, domain.RoomInput{Name: "Occupied"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	start := now.Truncate(30 * time.Minute)
	if start.Hour() == 23 && start.Minute() == 30 {
		start = start.Add(-time.Minute)
	}
	end := start.Add(30 * time.Minute)
	if !end.After(now) {
		t.Skip("the final UTC minute is outside all same-day schedules")
	}
	var slotID string
	if err := s.pool.QueryRow(ctx, `INSERT INTO slots(room_id,starts_at,ends_at)
		VALUES ($1,$2,$3) RETURNING id`, room.ID, start, end).Scan(&slotID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, "INSERT INTO bookings(slot_id,user_id) VALUES ($1,$2)", slotID, domain.UserID); err != nil {
		t.Fatal(err)
	}
	input := domain.Schedule{RoomID: room.ID, DaysOfWeek: []int{}, StartTime: start.Format("15:04"), EndTime: end.Format("15:04")}
	if _, err := s.CreateSchedule(ctx, input); !errors.Is(err, domain.ErrScheduleConflict) {
		t.Fatalf("first schedule ignored an existing standalone booking: %v", err)
	}
	input.DaysOfWeek = []int{1, 2, 3, 4, 5, 6, 7}
	wanted := start.AddDate(0, 0, 35)
	sub, err := s.Subscribe(ctx, domain.UserID, wanted, domain.RoomFilter{})
	if err != nil || sub.NotifiedAt != nil {
		t.Fatalf("wait for a new schedule: %+v, %v", sub, err)
	}
	if _, err := s.CreateSchedule(ctx, input); err != nil {
		t.Fatal(err)
	}
	notices, err := s.Notifications(ctx, domain.UserID)
	if err != nil || len(notices) != 1 || !notices[0].Start.Equal(wanted) {
		t.Fatalf("first schedule did not match subscription: %+v, %v", notices, err)
	}
	input.DaysOfWeek = []int{}
	if _, err := s.CreateSchedule(ctx, input); !errors.Is(err, domain.ErrScheduleExists) {
		t.Fatalf("duplicate POST: %v", err)
	}
	if _, err := s.UpdateSchedule(ctx, input); !errors.Is(err, domain.ErrScheduleConflict) {
		t.Fatalf("ongoing meeting should prevent schedule removal: %v", err)
	}
	if _, err := s.pool.Exec(ctx, "UPDATE slots SET starts_at=starts_at-interval '1 day', ends_at=ends_at-interval '1 day' WHERE id=$1", slotID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSchedule(ctx, input); err != nil {
		t.Fatalf("past meeting prevented schedule edit: %v", err)
	}
	items, total, err := s.Bookings(ctx, 1, 10)
	if err != nil || total != 1 || items[0].SlotID != slotID || items[0].Status != "active" {
		t.Fatalf("past booking lost: %+v, %v", items, err)
	}
}
