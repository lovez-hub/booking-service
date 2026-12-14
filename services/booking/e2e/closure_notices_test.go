//go:build integration

package e2e_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/dto"
)

func closureOwner(t *testing.T, f fixture, email string) (string, string) {
	t.Helper()
	credentials := fmt.Sprintf(`{"email":%q,"password":%q,"role":"user"}`, email, uuid.NewString())
	var registered struct{ User struct{ ID string } }
	decode(t, f.call("POST", "/register", "", credentials), 201, &registered)
	var session struct{ Token string }
	decode(t, f.call("POST", "/login", "", credentials), 200, &session)
	return registered.User.ID, session.Token
}

func personalBookings(t *testing.T, f fixture, token string) map[string]dto.PersonalBookingDetails {
	t.Helper()
	var response struct{ Bookings []dto.PersonalBookingDetails }
	decode(t, f.call("GET", "/bookings/my?includeOngoing=true", token, ""), 200, &response)
	bookings := make(map[string]dto.PersonalBookingDetails, len(response.Bookings))
	for _, booking := range response.Bookings {
		if booking.Closures == nil {
			t.Fatalf("booking %s is missing its closures array", booking.ID)
		}
		bookings[booking.ID] = booking
	}
	return bookings
}

func TestClosureQueuesOneNoticePerAffectedRegisteredBooking(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	const email = "owner@example.test"
	_, owner := closureOwner(t, f, email)
	const colleagueEmail = "colleague@example.test"
	_, colleague := closureOwner(t, f, colleagueEmail)
	if _, err := f.pool.Exec(ctx, "UPDATE rooms SET building='West Wing', building_key='west wing', equipment=ARRAY['board','screen'] WHERE id=$1", f.room); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly)
	decode(t, f.call("POST", f.schedule, f.admin, strings.Replace(f.scheduleBody(), "10:00", "12:30", 1)), 201, nil)
	slots := readSlots(t, f.call("GET", f.slots+day, f.user, ""))
	if len(slots) != 7 {
		t.Fatal(slots)
	}
	reserve := func(index int, token string) booking {
		t.Helper()
		return readBooking(t, f.call("POST", "/bookings/create", token, fmt.Sprintf(`{"slotId":%q}`, slots[index].ID)), 201)
	}
	before, first, second := reserve(0, owner), reserve(1, owner), reserve(2, owner)
	cancelled, dummy, third, after := reserve(3, owner), reserve(4, f.user), reserve(5, colleague), reserve(6, owner)
	decode(t, f.call("POST", "/bookings/"+cancelled.ID+"/cancel", owner, ""), 200, nil)
	path := "/rooms/" + f.room + "/closures"
	begin, end := slots[0].End, slots[6].Start
	const reason = "Replace wiring"
	post := func() *httpResult {
		return f.callWithHeaders("POST", path, f.admin, repairBody(begin, end, reason),
			http.Header{"Idempotency-Key": {"closure-notice-test"}})
	}
	var created struct{ Closure domain.Closure }
	for _, result := range concurrent(post) {
		decode(t, result, 201, &created)
	}
	rows, err := f.pool.Query(ctx, `SELECT event_id,booking_id,recipient_email,room_id,room_name,slot_start,slot_end,closure_start,closure_end,reason
		FROM closure_outbox WHERE closure_id=$1 ORDER BY slot_start`, created.Closure.ID)
	if err != nil {
		t.Fatal(err)
	}
	type notice struct {
		ID, Booking, Recipient, Room, Name string
		SlotStart, SlotEnd, Begin, End     time.Time
		Reason                             string
	}
	notices, err := pgx.CollectRows(rows, pgx.RowToStructByPos[notice])
	if err != nil || len(notices) != 3 {
		t.Fatalf("got %d queued notices: %v", len(notices), err)
	}
	for i, want := range []struct {
		booking booking
		slot    slot
		email   string
	}{{first, slots[1], email}, {second, slots[2], email}, {third, slots[5], colleagueEmail}} {
		n := notices[i]
		if _, err := uuid.Parse(n.ID); err != nil || n.Booking != want.booking.ID || n.Recipient != want.email || n.Room != f.room || n.Name != "Orion" ||
			!n.SlotStart.Equal(want.slot.Start) || !n.SlotEnd.Equal(want.slot.End) || !n.Begin.Equal(begin) || !n.End.Equal(end) || n.Reason != reason {
			t.Fatalf("incorrect notice for booking %s: %+v", want.booking.ID, n)
		}
	}
	if notices[0].ID == notices[1].ID {
		t.Fatal("two bookings shared an event ID")
	}
	// A lost HTTP response can be retried even after the relay removed its rows.
	if _, err := f.pool.Exec(ctx, "DELETE FROM closure_outbox WHERE closure_id=$1", created.Closure.ID); err != nil {
		t.Fatal(err)
	}
	decode(t, post(), 201, nil)
	decode(t, f.call("POST", path, f.admin, repairBody(begin, end, reason)), 201, nil)
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM closure_outbox WHERE closure_id=$1", created.Closure.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("successful replay queued %d additional notices: %v", count, err)
	}

	all := personalBookings(t, f, owner)
	if len(all) != 5 {
		t.Fatalf("owner received %d bookings", len(all))
	}
	for _, b := range []booking{first, second} {
		item := all[b.ID]
		if len(item.Closures) != 1 || item.Closures[0].ID != created.Closure.ID || item.Closures[0].Reason != reason ||
			!item.Closures[0].Start.Equal(begin) || !item.Closures[0].End.Equal(end) || item.AlternativesURL == "" {
			t.Fatalf("invalid personal warning: %+v", item)
		}
		link, err := url.Parse(item.AlternativesURL)
		if err != nil || link.Path != "/rooms/search" || link.Query().Get("start") != item.Start.Format(time.RFC3339Nano) ||
			link.Query().Get("minCapacity") != "4" || link.Query().Get("building") != "West Wing" ||
			!slices.Equal(link.Query()["equipment"], []string{"board", "screen"}) {
			t.Fatalf("incorrect alternative search: %s", item.AlternativesURL)
		}
	}
	for _, b := range []booking{before, cancelled, after} {
		if item := all[b.ID]; item.ID != b.ID || len(item.Closures) != 0 || item.AlternativesURL != "" {
			t.Fatalf("unaffected booking: %+v", item)
		}
	}
	if mine := personalBookings(t, f, f.user); len(mine) != 1 || len(mine[dummy.ID].Closures) != 1 {
		t.Fatal("dummy owner did not receive exactly their own personal warning")
	}

	var overlap struct{ Closure domain.Closure }
	decode(t, f.call("POST", path, f.admin, repairBody(slots[1].Start.Add(time.Minute), slots[1].End, "Painting")), 201, &overlap)
	if got := personalBookings(t, f, owner)[first.ID].Closures; len(got) != 2 || got[0].ID != created.Closure.ID || got[1].ID != overlap.Closure.ID {
		t.Fatalf("wrong overlapping closures: %+v", got)
	}
	decode(t, f.call("DELETE", path+"/"+created.Closure.ID, f.admin, ""), 204, nil)
	all = personalBookings(t, f, owner)
	if len(all[first.ID].Closures) != 1 || all[first.ID].Closures[0].ID != overlap.Closure.ID || len(all[second.ID].Closures) != 0 || all[second.ID].AlternativesURL != "" {
		t.Fatal("reopening did not update current personal warnings")
	}
}

