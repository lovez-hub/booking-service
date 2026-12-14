//go:build integration

package e2e_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"room-booking/services/booking/internal/domain"
)

func repairBody(start, end time.Time, reason string) string {
	return fmt.Sprintf(`{"start":%q,"end":%q,"reason":%q}`, start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano), reason)
}

func TestRoomClosureChangesAvailabilityAndReopensWaitlist(t *testing.T) {
	f := newFixture(t)
	schedule := strings.NewReplacer("09:00", "08:30", "10:00", "10:30").Replace(f.scheduleBody())
	decode(t, f.call("POST", f.schedule, f.admin, schedule), 201, nil)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 2).Format(time.DateOnly)
	daySlots := func() []slot { return readSlots(t, f.call("GET", f.slots+day, f.user, "")) }
	slots := daySlots()
	if len(slots) != 4 {
		t.Fatalf("got %d slots, want 4", len(slots))
	}
	reserve := func(id string) *httpResult {
		return f.call("POST", "/bookings/create", f.user, fmt.Sprintf(`{"slotId":%q}`, id))
	}
	active := readBooking(t, reserve(slots[1].ID), 201)
	if got := daySlots(); len(got) != 3 {
		t.Fatal(got)
	}
	f.requireCacheEntry(t, "slots:"+f.room+":")
	var destination struct{ Room struct{ ID string } }
	decode(t, f.call("POST", "/rooms/create", f.admin, `{"name":"Alternate","capacity":4}`), 201, &destination)
	destRoom := "/rooms/" + destination.Room.ID
	destSchedule := strings.NewReplacer(f.room, destination.Room.ID, "10:00", "09:30").Replace(f.scheduleBody())
	decode(t, f.call("POST", destRoom+"/schedule/create", f.admin, destSchedule), 201, nil)

	path := "/rooms/" + f.room + "/closures"
	body := repairBody(slots[1].Start, slots[3].Start, "Install projector")
	checkError(t, f.call("POST", path, f.user, body), 403, "FORBIDDEN")
	checkError(t, f.call("POST", path, f.admin, repairBody(slots[2].Start, slots[1].Start, "Invalid")), 400, "INVALID_REQUEST")
	var created, replay struct{ Closure domain.Closure }
	decode(t, f.call("POST", path, f.admin, body), 201, &created)
	decode(t, f.call("POST", path, f.admin, body), 201, &replay)
	if replay.Closure.ID == "" || replay.Closure != created.Closure {
		t.Fatal("repair retry did not return the same closure")
	}
	checkError(t, f.call("POST", path, f.admin, repairBody(slots[1].Start, slots[3].Start, "Different")), 409, "CLOSURE_CONFLICT")
	resource := path + "/" + created.Closure.ID
	var listed struct{ Closures []domain.Closure }
	decode(t, f.call("GET", path, f.admin, ""), 200, &listed)
	if len(listed.Closures) != 1 || listed.Closures[0].ID != created.Closure.ID {
		t.Fatal("closure is not listed")
	}
	checkError(t, f.call("GET", resource+"/bookings", f.user, ""), 403, "FORBIDDEN")
	checkError(t, f.call("DELETE", resource, f.user, ""), 403, "FORBIDDEN")
	if got := daySlots(); len(got) != 2 || got[0].ID != slots[0].ID || got[1].ID != slots[3].ID {
		t.Fatalf("warm slot cache or repair interval boundaries are wrong: %+v", got)
	}
	checkError(t, reserve(slots[2].ID), 409, "ROOM_CLOSED")
	var affected struct {
		Bookings []struct{ BookingID, SlotID, AlternativesURL string }
	}
	decode(t, f.call("GET", resource+"/bookings", f.admin, ""), 200, &affected)
	if len(affected.Bookings) != 1 || affected.Bookings[0].BookingID != active.ID || affected.Bookings[0].SlotID != slots[1].ID {
		t.Fatalf("affected meetings: %+v", affected)
	}
	personal := personalBookings(t, f, f.user)[active.ID]
	if personal.AlternativesURL != affected.Bookings[0].AlternativesURL || len(personal.Closures) != 1 || personal.Closures[0].ID != created.Closure.ID {
		t.Fatalf("unexpected owner warning or alternative search: %+v", personal)
	}
	var alternatives struct{ Matches []struct{ Slot slot } }
	decode(t, f.call("GET", affected.Bookings[0].AlternativesURL, f.admin, ""), 200, &alternatives)
	if len(alternatives.Matches) != 1 || alternatives.Matches[0].Slot.RoomID != destination.Room.ID {
		t.Fatalf("wrong replacement suggestions: %+v", alternatives)
	}
	move := func(from, to string) *httpResult {
		body := fmt.Sprintf(`{"fromSlotId":%q,"slotId":%q}`, from, to)
		return f.call("POST", "/bookings/"+active.ID+"/reschedule", f.user, body)
	}
	checkError(t, move(active.SlotID, slots[2].ID), 409, "ROOM_CLOSED")
	decode(t, move(active.SlotID, alternatives.Matches[0].Slot.ID), 200, nil)
	decode(t, f.call("GET", resource+"/bookings", f.admin, ""), 200, &affected)
	if len(affected.Bookings) != 0 {
		t.Fatal("moved meeting still appears in the repair report")
	}
	personal = personalBookings(t, f, f.user)[active.ID]
	if personal.RoomID != destination.Room.ID || len(personal.Closures) != 0 || personal.AlternativesURL != "" {
		t.Fatalf("moved meeting still reports its old room closure: %+v", personal)
	}

	start := slots[2].Start.Format(time.RFC3339)
	q := url.Values{"start": {start}, "end": {slots[2].End.Format(time.RFC3339)}}
	decode(t, f.call("GET", "/rooms/alternatives?"+q.Encode(), f.user, ""), 200, &alternatives)
	if len(alternatives.Matches) != 0 {
		t.Fatal("alternative search returned a closed slot")
	}
	input := fmt.Sprintf(`{"roomId":%q,"start":%q,"until":%q,"selectedStarts":[%q]}`, f.room, start, day, start)
	var preview struct{ Occurrences []domain.SeriesOccurrence }
	decode(t, f.call("POST", "/booking-series/preview", f.user, input), 200, &preview)
	if len(preview.Occurrences) != 1 || preview.Occurrences[0].Status != "closed" {
		t.Fatalf("series preview: %+v", preview)
	}
	var confirmed struct{ Series domain.SeriesResult }
	decode(t, f.callWithHeaders("POST", "/booking-series/confirm", f.user, input, http.Header{"Idempotency-Key": {"repair-demo"}}), 201, &confirmed)
	if len(confirmed.Series.Occurrences) != 1 || confirmed.Series.Occurrences[0].Status != "closed" || confirmed.Series.Occurrences[0].BookingID != "" {
		t.Fatalf("series confirmation: %+v", confirmed)
	}
	var sub struct{ Subscription domain.Subscription }
	decode(t, f.call("POST", "/subscriptions", f.user, fmt.Sprintf(`{"start":%q}`, start)), 201, &sub)
	if sub.Subscription.NotifiedAt != nil {
		t.Fatal("signup suggested a closed slot")
	}
	// Partial overlap still blocks a half-hour slot after the first closure ends.
	var overlap struct{ Closure domain.Closure }
	decode(t, f.call("POST", path, f.admin, repairBody(slots[2].Start.Add(time.Minute), slots[2].End.Add(-time.Minute), "Replace wiring")), 201, &overlap)
	decode(t, f.call("DELETE", resource, f.admin, ""), 204, nil)
	var inbox struct{ Notifications []domain.AvailabilityNotice }
	decode(t, f.call("GET", "/notifications", f.user, ""), 200, &inbox)
	if len(inbox.Notifications) != 0 {
		t.Fatal("removing one overlapping closure notified before the room reopened")
	}
	for range 2 {
		decode(t, f.call("DELETE", path+"/"+overlap.Closure.ID, f.admin, ""), 204, nil)
	}
	decode(t, f.call("GET", "/notifications", f.user, ""), 200, &inbox)
	if len(inbox.Notifications) != 1 || inbox.Notifications[0].SlotID != slots[2].ID || inbox.Notifications[0].SubscriptionID != sub.Subscription.ID {
		t.Fatalf("reopening did not notify the subscriber exactly once: %+v", inbox)
	}
	if got := daySlots(); len(got) != 4 {
		t.Fatalf("cache still reflects closed slots: %v", got)
	}
	decode(t, reserve(slots[2].ID), 201, nil)
}

