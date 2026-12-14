//go:build integration

package pg

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"room-booking/internal/events"
	"room-booking/internal/metrics"
	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/outbox"
)

func TestBookingOutboxRollbackAndRedelivery(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	room, err := s.CreateRoom(ctx, domain.RoomInput{Name: "Outbox"})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Minute).Add(24 * time.Hour)
	var slotID string
	if err := s.pool.QueryRow(ctx, `INSERT INTO slots (room_id, starts_at, ends_at)
		VALUES ($1, $2, $3) RETURNING id`, room.ID, start, start.Add(30*time.Minute)).Scan(&slotID); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("roll back booking")
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO bookings (slot_id, user_id) VALUES ($1, $2)", slotID, domain.UserID); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	peer := outbox.New(s.pool, func(context.Context, []events.BookingState) error {
		return errors.New("unexpected delivery by competing relay")
	})
	expectEmpty := func() {
		t.Helper()
		if n, err := peer.RunOnce(ctx); n != 0 || err != nil {
			t.Fatalf("expected no claimable events: %d, %v", n, err)
		}
	}
	expectEmpty()
	b, err := s.CreateBooking(ctx, domain.UserID, domain.BookingRequest{SlotID: slotID})
	if err != nil {
		t.Fatal(err)
	}
	var sent []events.BookingState
	lostAck := errors.New("broker accepted event but ACK was lost")
	relay := outbox.New(s.pool, func(ctx context.Context, batch []events.BookingState) error {
		if len(batch) != 1 {
			t.Fatalf("unexpected batch size %d", len(batch))
		}
		sent = append(sent, batch[0])
		if len(sent) == 1 {
			// Cancellation and an independent relay must progress during a broker call.
			for range 2 {
				if _, err := s.CancelBooking(ctx, domain.UserID, b.ID); err != nil {
					return err
				}
			}
			expectEmpty()
			return lostAck
		}
		return nil
	})
	if _, err := relay.RunOnce(ctx); !errors.Is(err, lostAck) {
		t.Fatalf("expected lost ACK: %v", err)
	}
	if _, err := s.pool.Exec(ctx, "UPDATE booking_outbox SET lease_until = '-infinity' WHERE event_id = $1", sent[0].EventID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if n, err := relay.RunOnce(ctx); n != 1 || err != nil {
			t.Fatalf("expected one delivered booking event: %d, %v", n, err)
		}
	}
	expectEmpty()
	if sent[0] != sent[1] || sent[0].EventID == sent[2].EventID ||
		sent[0].Status != "active" || sent[0].Revision != 1 || sent[2].Status != "cancelled" || sent[2].Revision != 2 {
		t.Fatalf("unexpected booking history: %+v", sent)
	}
	for _, e := range sent {
		if _, err := uuid.Parse(e.EventID); err != nil || e.SchemaVersion != events.SchemaVersion ||
			e.BookingID != b.ID || e.RoomID != room.ID || e.SlotID != slotID || !e.SlotStart.Equal(start) || e.SlotStart.Location() != time.UTC {
			t.Fatalf("invalid booking event: %+v", e)
		}
	}
}

func TestExpiredRelayCannotAcknowledgeAReplacementLease(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var eventID string
	if err := s.pool.QueryRow(ctx, `INSERT INTO booking_outbox (booking_id, room_id, slot_id, slot_start, status, revision)
		VALUES (gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), now(), 'active', 1) RETURNING event_id`).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	expire := func() {
		t.Helper()
		if _, err := s.pool.Exec(ctx, "UPDATE booking_outbox SET lease_until = '-infinity' WHERE event_id = $1", eventID); err != nil {
			t.Fatal(err)
		}
	}
	unavailable := errors.New("broker unavailable")
	replacement := outbox.New(s.pool, func(context.Context, []events.BookingState) error { return unavailable })
	slow := outbox.New(s.pool, func(ctx context.Context, _ []events.BookingState) error {
		expire()
		if _, err := replacement.RunOnce(ctx); !errors.Is(err, unavailable) {
			t.Fatalf("replacement relay failed to take expired lease: %v", err)
		}
		// Its Kafka call succeeded late, after another relay claimed this event.
		return nil
	})
	if n, err := slow.RunOnce(ctx); n != 0 || err == nil {
		t.Fatalf("stale publisher acknowledged another owner's event: %d, %v", n, err)
	}
	expire()
	retry := outbox.New(s.pool, func(_ context.Context, batch []events.BookingState) error {
		if len(batch) != 1 || batch[0].EventID != eventID {
			t.Fatalf("lost original event after lease replacement: %+v", batch)
		}
		return nil
	})
	if n, err := retry.RunOnce(ctx); n != 1 || err != nil {
		t.Fatalf("redelivery after expired lease: %d, %v", n, err)
	}
}

