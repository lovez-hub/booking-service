//go:build stream

package stream_test

import (
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestClosureEmailAndReplacement(t *testing.T) {
	mailbox := strings.TrimRight(os.Getenv("MAILPIT_URL"), "/")
	if mailbox == "" {
		t.Skip("set MAILPIT_URL to exercise the local mail capture service")
	}
	c := newStreamClient(t)
	api := endpoint("BOOKING_URL", "https://localhost:8080")
	email := uuid.NewString() + "@example.test"
	owner, _ := c.register(api, "user", email)
	admin, _ := c.register(api, "admin", uuid.NewString()+"@example.test")
	day := time.Now().UTC().AddDate(0, 0, 3)
	building := "closure-" + uuid.NewString()
	createRoom := func(name string) (roomID, slotID string) {
		t.Helper()
		var room struct{ Room struct{ ID string } }
		c.request("POST", api+"/rooms/create", admin, map[string]any{
			"name": name, "building": building, "capacity": 4, "equipment": []string{"screen"},
		}, 201, &room)
		path := api + "/rooms/" + room.Room.ID
		c.request("POST", path+"/schedule/create", admin, map[string]any{
			"roomId": room.Room.ID, "daysOfWeek": []int{(int(day.Weekday())+6)%7 + 1}, "startTime": "12:00", "endTime": "12:30",
		}, 201, nil)
		var slots struct{ Slots []struct{ ID string } }
		c.request("GET", path+"/slots/list?date="+day.Format(time.DateOnly), owner, nil, 200, &slots)
		if len(slots.Slots) != 1 {
			t.Fatalf("available slots=%d", len(slots.Slots))
		}
		return room.Room.ID, slots.Slots[0].ID
	}
	const sourceName = "Северная"
	source, original := createRoom(sourceName)
	destination, replacement := createRoom("Южная")
	var saved struct{ Booking struct{ ID string } }
	c.request("POST", api+"/bookings/create", owner, map[string]string{"slotId": original}, 201, &saved)
	const reason = "Замена освещения"
	key := uuid.NewString()
	for range 2 {
		c.requestWithKey("POST", api+"/rooms/"+source+"/closures", admin, key, map[string]string{
			"start": day.Format(time.DateOnly) + "T12:05:00Z", "end": day.Format(time.DateOnly) + "T12:25:00Z", "reason": reason,
		}, 201, nil)
	}
	body := c.waitForEmail(mailbox, email)
	for _, want := range []string{sourceName, reason, day.Format(time.DateOnly)} {
		if !strings.Contains(body, want) {
			t.Fatal("closure email omitted the room, reason or meeting date")
		}
	}
	var linked bool
	for line := range strings.SplitSeq(body, "\n") {
		u, err := url.Parse(strings.TrimSpace(line))
		if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Path == "/" &&
			u.RawQuery == "" && u.User == nil && u.Fragment == "bookings/"+saved.Booking.ID {
			linked = true
		}
	}
	if !linked {
		t.Fatal("closure email omitted the link to the affected booking")
	}
	type personalBooking struct {
		ID, SlotID, RoomID, AlternativesURL string
		Closures                            []struct{ Reason string }
	}
	current := func() personalBooking {
		t.Helper()
		var mine struct{ Bookings []personalBooking }
		c.request("GET", api+"/bookings/my", owner, nil, 200, &mine)
		if len(mine.Bookings) != 1 || mine.Bookings[0].ID != saved.Booking.ID {
			t.Fatal("expected the original booking in the owner's calendar")
		}
		return mine.Bookings[0]
	}
	booking := current()
	if booking.SlotID != original || len(booking.Closures) != 1 || booking.Closures[0].Reason != reason ||
		!strings.HasPrefix(booking.AlternativesURL, "/rooms/search?") {
		t.Fatal("expected an active closure and replacement search on the original booking")
	}
	var found struct {
		Matches []struct{ Room, Slot struct{ ID string } }
	}
	c.request("GET", api+booking.AlternativesURL, owner, nil, 200, &found)
	if len(found.Matches) != 1 || found.Matches[0].Room.ID != destination || found.Matches[0].Slot.ID != replacement {
		t.Fatal("replacement search did not return the matching room and slot")
	}
	c.request("POST", api+"/bookings/"+booking.ID+"/reschedule", owner, map[string]string{
		"fromSlotId": original, "slotId": replacement,
	}, 200, nil)
	if updated := current(); updated.RoomID != destination || len(updated.Closures) != 0 || updated.AlternativesURL != "" {
		t.Fatal("moved booking still shows the previous room's closure")
	}
}
