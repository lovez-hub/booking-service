//go:build integration

package pg

import (
	"context"
	"errors"
	"testing"

	"room-booking/internal/events"
	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/outbox"
)

func TestClosureRelayRetriesLostAcknowledgement(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	room, slots := subscriptionSlots(t, s)
	slot := slots[0]
	user, err := s.CreateUser(ctx, "closure-owner@example.test", "user", []byte("test password hash"))
	if err != nil {
		t.Fatal(err)
	}
	booking, err := s.CreateBooking(ctx, user.ID, domain.BookingRequest{SlotID: slot.ID})
	if err != nil {
		t.Fatal(err)
	}
	closure, err := s.CloseRoom(ctx, domain.AdminID, "repair", domain.Closure{RoomID: room.ID, Start: slot.Start, End: slot.End, Reason: "Ремонт"})
	if err != nil {
		t.Fatal(err)
	}
	var published []events.BookingAffectedByClosure
	lost := errors.New("broker acknowledgement lost")
	relay := outbox.NewClosures(s.pool, func(_ context.Context, batch []events.BookingAffectedByClosure) error {
		if len(batch) != 1 {
			t.Fatalf("unexpected batch size %d", len(batch))
		}
		published = append(published, batch[0])
		if len(published) == 1 {
			return lost
		}
		return nil
	})
	if _, err := relay.RunOnce(ctx); !errors.Is(err, lost) {
		t.Fatalf("first attempt: %v", err)
	}
	if _, err := s.pool.Exec(ctx, "UPDATE closure_outbox SET lease_until='-infinity'"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{1, 0} {
		if n, err := relay.RunOnce(ctx); err != nil || n != want {
			t.Fatalf("publish %d want %d: %v", n, want, err)
		}
	}
	e := published[0]
	if e != published[1] || e.EventID == "" || e.BookingID != booking.ID || e.ClosureID != closure.ID ||
		e.RecipientEmail != user.Email || e.RoomName != room.Name || e.Reason != closure.Reason ||
		!e.SlotStart.Equal(slot.Start) || !e.ClosureEnd.Equal(closure.End) {
		t.Fatal("closure replay lost its identity or captured meeting details")
	}
}