func TestOutboxMetricsIncludeLeasedEvents(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO booking_outbox (booking_id, room_id, slot_id, slot_start, status, revision, queued_at, lease_until)
		VALUES (gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), now(), 'active', 1, now() - interval '1 minute', now() + interval '30 seconds')`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	metrics.NewHandler(http.NotFoundHandler(), s.OutboxMetrics()).ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `room_booking_outbox_pending_events{queue="booking"} 1`+"\n") ||
		!strings.Contains(body, `room_booking_outbox_oldest_age_seconds{queue="closure"} 0`+"\n") {
		t.Fatal(body)
	}
	_, ageLine, ok := strings.Cut(body, `room_booking_outbox_oldest_age_seconds{queue="booking"} `)
	value, _, _ := strings.Cut(ageLine, "\n")
	age, err := strconv.ParseFloat(value, 64)
	if !ok || err != nil || age < 60 {
		t.Fatalf("oldest event age in seconds: %q", value)
	}
}

func TestMoveAndAttendanceSnapshots(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	room, err := s.CreateRoom(ctx, domain.RoomInput{Name: "Projection"})
	if err != nil {
		t.Fatal(err)
	}
	slots := [2]string{}
	for i := range slots {
		start := time.Now().UTC().Truncate(time.Hour).AddDate(0, 0, i+1)
		if err := s.pool.QueryRow(ctx, `INSERT INTO slots (room_id, starts_at, ends_at) VALUES ($1,$2,$3) RETURNING id`,
			room.ID, start, start.Add(30*time.Minute)).Scan(&slots[i]); err != nil {
			t.Fatal(err)
		}
	}
	booking, err := s.CreateBooking(ctx, domain.UserID, domain.BookingRequest{SlotID: slots[0]})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, "UPDATE bookings SET slot_id=$2 WHERE id=$1", booking.ID, slots[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, "UPDATE bookings SET checked_in_at=now() WHERE id=$1", booking.ID); err != nil {
		t.Fatal(err)
	}
	// A repeated check-in and an unrelated conference update produce no extra snapshot.
	if _, err := s.pool.Exec(ctx, "UPDATE bookings SET checked_in_at=checked_in_at, conference_link='https://example.test/meet' WHERE id=$1", booking.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CancelBooking(ctx, domain.UserID, booking.ID); err != nil {
		t.Fatal(err)
	}

	var states []events.BookingState
	relay := outbox.New(s.pool, func(_ context.Context, batch []events.BookingState) error {
		states = append(states, batch...)
		return nil
	})
	for {
		n, err := relay.RunOnce(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	if len(states) != 4 {
		t.Fatalf("got %d snapshots, want 4", len(states))
	}
	for i, state := range states {
		if state.BookingID != booking.ID || state.Revision != uint64(i+1) || state.SchemaVersion != events.SchemaVersion {
			t.Fatalf("incorrect booking history: %+v", states)
		}
	}
	if states[1].PreviousSlotID != slots[0] || states[1].SlotID != slots[1] ||
		states[2].CheckedInAt == nil || states[2].PreviousSlotID != "" || states[3].Status != "cancelled" {
		t.Fatalf("incorrect snapshots: %+v", states)
	}
}
