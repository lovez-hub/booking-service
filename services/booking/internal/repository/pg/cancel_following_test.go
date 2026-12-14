//go:build integration

package pg

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"room-booking/services/booking/internal/domain"
)

func TestCancelFollowingMatchesConfirmedFutureMembers(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	room, err := s.CreateRoom(ctx, domain.RoomInput{Name: "Recurring"})
	if err != nil {
		t.Fatal(err)
	}
	var series string
	if err := s.pool.QueryRow(ctx, `INSERT INTO booking_series(user_id,request_key,request)
		VALUES($1,'recurring','{}') RETURNING id`, domain.UserID).Scan(&series); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Hour)
	add := func(weeks int, seriesID any) string {
		t.Helper()
		var id string
		err := s.pool.QueryRow(ctx, `WITH slot AS (INSERT INTO slots(room_id,starts_at,ends_at)
			VALUES ($1,$2,$2::timestamptz+interval '30 minutes') RETURNING id)
			INSERT INTO bookings(slot_id,user_id,series_id) SELECT id,$3,$4 FROM slot RETURNING id`,
			room.ID, start.AddDate(0, 0, weeks*7), domain.UserID, seriesID).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	past, earlier, anchor := add(-1, series), add(1, series), add(2, series)
	next, last, separate := add(3, series), add(4, series), add(5, nil)
	moved := add(6, series)
	preview, err := s.PreviewCancelFollowing(ctx, domain.UserID, anchor)
	want := []string{anchor, next, last, moved}
	slices.Sort(want)
	if err != nil || !slices.Equal(preview, want) {
		t.Fatalf("preview = %v, %v; want %v", preview, err, want)
	}
	for _, tc := range []struct {
		who, id string
		want    error
	}{
		{domain.AdminID, anchor, domain.ErrForbidden},
		{domain.UserID, uuid.NewString(), domain.ErrBookingNotFound},
		{domain.UserID, separate, domain.ErrInvalidRequest},
		{domain.UserID, past, domain.ErrSeriesChanged},
	} {
		if _, err := s.PreviewCancelFollowing(ctx, tc.who, tc.id); !errors.Is(err, tc.want) {
			t.Fatalf("preview %s: %v, want %v", tc.id, err, tc.want)
		}
		if _, err := s.CancelFollowing(ctx, tc.who, tc.id, []string{tc.id}); !errors.Is(err, tc.want) {
			t.Fatalf("confirm %s: %v, want %v", tc.id, err, tc.want)
		}
	}
	// One future member has moved before the cutoff while its write is still uncommitted.
	// Confirmation must re-evaluate membership after the mover releases its booking lock.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `WITH target AS (INSERT INTO slots(room_id,starts_at,ends_at)
		VALUES($1, $2, $2::timestamptz+interval '30 minutes') RETURNING id)
		UPDATE bookings SET slot_id=target.id FROM target WHERE bookings.id=$3`,
		room.ID, start.AddDate(0, 0, 10), moved); err != nil {
		t.Fatal(err)
	}
	confirmErr := make(chan error, 1)
	go func() {
		_, err := s.CancelFollowing(ctx, domain.UserID, anchor, want)
		confirmErr <- err
	}()
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-confirmErr; !errors.Is(err, domain.ErrSeriesChanged) {
		t.Fatalf("confirmation after rescheduling: %v", err)
	}
	preview, err = s.PreviewCancelFollowing(ctx, domain.UserID, anchor)
	want = []string{anchor, next, last}
	slices.Sort(want)
	if err != nil || !slices.Equal(preview, want) {
		t.Fatalf("preview after moving a member = %v, %v; want %v", preview, err, want)
	}
	if _, err := s.CancelBooking(ctx, domain.UserID, next); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CancelFollowing(ctx, domain.UserID, anchor, preview); !errors.Is(err, domain.ErrSeriesChanged) {
		t.Fatalf("stale confirmation: %v", err)
	}
	preview, err = s.PreviewCancelFollowing(ctx, domain.UserID, anchor)
	want = []string{anchor, last}
	slices.Sort(want)
	if err != nil || !slices.Equal(preview, want) {
		t.Fatalf("fresh preview = %v, %v; want %v", preview, err, want)
	}

	// Concurrent retries should have precisely one writer and one successful no-op.
	type outcome struct {
		count int
		err   error
	}
	results := make(chan outcome, 2)
	for range 2 {
		go func() {
			n, err := s.CancelFollowing(ctx, domain.UserID, anchor, preview)
			results <- outcome{n, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || min(a.count, b.count) != 0 || max(a.count, b.count) != 2 {
		t.Fatalf("concurrent confirmations: %+v %+v", a, b)
	}
	for _, booking := range []string{past, earlier, separate, next, anchor, last} {
		var status string
		var revision, events int
		err = s.pool.QueryRow(ctx, `SELECT status, state_revision, (SELECT count(*) FROM booking_outbox
			WHERE booking_id=bookings.id AND status='cancelled') FROM bookings WHERE id=$1`,
			booking).Scan(&status, &revision, &events)
		if err != nil {
			t.Fatal(err)
		}
		if booking == past || booking == earlier || booking == separate {
			if status != "active" || events != 0 || revision != 1 {
				t.Fatalf("unrelated booking %s changed: %s revision=%d events=%d", booking, status, revision, events)
			}
		} else if status != "cancelled" || events != 1 || revision != 2 {
			t.Fatalf("cancelled booking %s: %s revision=%d events=%d", booking, status, revision, events)
		}
	}
}
