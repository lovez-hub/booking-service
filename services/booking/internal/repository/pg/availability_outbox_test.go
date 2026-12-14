//go:build integration

package pg

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"room-booking/internal/events"
	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/outbox"
	"room-booking/services/booking/migrations"
)

func TestAvailabilityOutboxPublishesFirstMatchAndRetriesLostAck(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	room, slots := subscriptionSlots(t, s)
	first, second := slots[0], slots[1]
	b, err := s.CreateBooking(ctx, domain.AdminID, domain.BookingRequest{SlotID: second.ID})
	if err != nil {
		t.Fatal(err)
	}
	immediate, err := s.Subscribe(ctx, domain.UserID, first.Start, domain.RoomFilter{})
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := s.Subscribe(ctx, domain.UserID, second.Start, domain.RoomFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var published []events.AvailabilityMatched
	lostAck := errors.New("broker acknowledgement lost")
	relay := outbox.NewAvailability(s.pool, func(_ context.Context, batch []events.AvailabilityMatched) error {
		if len(batch) != 1 {
			t.Fatalf("batch size %d, want 1", len(batch))
		}
		published = append(published, batch[0])
		if len(published) == 1 {
			return lostAck
		}
		return nil
	})
	if _, err := relay.RunOnce(ctx); !errors.Is(err, lostAck) {
		t.Fatalf("lost acknowledgement: %v", err)
	}
	if _, err := s.pool.Exec(ctx, "UPDATE availability_outbox SET lease_until='-infinity'"); err != nil {
		t.Fatal(err)
	}
	checkBatch := func(want int) {
		t.Helper()
		if n, err := relay.RunOnce(ctx); err != nil || n != want {
			t.Fatalf("published %d, want %d: %v", n, want, err)
		}
	}
	checkBatch(1)
	if published[0] != published[1] {
		t.Fatal("retry changed the event")
	}
	if _, err := s.CancelBooking(ctx, domain.AdminID, b.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.NotifyReleasedSlots(ctx, []string{second.ID}); err != nil {
			t.Fatal(err)
		}
	}
	checkBatch(1)
	checkBatch(0)
	if published[0].EventID == published[2].EventID || published[0].EventID == "" || published[2].EventID == "" {
		t.Fatal("expected a unique event per match")
	}
	for _, delivery := range []struct {
		event events.AvailabilityMatched
		sub   domain.Subscription
		slot  domain.Slot
	}{{published[0], immediate, first}, {published[2], waiting, second}} {
		e := delivery.event
		if e.SubscriptionID != delivery.sub.ID || e.SlotID != delivery.slot.ID || e.RoomID != room.ID || e.RoomName != room.Name ||
			e.RecipientEmail != "user@example.test" || e.SchemaVersion != 1 || !e.SlotStart.Equal(delivery.slot.Start) || e.SlotStart.Location() != time.UTC {
			t.Error("event did not capture the matched subscription, slot, room and recipient")
		}
	}
}

func TestRolledBackAvailabilityMatchDoesNotPublish(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	_, slots := subscriptionSlots(t, s)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "INSERT INTO room_subscriptions (user_id, starts_at) VALUES ($1, $2)", domain.UserID, slots[0].Start); err != nil {
		t.Fatal(err)
	}
	if err := matchSubscriptions(ctx, tx, []time.Time{slots[0].Start}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM availability_outbox").Scan(&n); err != nil || n != 1 {
		t.Fatalf("match must enqueue inside transaction: %d, %v", n, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM availability_outbox").Scan(&n); err != nil || n != 0 {
		t.Fatalf("uncommitted event survived rollback: %d, %v", n, err)
	}
}

func TestAvailabilityUpgradeKeepsPreviousMatchesInHistory(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if _, err := s.pool.Exec(ctx, "CREATE TABLE schema_migrations (version integer PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	// Set up an installation immediately before the mail outbox was introduced.
	for _, file := range files {
		prefix, _, _ := strings.Cut(file.Name(), "_")
		version, err := strconv.Atoi(prefix)
		if err != nil {
			t.Fatal(err)
		}
		if version >= 13 {
			break
		}
		ddl, err := migrations.Files.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.pool.Exec(ctx, string(ddl)); err != nil {
			t.Fatal(err)
		}
		if _, err = s.pool.Exec(ctx, "INSERT INTO schema_migrations VALUES ($1)", version); err != nil {
			t.Fatal(err)
		}
	}
	var oldID string
	if err := s.pool.QueryRow(ctx, `WITH room AS (
		INSERT INTO rooms (name) VALUES ('Old room') RETURNING id
	), slot AS (
		INSERT INTO slots (room_id, starts_at, ends_at) SELECT id, now()+interval '1 day', now()+interval '1 day 30 minutes' FROM room
		RETURNING id, starts_at
	) INSERT INTO room_subscriptions (user_id, starts_at, matched_slot_id, notified_at)
		SELECT $1, starts_at, id, now() FROM slot RETURNING id`, domain.UserID).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	notices, err := s.Notifications(ctx, domain.UserID)
	if err != nil || len(notices) != 1 || notices[0].SubscriptionID != oldID {
		t.Fatalf("previous match disappeared after upgrade: %v, %v", notices, err)
	}
	var count int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM availability_outbox").Scan(&count); err != nil || count != 0 {
		t.Fatalf("upgrade enqueued %d messages for old matches: %v", count, err)
	}
}
