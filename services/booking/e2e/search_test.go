//go:build integration

package e2e_test

import (
	"fmt"
	"net/url"
	"testing"
	"time"
)

func TestRoomSearch(t *testing.T) {
	f := newFixture(t)
	var other struct{ Room struct{ ID string } }
	decode(t, f.call("POST", "/rooms/create", f.admin, `{"name":"Unspecified capacity"}`), 201, &other)
	for _, id := range []string{f.room, other.Room.ID} {
		payload := fmt.Sprintf(`{"roomId":%q,"daysOfWeek":[1,2,3,4,5,6,7],"startTime":"09:10","endTime":"10:10"}`, id)
		decode(t, f.call("POST", "/rooms/"+id+"/schedule/create", f.admin, payload), 201, nil)
	}
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 21)
	start := day.Add(9*time.Hour + 10*time.Minute)
	path := func(when time.Time) string {
		return "/rooms/search?start=" + url.QueryEscape(when.Format(time.RFC3339Nano))
	}
	type match struct {
		Room struct{ ID string }
		Slot slot
	}
	search := func(query, token string) []match {
		t.Helper()
		var result struct{ Matches []match }
		decode(t, f.call("GET", query, token, ""), 200, &result)
		if result.Matches == nil {
			t.Fatal("matches must be a JSON array")
		}
		return result.Matches
	}
	filtered := path(start.In(time.FixedZone("local", 3*3600))) + "&minCapacity=4"
	matches := search(filtered, f.user)
	if len(matches) != 1 || matches[0].Room.ID != f.room || matches[0].Slot.RoomID != f.room ||
		!matches[0].Slot.Start.Equal(start) || !matches[0].Slot.End.Equal(start.Add(30*time.Minute)) {
		t.Fatalf("unexpected capacity/time match: %+v", matches)
	}
	slotID := matches[0].Slot.ID
	// A repeated search over a materialized date must remain read-only.
	_, err := f.pool.Exec(t.Context(), `
		CREATE FUNCTION reject_slot_insert() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'unexpected slot generation on a warm day'; END $$;
		CREATE TRIGGER read_only_search BEFORE INSERT ON slots
		FOR EACH STATEMENT EXECUTE FUNCTION reject_slot_insert()`)
	if err != nil {
		t.Fatal(err)
	}
	if got := search(path(start), f.admin); len(got) != 2 || got[1].Room.ID != other.Room.ID {
		t.Fatalf("missing room with unspecified capacity: %+v", got)
	}
	for _, query := range []string{path(start) + "&minCapacity=5", path(start.Add(time.Minute)), path(start.Add(time.Nanosecond))} {
		if got := search(query, f.user); len(got) != 0 {
			t.Fatalf("unexpected matches for %s: %+v", query, got)
		}
	}
	slots := readSlots(t, f.call("GET", f.slots+day.Format(time.DateOnly), f.user, ""))
	if len(slots) != 2 || slots[0].ID != slotID {
		t.Fatalf("search and room listing disagree: %+v", slots)
	}
	b := readBooking(t, f.call("POST", "/bookings/create", f.user, fmt.Sprintf(`{"slotId":%q}`, slotID)), 201)
	if got := search(filtered, f.user); len(got) != 0 {
		t.Fatalf("found occupied slot: %+v", got)
	}
	decode(t, f.call("POST", "/bookings/"+b.ID+"/cancel", f.user, ""), 200, nil)
	if got := search(filtered, f.user); len(got) != 1 || got[0].Slot.ID != slotID {
		t.Fatalf("cancelled booking did not release slot: %+v", got)
	}
	checkError(t, f.call("GET", filtered, "", ""), 401, "UNAUTHORIZED")
	for _, query := range []string{"/rooms/search", "/rooms/search?start=invalid", path(day.AddDate(0, 0, -22)),
		path(start) + "&minCapacity=0", path(start) + "&minCapacity=abc", path(start) + "&minCapacity=%zz",
		path(start) + "&minCapacity=1&minCapacity=2"} {
		checkError(t, f.call("GET", query, f.user, ""), 400, "INVALID_REQUEST")
	}
}
