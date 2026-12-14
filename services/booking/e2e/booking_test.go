//go:build integration

package e2e_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestBookingLifecycle(t *testing.T) {
	f := newFixture(t)
	metrics := f.call("GET", "/metrics", "", "")
	decode(t, metrics, http.StatusOK, nil)
	if !strings.Contains(string(metrics.body), "# TYPE ") {
		t.Fatalf("metrics response missing Prometheus metadata")
	}
	var rooms struct{ Rooms []struct{ ID string } }
	decode(t, f.call("GET", "/rooms/list", f.user, ""), 200, &rooms)
	if len(rooms.Rooms) != 1 || rooms.Rooms[0].ID != f.room {
		t.Fatalf("unexpected room list: %+v", rooms)
	}
	f.requireCacheEntry(t, "rooms:")
	var added struct{ Room struct{ ID string } }
	decode(t, f.call("POST", "/rooms/create", f.admin, `{"name":"Vega"}`), 201, &added)
	decode(t, f.call("GET", "/rooms/list", f.admin, ""), 200, &rooms)
	if len(rooms.Rooms) != 2 || !slices.Contains(rooms.Rooms, added.Room) {
		t.Fatalf("room listing missed the newly created room: %+v", rooms)
	}
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 2)
	path := f.slots + day.Format(time.DateOnly)
	if got := readSlots(t, f.call("GET", path, f.user, "")); len(got) != 0 {
		t.Fatalf("room without schedule returned slots: %v", got)
	}
	f.requireCacheEntry(t, "slots:"+f.room+":")
	created := 0
	for _, response := range concurrent(func() *httpResult {
		return f.call("POST", f.schedule, f.admin, f.scheduleBody())
	}) {
		if response.code == 201 {
			created++
		} else {
			checkError(t, response, 409, "SCHEDULE_EXISTS")
		}
	}
	if created != 1 {
		t.Fatalf("%d schedules created, want 1", created)
	}
	var slots []slot
	for _, response := range concurrent(func() *httpResult {
		return f.call("GET", path, f.user, "")
	}) {
		got := readSlots(t, response)
		if len(got) != 2 {
			t.Fatalf("got %d slots, want 2", len(got))
		}
		slices.SortFunc(got, func(a, b slot) int { return a.Start.Compare(b.Start) })
		for i, s := range got {
			start := day.Add(9*time.Hour + time.Duration(i)*30*time.Minute)
			if _, err := uuid.Parse(s.ID); err != nil || s.RoomID != f.room || !s.Start.Equal(start) || !s.End.Equal(start.Add(30*time.Minute)) {
				t.Fatalf("unexpected slot: %+v", s)
			}
		}
		if slots != nil && !slices.Equal(slots, got) {
			t.Fatalf("unstable slots: got %v, want %v", got, slots)
		}
		slots = got
	}
	body := fmt.Sprintf(`{"slotId":%q}`, slots[0].ID)
	checkError(t, f.call("POST", "/bookings/create", f.admin, body), 403, "FORBIDDEN")
	var first booking
	for _, response := range concurrent(func() *httpResult {
		return f.call("POST", "/bookings/create", f.user, body)
	}) {
		if response.code != 201 {
			checkError(t, response, 409, "SLOT_ALREADY_BOOKED")
			continue
		}
		if first.ID != "" {
			t.Fatal("multiple active reservations for one slot")
		}
		first = readBooking(t, response, 201)
	}
	if first.Status != "active" || first.SlotID != slots[0].ID || first.UserID == "" {
		t.Fatalf("unexpected winning booking: %+v", first)
	}
	if got := readSlots(t, f.call("GET", path, f.admin, "")); len(got) != 1 || got[0].ID != slots[1].ID {
		t.Fatalf("booked slot available: %v", got)
	}
	cancelPath := "/bookings/" + first.ID + "/cancel"
	for range 2 {
		cancelled := readBooking(t, f.call("POST", cancelPath, f.user, ""), 200)
		if cancelled.ID != first.ID || cancelled.Status != "cancelled" {
			t.Fatalf("unexpected cancelled booking: %+v", cancelled)
		}
	}
	if got := readSlots(t, f.call("GET", path, f.user, "")); len(got) != 2 {
		t.Fatalf("cancel did not release slot: %v", got)
	}
	second := readBooking(t, f.call("POST", "/bookings/create", f.user, body), 201)
	if second.ID == first.ID || second.SlotID != first.SlotID || second.UserID != first.UserID || second.Status != "active" {
		t.Fatalf("unexpected replacement booking: %+v", second)
	}
	decode(t, f.call("POST", cancelPath, f.user, ""), 200, nil)
	if got := readSlots(t, f.call("GET", path, f.user, "")); len(got) != 1 || got[0].ID != slots[1].ID {
		t.Fatalf("late cancellation released replacement booking: %v", got)
	}
	var mine struct{ Bookings []booking }
	decode(t, f.call("GET", "/bookings/my", f.user, ""), 200, &mine)
	if len(mine.Bookings) != 2 || !slices.Contains(mine.Bookings, second) {
		t.Fatalf("unexpected personal bookings: %+v", mine)
	}
	seen := map[string]bool{}
	for page := 1; page <= 2; page++ {
		var result struct {
			Bookings   []booking
			Pagination struct{ Page, PageSize, Total int }
		}
		decode(t, f.call("GET", fmt.Sprintf("/bookings/list?page=%d&pageSize=1", page), f.admin, ""), 200, &result)
		if len(result.Bookings) != 1 || result.Pagination.Page != page || result.Pagination.PageSize != 1 || result.Pagination.Total != 2 {
			t.Fatalf("unexpected page %d: %+v", page, result)
		}
		seen[result.Bookings[0].ID] = true
	}
	if !seen[first.ID] || !seen[second.ID] {
		t.Fatalf("missing bookings across pages: %v", seen)
	}
}

