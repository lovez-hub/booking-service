//go:build integration

package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"room-booking/services/booking/internal/domain"
)

func TestWeeklySeriesRechecksSelectedDates(t *testing.T) {
	f := newFixture(t)
	decode(t, f.call("POST", f.schedule, f.admin, f.scheduleBody()), 201, nil)
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(48*time.Hour + 9*time.Hour)
	next := start.AddDate(0, 0, 7)
	last := start.AddDate(0, 0, 14)
	input := map[string]any{"roomId": f.room, "start": start, "until": last.Format(time.DateOnly)}
	post := func(path string, key string) *httpResult {
		raw, err := json.Marshal(input)
		if err != nil {
			panic(err)
		}
		headers := http.Header{}
		if key != "" {
			headers.Set("Idempotency-Key", key)
		}
		return f.callWithHeaders("POST", "/booking-series/"+path, f.user, string(raw), headers)
	}
	var preview struct{ Occurrences []domain.SeriesOccurrence }
	decode(t, post("preview", ""), 200, &preview)
	if len(preview.Occurrences) != 3 {
		t.Fatalf("preview = %+v", preview)
	}
	for i, occ := range preview.Occurrences {
		if occ.Status != "available" || occ.SlotID == "" || !occ.Start.Equal(start.AddDate(0, 0, 7*i)) {
			t.Fatalf("occurrence = %+v", occ)
		}
	}
	// Another booking wins a date after the organizer has viewed the preview.
	readBooking(t, f.call("POST", "/bookings/create", f.user, fmt.Sprintf(`{"slotId":%q}`, preview.Occurrences[1].SlotID)), 201)
	decode(t, post("preview", ""), 200, &preview)
	if preview.Occurrences[1].Status != "occupied" {
		t.Fatal("preview hid an existing conflict")
	}
	input["selectedStarts"] = []time.Time{last, next}
	checkError(t, post("confirm", ""), 400, "INVALID_REQUEST")
	var saved domain.SeriesResult
	for _, response := range concurrent(func() *httpResult { return post("confirm", "weekly-demo") }) {
		var wire struct{ Series domain.SeriesResult }
		decode(t, response, 201, &wire)
		items := wire.Series.Occurrences
		if len(items) != 2 || items[0].Status != "occupied" || items[1].Status != "booked" || items[1].BookingID == "" || wire.Series.ID == "" {
			t.Fatalf("confirmation = %+v", wire)
		}
		if saved.ID != "" && (saved.ID != wire.Series.ID || saved.Occurrences[1].BookingID != items[1].BookingID) {
			t.Fatal("concurrent confirmation duplicated a series")
		}
		saved = wire.Series
	}
	var seriesID string
	if err := f.pool.QueryRow(t.Context(), "SELECT series_id FROM bookings WHERE id=$1", saved.Occurrences[1].BookingID).Scan(&seriesID); err != nil || seriesID != saved.ID {
		t.Fatalf("series membership: %q, %v", seriesID, err)
	}
	input["selectedStarts"] = []time.Time{start}
	checkError(t, post("confirm", "weekly-demo"), 409, "IDEMPOTENCY_CONFLICT")
	input["selectedStarts"] = []time.Time{last, last}
	checkError(t, post("confirm", "other"), 400, "INVALID_REQUEST")
	decode(t, post("preview", ""), 200, &preview)
	if preview.Occurrences[0].Status != "available" {
		t.Fatal("unselected occurrence was booked")
	}
	input["until"] = start.AddDate(0, 0, 7*26).Format(time.DateOnly)
	checkError(t, post("preview", ""), 400, "INVALID_REQUEST")
}

func TestCheckInDuringActiveSlotOnly(t *testing.T) {
	f := newFixture(t)
	other := uuid.NewString()
	if _, err := f.pool.Exec(t.Context(), "INSERT INTO users(id,email,role) VALUES($1,'colleague@example.test','user')", other); err != nil {
		t.Fatal(err)
	}
	makeBooking := func(start time.Time, user string) string {
		t.Helper()
		var id string
		err := f.pool.QueryRow(t.Context(), `WITH slot AS (INSERT INTO slots(room_id,starts_at,ends_at)
			VALUES ($1,$2::timestamptz,$2::timestamptz+interval '30 minutes') RETURNING id)
			INSERT INTO bookings(slot_id,user_id) SELECT id,$3 FROM slot RETURNING id`, f.room, start, user).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	now := time.Now().UTC()
	current := makeBooking(now.Add(-10*time.Minute), domain.UserID)
	check := func(id, token string) *httpResult { return f.call("POST", "/bookings/"+id+"/check-in", token, "") }
	checkError(t, check(current, f.admin), 403, "FORBIDDEN")
	checkError(t, check(makeBooking(now.Add(-2*time.Hour), domain.UserID), f.user), 409, "CHECK_IN_UNAVAILABLE")
	checkError(t, check(makeBooking(now.Add(2*time.Hour), domain.UserID), f.user), 409, "CHECK_IN_UNAVAILABLE")
	checkError(t, check(makeBooking(now.Add(-time.Minute), other), f.user), 403, "FORBIDDEN")
	var first time.Time
	for _, rec := range concurrent(func() *httpResult { return check(current, f.user) }) {
		var result struct {
			Booking struct{ CheckedInAt time.Time }
		}
		decode(t, rec, 200, &result)
		at := result.Booking.CheckedInAt
		if at.IsZero() || (!first.IsZero() && !first.Equal(at)) {
			t.Fatalf("inconsistent check-in time: %s vs %s", at, first)
		}
		first = at
	}
	var events int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM booking_outbox WHERE booking_id=$1", current).Scan(&events); err != nil || events != 2 {
		t.Fatalf("expected creation + one check-in: got %d, %v", events, err)
	}
	decode(t, f.call("POST", "/bookings/"+current+"/cancel", f.user, ""), 200, nil)
	checkError(t, check(current, f.user), 409, "CHECK_IN_UNAVAILABLE")
}
