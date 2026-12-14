//go:build integration

package e2e_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestConcurrentReschedulePreservesLosingBooking(t *testing.T) {
	f := newFixture(t)
	decode(t, f.call("POST", f.schedule, f.admin, f.scheduleBody()), 201, nil)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 2).Format(time.DateOnly)
	source := readSlots(t, f.call("GET", f.slots+day, f.user, ""))
	if len(source) != 2 {
		t.Fatalf("unexpected source slots: %v", source)
	}
	var room struct{ Room struct{ ID string } }
	decode(t, f.call("POST", "/rooms/create", f.admin, `{"name":"Target","capacity":8}`), 201, &room)
	targetRoom := "/rooms/" + room.Room.ID
	decode(t, f.call("POST", targetRoom+"/schedule/create", f.admin, strings.Replace(f.scheduleBody(), f.room, room.Room.ID, 1)), 201, nil)
	dest := readSlots(t, f.call("GET", targetRoom+"/slots/list?date="+day, f.user, ""))
	if len(dest) != 2 {
		t.Fatalf("unexpected destination slots: %v", dest)
	}

	var colleague struct{ Token string }
	creds := fmt.Sprintf(`{"email":"second@example.test","password":%q,"role":"user"}`, uuid.NewString())
	decode(t, f.call("POST", "/register", "", creds), 201, nil)
	decode(t, f.call("POST", "/login", "", creds), 200, &colleague)
	users := []string{f.user, colleague.Token}
	create := func(i int) *httpResult {
		payload := fmt.Sprintf(`{"slotId":%q,"createConferenceLink":true}`, source[i].ID)
		return f.callWithHeaders("POST", "/bookings/create", users[i], payload, http.Header{"Idempotency-Key": {"source"}})
	}
	created := []*httpResult{create(0), create(1)}
	original := []booking{readBooking(t, created[0], 201), readBooking(t, created[1], 201)}
	if _, err := f.pool.Exec(t.Context(), `UPDATE bookings SET conference_link='https://meet.example.test/' || id::text`); err != nil {
		t.Fatal(err)
	}
	// Warm the source and destination availability caches before moving.
	if got := readSlots(t, f.call("GET", f.slots+day, f.user, "")); len(got) != 0 {
		t.Fatal(got)
	}
	if got := readSlots(t, f.call("GET", targetRoom+"/slots/list?date="+day, f.user, "")); len(got) != 2 {
		t.Fatal(got)
	}

	move := func(bookingID, token, from, to string) *httpResult {
		return f.call("POST", "/bookings/"+bookingID+"/reschedule", token, fmt.Sprintf(`{"fromSlotId":%q,"slotId":%q}`, from, to))
	}
	checkError(t, move(original[0].ID, users[1], source[0].ID, dest[0].ID), 403, "FORBIDDEN")
	checkError(t, move(original[0].ID, f.admin, source[0].ID, dest[0].ID), 403, "FORBIDDEN")
	type result struct {
		i        int
		response *httpResult
	}
	start := make(chan struct{})
	done := make(chan result, 2)
	for i, b := range original {
		go func() {
			<-start
			done <- result{i, move(b.ID, users[i], source[i].ID, dest[0].ID)}
		}()
	}
	close(start)
	winner := -1
	for range 2 {
		got := <-done
		if got.response.code == 409 {
			checkError(t, got.response, 409, "SLOT_ALREADY_BOOKED")
			link := got.response.header.Get("Link")
			path, ok := strings.CutSuffix(link, `>; rel="alternate"`)
			if !ok || !strings.HasPrefix(path, "</rooms/alternatives?") {
				t.Fatalf("missing alternative search link: %q", link)
			}
			var nearby struct{ Matches []struct{ Slot slot } }
			decode(t, f.call("GET", path[1:], users[got.i], ""), 200, &nearby)
			if len(nearby.Matches) == 0 {
				t.Fatal("expected a free slot in the suggested window")
			}
			continue
		}
		var response struct {
			Booking struct{ ID, SlotID, ConferenceLink string }
		}
		decode(t, got.response, 200, &response)
		if winner != -1 || response.Booking.ID != original[got.i].ID || response.Booking.SlotID != dest[0].ID ||
			response.Booking.ConferenceLink != "https://meet.example.test/"+original[got.i].ID {
			t.Fatalf("invalid successful move: %+v", response)
		}
		winner = got.i
	}
	if winner < 0 {
		t.Fatal("no winning request")
	}
	loser := 1 - winner
	got := readSlots(t, f.call("GET", f.slots+day, f.user, ""))
	if len(got) != 1 || got[0].ID != source[winner].ID {
		t.Fatalf("source availability: %+v", got)
	}
	got = readSlots(t, f.call("GET", targetRoom+"/slots/list?date="+day, f.user, ""))
	if len(got) != 1 || got[0].ID != dest[1].ID {
		t.Fatalf("target availability: %+v", got)
	}
	var mine struct{ Bookings []booking }
	decode(t, f.call("GET", "/bookings/my", users[loser], ""), 200, &mine)
	if len(mine.Bookings) != 1 || mine.Bookings[0] != original[loser] {
		t.Fatalf("losing booking changed: %+v", mine)
	}
	decode(t, move(original[winner].ID, users[winner], source[winner].ID, dest[0].ID), 200, nil)
	checkError(t, move(original[winner].ID, users[winner], source[winner].ID, dest[1].ID), 409, "BOOKING_CHANGED")
	if replay := create(winner); !bytes.Equal(replay.body, created[winner].body) || replay.code != 201 {
		t.Fatal("creation replay changed after reschedule")
	}
	decode(t, f.call("POST", "/bookings/"+original[winner].ID+"/cancel", users[winner], ""), 200, nil)
	checkError(t, move(original[winner].ID, users[winner], dest[0].ID, dest[1].ID), 409, "BOOKING_INACTIVE")
}