func TestPastSlot(t *testing.T) {
	f := newFixture(t)
	decode(t, f.call("POST", f.schedule, f.admin, f.scheduleBody()), 201, nil)
	day := time.Now().UTC().AddDate(0, 0, -2).Format(time.DateOnly)
	slots := readSlots(t, f.call("GET", f.slots+day, f.user, ""))
	if len(slots) != 2 {
		t.Fatalf("unexpected past slots: %v", slots)
	}
	body := fmt.Sprintf(`{"slotId":%q}`, slots[0].ID)
	checkError(t, f.call("POST", "/bookings/create", f.user, body), 400, "INVALID_REQUEST")

	// Seed a booking that was made before this slot began.
	_, err := f.pool.Exec(t.Context(), `INSERT INTO bookings (slot_id, user_id, created_at)
		SELECT $1, id, now() - interval '3 days' FROM users WHERE role = 'user'`, slots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	future := time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly)
	futureSlots := readSlots(t, f.call("GET", f.slots+future, f.user, ""))
	if len(futureSlots) != 2 {
		t.Fatalf("unexpected future slots: %v", futureSlots)
	}
	var otherBooking string
	err = f.pool.QueryRow(t.Context(), `WITH other AS (
			INSERT INTO users (id, email, role) VALUES ($1, 'other@example.test', 'user') RETURNING id
		)
		INSERT INTO bookings (slot_id, user_id) SELECT $2, id FROM other RETURNING id`,
		uuid.NewString(), futureSlots[0].ID).Scan(&otherBooking)
	if err != nil {
		t.Fatal(err)
	}
	checkError(t, f.call("POST", "/bookings/"+otherBooking+"/cancel", f.user, ""), 403, "FORBIDDEN")
	var mine struct{ Bookings []booking }
	decode(t, f.call("GET", "/bookings/my", f.user, ""), 200, &mine)
	if mine.Bookings == nil || len(mine.Bookings) != 0 {
		t.Fatalf("personal list must exclude historical and other users' bookings: %+v", mine)
	}
	var history struct{ Bookings []booking }
	decode(t, f.call("GET", "/bookings/list", f.admin, ""), 200, &history)
	if len(history.Bookings) != 2 || history.Bookings[0].Status != "active" || history.Bookings[1].Status != "active" {
		t.Fatalf("unexpected admin history: %+v", history)
	}
}

func TestEmptyWeeklySchedule(t *testing.T) {
	f := newFixture(t)
	var room struct{ Room struct{ ID string } }
	decode(t, f.call("POST", "/rooms/create", f.admin, `{"name":"Empty room","capacity":0}`), 201, &room)
	base := "/rooms/" + room.Room.ID
	payload := fmt.Sprintf(`{"roomId":%q,"daysOfWeek":[],"startTime":"09:00","endTime":"10:00"}`, room.Room.ID)
	decode(t, f.call("POST", base+"/schedule/create", f.admin, payload), 201, nil)
	if got := readSlots(t, f.call("GET", base+"/slots/list?date=2030-07-01", f.user, "")); len(got) != 0 {
		t.Fatalf("schedule with zero weekdays returned slots: %v", got)
	}
}