func TestRoomClosureSerializesWithCreate(t *testing.T) {
	for _, order := range []string{"closure-first", "booking-first"} {
		t.Run(order, func(t *testing.T) {
			f := newFixture(t)
			decode(t, f.call("POST", f.schedule, f.admin, f.scheduleBody()), 201, nil)
			day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 2).Format(time.DateOnly)
			slot := readSlots(t, f.call("GET", f.slots+day, f.user, ""))[0]
			path := "/rooms/" + f.room + "/closures"
			closeRoom := func() *httpResult {
				return f.call("POST", path, f.admin, repairBody(slot.Start, slot.End, "Repair"))
			}
			book := func() *httpResult {
				return f.call("POST", "/bookings/create", f.user, fmt.Sprintf(`{"slotId":%q}`, slot.ID))
			}
			// Queue both real HTTP writes behind a third transaction so that each
			// serialization order is exercised without assumptions about scheduling.
			ctx := t.Context()
			gate, err := f.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = gate.Rollback(ctx) }()
			if _, err := gate.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('room-closures:' || $1::text,0))", f.room); err != nil {
				t.Fatal(err)
			}
			queue := func(call func() *httpResult, n int) <-chan *httpResult {
				t.Helper()
				result := make(chan *httpResult, 1)
				go func() { result <- call() }()
				deadline := time.Now().Add(4 * time.Second)
				for time.Now().Before(deadline) {
					var waiting int
					err := gate.QueryRow(ctx, `SELECT count(*) FROM pg_locks waiter JOIN pg_locks holder
						USING (locktype,database,classid,objid,objsubid)
						WHERE holder.locktype='advisory' AND holder.pid=pg_backend_pid()
						AND holder.granted AND NOT waiter.granted`).Scan(&waiting)
					if err != nil {
						t.Fatal(err)
					}
					if waiting == n {
						return result
					}
					time.Sleep(5 * time.Millisecond)
				}
				t.Fatalf("expected %d operations waiting for the room lock", n)
				return nil
			}
			var closed, booked <-chan *httpResult
			if order == "closure-first" {
				closed, booked = queue(closeRoom, 1), queue(book, 2)
			} else {
				booked, closed = queue(book, 1), queue(closeRoom, 2)
			}
			if err := gate.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			var result struct{ Closure domain.Closure }
			decode(t, <-closed, 201, &result)
			var affected struct{ Bookings []domain.AffectedBooking }
			decode(t, f.call("GET", path+"/"+result.Closure.ID+"/bookings", f.admin, ""), 200, &affected)
			if order == "closure-first" {
				checkError(t, <-booked, 409, "ROOM_CLOSED")
				if len(affected.Bookings) != 0 {
					t.Fatal("closure lost the race")
				}
			} else {
				original := readBooking(t, <-booked, 201)
				if len(affected.Bookings) != 1 || affected.Bookings[0].BookingID != original.ID {
					t.Fatalf("winning booking was omitted from affected bookings: %+v", affected)
				}
			}
		})
	}
}