func TestAlternativesUseTimeWindow(t *testing.T) {
	f := newFixture(t)
	decode(t, f.call("POST", f.schedule, f.admin, f.scheduleBody()), 201, nil)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 20)
	start := day.Add(9 * time.Hour)
	path := func(a, b time.Time) string {
		q := url.Values{"start": {a.Format(time.RFC3339Nano)}, "end": {b.Format(time.RFC3339Nano)}}
		return "/rooms/alternatives?" + q.Encode()
	}
	read := func(query string) []struct{ Slot slot } {
		t.Helper()
		var result struct{ Matches []struct{ Slot slot } }
		decode(t, f.call("GET", query, f.user, ""), 200, &result)
		if result.Matches == nil {
			t.Fatal("expected matches array")
		}
		return result.Matches
	}
	list := read(path(start, start.Add(48*time.Hour)))
	if len(list) != 3 || !list[0].Slot.Start.Equal(start) || !list[1].Slot.Start.Equal(start.Add(30*time.Minute)) || !list[2].Slot.Start.Equal(start.AddDate(0, 0, 1)) {
		t.Fatalf("ordered alternatives: %+v", list)
	}
	single := read(path(start.Add(time.Nanosecond), start.AddDate(0, 0, 1)))
	if len(single) != 1 || single[0].Slot.ID != list[1].Slot.ID {
		t.Fatalf("half-open bounds: %+v", single)
	}
	decode(t, f.call("POST", "/bookings/create", f.user, fmt.Sprintf(`{"slotId":%q}`, list[0].Slot.ID)), 201, nil)
	single = read(path(start, start.Add(time.Hour)) + "&minCapacity=4&limit=1")
	if len(single) != 1 || single[0].Slot.ID != list[1].Slot.ID {
		t.Fatalf("occupied first slot: %+v", single)
	}
	if got := read(path(start, start.Add(time.Hour)) + "&minCapacity=5"); len(got) != 0 {
		t.Fatal(got)
	}
	for _, q := range []string{path(start, start), path(start, start.AddDate(0, 0, 8)), path(start, start.Add(time.Hour)) + "&limit=11", path(start, start.Add(time.Hour)) + "&minCapacity=-1"} {
		checkError(t, f.call("GET", q, f.user, ""), 400, "INVALID_REQUEST")
	}
}

func TestConcurrentRescheduleFromSameSlot(t *testing.T) {
	f := newFixture(t)
	makeSlot := func(start time.Time) string {
		t.Helper()
		var id string
		err := f.pool.QueryRow(t.Context(), `INSERT INTO slots (room_id, starts_at, ends_at)
			VALUES ($1, $2, $3) RETURNING id`, f.room, start, start.Add(30*time.Minute)).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	start := time.Now().UTC().Truncate(time.Hour).Add(24 * time.Hour)
	from := makeSlot(start)
	targets := []string{makeSlot(start.Add(time.Hour)), makeSlot(start.Add(2 * time.Hour))}
	past := makeSlot(start.Add(-48 * time.Hour))
	b := readBooking(t, f.call("POST", "/bookings/create", f.user, fmt.Sprintf(`{"slotId":%q}`, from)), 201)
	move := func(src, dst string) *httpResult {
		return f.call("POST", "/bookings/"+b.ID+"/reschedule", f.user, fmt.Sprintf(`{"fromSlotId":%q,"slotId":%q}`, src, dst))
	}
	checkError(t, move(from, past), 400, "INVALID_REQUEST")
	checkError(t, move(from, uuid.NewString()), 404, "SLOT_NOT_FOUND")
	ready := make(chan struct{})
	results := make(chan *httpResult, len(targets))
	for _, target := range targets {
		go func() {
			<-ready
			results <- move(from, target)
		}()
	}
	close(ready)
	var winner string
	for range targets {
		res := <-results
		if res.code == 409 {
			checkError(t, res, 409, "BOOKING_CHANGED")
			continue
		}
		if winner != "" {
			t.Fatal("two moves from the original slot succeeded")
		}
		winner = readBooking(t, res, 200).SlotID
	}
	if winner == "" {
		t.Fatal("neither move succeeded")
	}
	if _, err := f.pool.Exec(t.Context(), `UPDATE slots SET starts_at = starts_at - interval '3 days',
		ends_at = ends_at - interval '3 days' WHERE id = $1`, winner); err != nil {
		t.Fatal(err)
	}
	checkError(t, move(winner, from), 400, "INVALID_REQUEST")
}