func TestClosureNoticesForOngoingMeetingAreAtomic(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	owner, token := closureOwner(t, f, "ongoing@example.test")
	now := time.Now().UTC().Truncate(time.Second)
	insert := func(start time.Time) string {
		t.Helper()
		var id string
		err := f.pool.QueryRow(ctx, `WITH s AS (
			INSERT INTO slots(room_id,starts_at,ends_at) VALUES ($1,$2,$3) RETURNING id)
			INSERT INTO bookings(slot_id,user_id) SELECT id,$4 FROM s RETURNING id`,
			f.room, start, start.Add(30*time.Minute), owner).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	insert(now.Add(-time.Hour))
	ongoing := insert(now.Add(-10 * time.Minute))
	begin, end := now.Add(-2*time.Hour), now.Add(5*time.Minute)
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "INSERT INTO room_closures(room_id,starts_at,ends_at,reason) VALUES ($1,$2,$3,'Repair')", f.room, begin, end); err != nil {
		t.Fatal(err)
	}
	var queued string
	if err := tx.QueryRow(ctx, "SELECT booking_id FROM closure_outbox").Scan(&queued); err != nil || queued != ongoing {
		t.Fatalf("closure and correct mail must be visible in the same transaction: %s %v", queued, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM closure_outbox) + (SELECT count(*) FROM room_closures)").Scan(&count); err != nil || count != 0 {
		t.Fatalf("rolled-back closure left data: %d %v", count, err)
	}
	var created struct{ Closure domain.Closure }
	decode(t, f.call("POST", "/rooms/"+f.room+"/closures", f.admin, repairBody(begin, end, "Repair")), 201, &created)
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM closure_outbox WHERE closure_id=$1", created.Closure.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one notice for the ongoing meeting: %d %v", count, err)
	}
	all := personalBookings(t, f, token)
	item := all[ongoing]
	if len(all) != 1 || len(item.Closures) != 1 || item.Closures[0].ID != created.Closure.ID || item.AlternativesURL != "" {
		t.Fatalf("ongoing meeting warning: %+v", item)
	}
	// Advance the persisted repair boundary into the past while the meeting continues.
	if _, err := f.pool.Exec(ctx, "UPDATE room_closures SET ends_at=$1 WHERE id=$2", now.Add(-time.Minute), created.Closure.ID); err != nil {
		t.Fatal(err)
	}
	if item := personalBookings(t, f, token)[ongoing]; item.ID != ongoing || len(item.Closures) > 0 {
		t.Fatalf("expired closure is still shown: %+v", item)
	}
}
