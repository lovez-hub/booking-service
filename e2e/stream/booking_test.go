//go:build stream

// Package stream_test exercises independently running booking and analytics services.
package stream_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func endpoint(variable, fallback string) string {
	if value := os.Getenv(variable); value != "" {
		return strings.TrimRight(value, "/")
	}
	return fallback
}

func TestBookingReachesDailyReport(t *testing.T) {
	api := endpoint("BOOKING_URL", "https://localhost:8080")
	analytics := endpoint("ANALYTICS_URL", "https://localhost:8081")
	c := newStreamClient(t)
	request, requestWithKey := c.request, c.requestWithKey
	register := func(role string) string {
		t.Helper()
		token, _ := c.register(api, role, uuid.NewString()+"@example.test")
		return token
	}
	admin, user, colleague := register("admin"), register("user"), register("user")
	// Only the two rooms in this scenario should match the subscription, even on a reused stack.
	var existing struct{ Rooms []struct{ Capacity int } }
	request("GET", api+"/rooms/list", user, nil, 200, &existing)
	capacity := 6
	for _, room := range existing.Rooms {
		capacity = max(capacity, room.Capacity+1)
	}
	type scheduledRoom struct {
		id, day, start string
	}
	createRoom := func(name string, date time.Time) scheduledRoom {
		t.Helper()
		var result struct{ Room struct{ ID string } }
		request("POST", api+"/rooms/create", admin, map[string]any{"name": name, "capacity": capacity}, 201, &result)
		roomID := result.Room.ID
		request("POST", api+"/rooms/"+roomID+"/schedule/create", admin, map[string]any{
			"roomId": roomID, "daysOfWeek": []int{(int(date.Weekday())+6)%7 + 1}, "startTime": "10:00", "endTime": "10:30",
		}, 201, nil)
		day := date.Format(time.DateOnly)
		return scheduledRoom{roomID, day, day + "T10:00:00Z"}
	}
	date := time.Now().UTC().AddDate(0, 0, 2)
	from := createRoom("Stream source", date)
	to := createRoom("Stream destination", date.AddDate(0, 0, 1))
	type match struct{ Room, Slot struct{ ID string } }
	findSlot := func(room scheduledRoom) string {
		t.Helper()
		var found struct{ Matches []match }
		request("GET", fmt.Sprintf("%s/rooms/search?minCapacity=%d&start=%s", api, capacity, room.start), user, nil, 200, &found)
		for _, match := range found.Matches {
			if match.Room.ID == room.id {
				return match.Slot.ID
			}
		}
		return ""
	}
	sourceSlot, targetSlot := findSlot(from), findSlot(to)
	if sourceSlot == "" || targetSlot == "" {
		t.Fatal("new room missing from availability search")
	}
	type bookingState struct{ ID, SlotID, ConferenceLink string }
	type created struct{ Booking bookingState }
	var booking, replay created
	payload := map[string]any{"slotId": sourceSlot, "createConferenceLink": true}
	key := uuid.NewString()
	requestWithKey("POST", api+"/bookings/create", user, key, payload, 201, &booking)
	requestWithKey("POST", api+"/bookings/create", user, key, payload, 201, &replay)
	id := booking.Booking.ID
	if id == "" || booking.Booking.SlotID != sourceSlot || replay != booking || findSlot(from) != "" {
		t.Fatal("booking replay or occupied-room search was inconsistent")
	}
	var alternatives struct{ Matches []match }
	request("GET", fmt.Sprintf("%s/rooms/alternatives?minCapacity=%d&start=%s&end=%sT10:30:00Z&limit=1",
		api, capacity, from.start, to.day), user, nil, 200, &alternatives)
	if len(alternatives.Matches) != 1 || alternatives.Matches[0].Room.ID != to.id || alternatives.Matches[0].Slot.ID != targetSlot {
		t.Fatalf("nearest available room after booking: %+v", alternatives)
	}
	bookingURL := api + "/bookings/" + id
	request("POST", bookingURL+"/cancel", colleague, nil, 403, nil)
	var conferenceLink string
	eventually(t, "conference link", func() bool {
		var mine struct{ Bookings []bookingState }
		request("GET", api+"/bookings/my", user, nil, 200, &mine)
		for _, item := range mine.Bookings {
			if item.ID == id && item.ConferenceLink != "" {
				conferenceLink = item.ConferenceLink
				return true
			}
		}
		return false
	})

	reportURL := analytics + "/analytics/rooms/daily?date="
	request("GET", reportURL+from.day, user, nil, 403, nil)
	type totals struct {
		Bookings, Active, Cancelled, CheckedIn, Unconfirmed int
	}
	waitReport := func(room scheduledRoom, want totals) {
		t.Helper()
		eventually(t, fmt.Sprintf("report for room %s on %s to equal %+v", room.id, room.day, want), func() bool {
			var report struct {
				Date  string
				Rooms []struct {
					RoomID string
					totals
				}
			}
			request("GET", reportURL+room.day, admin, nil, 200, &report)
			if report.Date != room.day {
				t.Fatalf("report returned date %q, want %q", report.Date, room.day)
			}
			for _, row := range report.Rooms {
				if row.RoomID == room.id {
					return row.totals == want && want.Bookings > 0
				}
			}
			return want.Bookings == 0
		})
	}
	active := totals{Bookings: 1, Active: 1}
	waitReport(from, active)

	var subscription struct{ Subscription struct{ ID string } }
	request("POST", api+"/subscriptions", colleague, map[string]any{"start": from.start, "minCapacity": capacity}, 201, &subscription)
	if subscription.Subscription.ID == "" {
		t.Fatal("subscription response omitted ID")
	}
	type notice struct{ SubscriptionID, SlotID, RoomID string }
	notices := func(token string) []notice {
		t.Helper()
		var response struct{ Notifications []notice }
		request("GET", api+"/notifications", token, nil, 200, &response)
		return response.Notifications
	}
	if got := notices(colleague); len(got) != 0 {
		t.Fatalf("occupied slot triggered a premature notice: %+v", got)
	}
	move := map[string]string{"fromSlotId": sourceSlot, "slotId": targetSlot}
	request("POST", bookingURL+"/reschedule", colleague, move, 403, nil)
	for range 2 {
		var moved created
		request("POST", bookingURL+"/reschedule", user, move, 200, &moved)
		if moved.Booking != (bookingState{ID: id, SlotID: targetSlot, ConferenceLink: conferenceLink}) {
			t.Fatalf("move changed booking identity, link or target: %+v", moved.Booking)
		}
	}
	requestWithKey("POST", api+"/bookings/create", user, key, payload, 201, &replay)
	if replay != booking {
		t.Fatalf("creation replay after move changed the original response: %+v", replay.Booking)
	}
	if findSlot(from) != sourceSlot || findSlot(to) != "" {
		t.Fatal("move did not release the source and occupy the target")
	}
	waitReport(to, active)
	waitReport(from, totals{})
	wantNotice := notice{SubscriptionID: subscription.Subscription.ID, SlotID: sourceSlot, RoomID: from.id}
	eventually(t, "one notification for the released source slot", func() bool {
		got := notices(colleague)
		return len(got) == 1 && got[0] == wantNotice
	})
	if got := notices(user); len(got) != 0 {
		t.Fatalf("another user's notification is visible: %+v", got)
	}

	for range 2 {
		request("POST", bookingURL+"/cancel", user, nil, 200, nil)
	}
	if findSlot(to) != targetSlot {
		t.Fatal("cancellation did not release the target slot")
	}
	waitReport(to, totals{Bookings: 1, Cancelled: 1})
	if got := notices(colleague); len(got) != 1 || got[0] != wantNotice {
		t.Fatalf("subscription delivered multiple or incorrect notifications: %+v", got)
	}
}

func eventually(t *testing.T, description string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); {
		if condition() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}
