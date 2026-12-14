//go:build integration

package pg

import (
	"testing"
	"time"

	"room-booking/services/booking/internal/domain"
)

func subscriptionSlots(t *testing.T, s *Store) (domain.Room, []domain.Slot) {
	t.Helper()
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	room, err := s.CreateRoom(ctx, domain.RoomInput{Name: "Design", Capacity: new(6)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateSchedule(ctx, domain.Schedule{RoomID: room.ID, DaysOfWeek: []int{1, 2, 3, 4, 5, 6, 7}, StartTime: "08:05", EndTime: "09:05"})
	if err != nil {
		t.Fatal(err)
	}
	slots, err := s.Slots(ctx, room.ID, time.Now().UTC().AddDate(0, 0, 2))
	if err != nil || len(slots) != 2 {
		t.Fatalf("slots=%v err=%v", slots, err)
	}
	return room, slots
}

func TestSubscriptionReleaseAndReplay(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	room, slots := subscriptionSlots(t, s)
	slot := slots[0]
	req := domain.BookingRequest{SlotID: slot.ID}
	booked, err := s.CreateBooking(ctx, domain.AdminID, req)
	if err != nil {
		t.Fatal(err)
	}
	signup := func(user string, cap *int) domain.Subscription {
		t.Helper()
		sub, err := s.Subscribe(ctx, user, slot.Start, domain.RoomFilter{MinCapacity: cap})
		if err != nil {
			t.Fatal(err)
		}
		return sub
	}
	checkNotices := func(user string, want int) []domain.AvailabilityNotice {
		t.Helper()
		notices, err := s.Notifications(ctx, user)
		if err != nil || len(notices) != want {
			t.Fatalf("notices=%v want=%d err=%v", notices, want, err)
		}
		return notices
	}
	sub := signup(domain.UserID, nil)
	if sub.NotifiedAt != nil || signup(domain.UserID, nil).ID != sub.ID {
		t.Fatal("duplicate pending signup or spurious notification")
	}
	capacitySub := signup(domain.UserID, new(7))
	removed := signup(domain.AdminID, new(4))
	if err := s.Unsubscribe(ctx, domain.AdminID, sub.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Unsubscribe(ctx, domain.AdminID, removed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CancelBooking(ctx, domain.AdminID, booked.ID); err != nil {
		t.Fatal(err)
	}
	replacement, err := s.CreateBooking(ctx, domain.AdminID, req)
	if err != nil {
		t.Fatal(err)
	}
	release := []string{slot.ID, slot.ID}
	if err := s.NotifyReleasedSlots(ctx, release); err != nil {
		t.Fatal(err)
	}
	checkNotices(domain.UserID, 0) // The cancelled slot was already taken again.
	if _, err := s.Reschedule(ctx, domain.AdminID, replacement.ID, slot.ID, slots[1].ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.NotifyReleasedSlots(ctx, release); err != nil {
			t.Fatal(err)
		}
	}
	notice := checkNotices(domain.UserID, 1)[0]
	if notice.SubscriptionID != sub.ID || notice.SlotID != slot.ID || notice.RoomID != room.ID || !notice.Start.Equal(slot.Start) {
		t.Fatalf("unexpected notice %+v", notice)
	}
	retry := signup(domain.UserID, nil)
	if retry.ID != sub.ID || retry.NotifiedAt == nil || !retry.NotifiedAt.Equal(notice.CreatedAt) {
		t.Fatalf("retry changed delivered subscription: %+v", retry)
	}
	checkNotices(domain.AdminID, 0)
	if err := s.Unsubscribe(ctx, domain.UserID, sub.ID); err != nil {
		t.Fatal(err)
	}
	live, err := s.Subscriptions(ctx, domain.UserID)
	if err != nil || len(live) != 1 || live[0].ID != capacitySub.ID || live[0].NotifiedAt != nil {
		t.Fatalf("live=%v err=%v", live, err)
	}
	checkNotices(domain.UserID, 1)
}

func TestSubscriptionConcurrentWithRelease(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	_, slots := subscriptionSlots(t, s)
	slot := slots[0]
	booked, err := s.CreateBooking(ctx, domain.AdminID, domain.BookingRequest{SlotID: slot.ID})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	done := make(chan error, 2)
	go func() {
		<-start
		_, err := s.Subscribe(ctx, domain.UserID, slot.Start, domain.RoomFilter{})
		done <- err
	}()
	go func() {
		<-start
		_, err := s.CancelBooking(ctx, domain.AdminID, booked.ID)
		if err == nil {
			err = s.NotifyReleasedSlots(ctx, []string{slot.ID})
		}
		done <- err
	}()
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	notices, err := s.Notifications(ctx, domain.UserID)
	if err != nil || len(notices) != 1 || notices[0].SlotID != slot.ID {
		t.Fatalf("concurrent subscription and delivery: notices=%+v err=%v", notices, err)
	}
}
