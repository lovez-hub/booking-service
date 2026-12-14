//go:build integration

package e2e_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"room-booking/services/booking/internal/domain"
)

func TestPersonalCalendarReflectsMovesAndCancellations(t *testing.T) {
	f := newFixture(t)
	const path = "/bookings/my/calendar.ics"
	checkError(t, f.call("GET", path, "", ""), 401, "UNAUTHORIZED")
	checkError(t, f.call("GET", path, f.admin, ""), 403, "FORBIDDEN")
	calendar := func() string {
		t.Helper()
		rec := f.call("GET", path, f.user, "")
		decode(t, rec, 200, nil)
		if rec.header.Get("Content-Type") != "text/calendar; charset=utf-8" ||
			rec.header.Get("Content-Disposition") != `attachment; filename="room-bookings.ics"` ||
			rec.header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("unexpected calendar headers: %v", rec.header)
		}
		return string(rec.body)
	}
	if empty := calendar(); strings.Contains(empty, "BEGIN:VEVENT") || !strings.HasSuffix(empty, "END:VCALENDAR\r\n") {
		t.Fatalf("unexpected empty calendar: %q", empty)
	}
	now := time.Now().UTC().Truncate(time.Second)
	makeSlot := func(start time.Time) string {
		t.Helper()
		var id string
		if err := f.pool.QueryRow(t.Context(), "INSERT INTO slots (room_id, starts_at, ends_at) VALUES ($1,$2,$3) RETURNING id",
			f.room, start, start.Add(30*time.Minute)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	insert := func(slotID, userID string) string {
		t.Helper()
		var id string
		if err := f.pool.QueryRow(t.Context(), "INSERT INTO bookings(slot_id,user_id) VALUES ($1,$2) RETURNING id", slotID, userID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	other := uuid.NewString()
	if _, err := f.pool.Exec(t.Context(), "INSERT INTO users (id,email,role) VALUES ($1,'other@example.test','user')", other); err != nil {
		t.Fatal(err)
	}
	start := now.Add(48 * time.Hour)
	from, to := makeSlot(start), makeSlot(start.Add(time.Hour))
	booking := readBooking(t, f.call("POST", "/bookings/create", f.user, fmt.Sprintf(`{"slotId":%q}`, from)), 201)
	activeID := insert(makeSlot(now.Add(-15*time.Minute)), domain.UserID)
	expiredID := insert(makeSlot(now.Add(-time.Hour)), domain.UserID)
	otherID := insert(makeSlot(now.Add(2*time.Hour)), other)
	for _, tt := range []struct {
		query string
		ids   []string
	}{
		{"", []string{booking.ID}},
		{"?includeOngoing=false", []string{booking.ID}},
		{"?includeOngoing=true", []string{activeID, booking.ID}},
	} {
		var result struct{ Bookings []domain.BookingDetails }
		decode(t, f.call("GET", "/bookings/my"+tt.query, f.user, ""), 200, &result)
		if len(result.Bookings) != len(tt.ids) {
			t.Fatalf("personal listing %q: got %d bookings", tt.query, len(result.Bookings))
		}
		for i, item := range result.Bookings {
			if item.ID != tt.ids[i] || item.RoomID != f.room || item.RoomName != "Orion" || item.End.Sub(item.Start) != 30*time.Minute {
				t.Fatalf("incorrect personal listing entry: %+v", item)
			}
		}
	}
	for _, query := range []string{"includeOngoing=", "includeOngoing=yes", "includeOngoing=true&includeOngoing=false"} {
		checkError(t, f.call("GET", "/bookings/my?"+query, f.user, ""), 400, "INVALID_REQUEST")
	}
	event := func() string {
		t.Helper()
		all := calendar()
		if strings.Count(all, "BEGIN:VEVENT") != 2 || !strings.Contains(all, "UID:"+activeID+"@room-booking") ||
			strings.Contains(all, otherID) || strings.Contains(all, expiredID) {
			t.Fatal("calendar omitted an ongoing meeting or exposed another booking")
		}
		for _, part := range strings.Split(all, "BEGIN:VEVENT") {
			component, _, _ := strings.Cut(part, "END:VEVENT")
			if strings.Contains(component, "UID:"+booking.ID+"@room-booking") {
				return component
			}
		}
		t.Fatal("booking UID changed")
		return ""
	}
	checkEvent := func(start time.Time, revision int, status string) {
		t.Helper()
		wire := event()
		for _, want := range []string{"DTSTART:" + start.Format("20060102T150405Z"), fmt.Sprintf("SEQUENCE:%d", revision), "STATUS:" + status} {
			if !strings.Contains(wire, want+"\r\n") {
				t.Fatalf("missing %s in %q", want, wire)
			}
		}
	}
	checkEvent(start, 0, "CONFIRMED")
	payload := fmt.Sprintf(`{"fromSlotId":%q,"slotId":%q}`, from, to)
	decode(t, f.call("POST", "/bookings/"+booking.ID+"/reschedule", f.user, payload), 200, nil)
	checkEvent(start.Add(time.Hour), 1, "CONFIRMED")
	decode(t, f.call("POST", "/bookings/"+booking.ID+"/cancel", f.user, ""), 200, nil)
	checkEvent(start.Add(time.Hour), 2, "CANCELLED")
}