func TestClosureRequestReplayAfterReopening(t *testing.T) {
	f := newFixture(t)
	decode(t, f.call("POST", f.schedule, f.admin, f.scheduleBody()), 201, nil)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 2).Format(time.DateOnly)
	target := readSlots(t, f.call("GET", f.slots+day, f.user, ""))[0]
	body := repairBody(target.Start, target.End, "Repair")
	path := "/rooms/" + f.room + "/closures"
	const key = "closure-from-console"
	post := func(route, token, body, key string) *httpResult {
		return f.callWithHeaders("POST", route, token, body, http.Header{"Idempotency-Key": {key}})
	}
	var saved struct{ Closure domain.Closure }
	var original string
	for _, response := range concurrent(func() *httpResult { return post(path, f.admin, body, key) }) {
		decode(t, response, 201, &saved)
		if original != "" && original != string(response.body) {
			t.Fatal("concurrent first uses returned different closures")
		}
		original = string(response.body)
	}
	decode(t, f.call("DELETE", path+"/"+saved.Closure.ID, f.admin, ""), 204, nil)
	checkError(t, post(path, f.admin, repairBody(target.Start, target.End, "Different"), key), 409, "IDEMPOTENCY_CONFLICT")
	checkError(t, post(path, f.admin, repairBody(target.Start.Add(time.Minute), target.End, "Repair"), key), 409, "IDEMPOTENCY_CONFLICT")
	var room struct{ Room struct{ ID string } }
	decode(t, f.call("POST", "/rooms/create", f.admin, `{"name":"Another room"}`), 201, &room)
	otherPath := "/rooms/" + room.Room.ID + "/closures"
	checkError(t, post(otherPath, f.admin, body, key), 409, "IDEMPOTENCY_CONFLICT")
	retry := post(path, f.admin, body, key)
	decode(t, retry, 201, nil)
	if original != string(retry.body) {
		t.Fatal("replay did not return the initial representation")
	}
	// The retry must not reactivate the room closure.
	decode(t, f.call("POST", "/bookings/create", f.user, fmt.Sprintf(`{"slotId":%q}`, target.ID)), 201, nil)

	// A colleague can reuse the same client-generated token for a different room.
	var colleague struct{ Token string }
	credentials := fmt.Sprintf(`{"email":"second-admin@example.test","password":%q,"role":"admin"}`, uuid.NewString())
	decode(t, f.call("POST", "/register", "", credentials), 201, nil)
	decode(t, f.call("POST", "/login", "", credentials), 200, &colleague)
	decode(t, post(otherPath, colleague.Token, body, key), 201, nil)

	// A committed snapshot remains valid when the original interval is in the past.
	// Seed a historical snapshot to exercise expiry without depending on wall-clock sleeps.
	start := target.Start.AddDate(0, 0, -7)
	end := target.End.AddDate(0, 0, -7)
	const oldKey = "past-closure"
	_, err := f.pool.Exec(t.Context(), `INSERT INTO room_closure_requests
		(admin_id, request_key, closure_id, room_id, starts_at, ends_at, reason)
		VALUES ($1,$2,gen_random_uuid(),$3,$4,$5,'Old repair')`, domain.AdminID, oldKey, f.room, start, end)
	if err != nil {
		t.Fatal(err)
	}
	expiredBody := repairBody(start, end, "Old repair")
	decode(t, post(path, f.admin, expiredBody, oldKey), 201, &saved)
	if !saved.Closure.Start.Equal(start) || !saved.Closure.End.Equal(end) || saved.Closure.Reason != "Old repair" {
		t.Fatal("did not replay the expired snapshot")
	}
	checkError(t, post(path, f.admin, expiredBody, "new-key"), 400, "INVALID_REQUEST")
	decode(t, post(path, f.admin, body, "new-key"), 201, nil)
}
