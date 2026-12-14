//go:build stream

package stream_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAvailabilityEmail(t *testing.T) {
	mailbox := strings.TrimRight(os.Getenv("MAILPIT_URL"), "/")
	if mailbox == "" {
		t.Skip("set MAILPIT_URL to exercise the local mail capture service")
	}
	c := newStreamClient(t)
	api := endpoint("BOOKING_URL", "https://localhost:8080")
	email := uuid.NewString() + "@example.test"
	recipient, password := c.register(api, "user", email)
	admin, _ := c.register(api, "admin", uuid.NewString()+"@example.test")
	organizer, _ := c.register(api, "user", uuid.NewString()+"@example.test")

	building := "office-" + uuid.NewString()
	roomName := "Mail studio"
	var room struct{ Room struct{ ID string } }
	c.request("POST", api+"/rooms/create", admin, map[string]any{
		"name": roomName, "building": building, "equipment": []string{"screen"},
	}, 201, &room)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 3)
	start := day.Format(time.DateOnly) + "T14:00:00Z"
	roomURL := api + "/rooms/" + room.Room.ID
	c.request("POST", roomURL+"/schedule/create", admin, map[string]any{
		"roomId": room.Room.ID, "daysOfWeek": []int{(int(day.Weekday())+6)%7 + 1}, "startTime": "14:00", "endTime": "14:30",
	}, 201, nil)
	var slots struct{ Slots []struct{ ID string } }
	c.request("GET", roomURL+"/slots/list?date="+day.Format(time.DateOnly), organizer, nil, 200, &slots)
	if len(slots.Slots) != 1 {
		t.Fatalf("available slots=%d", len(slots.Slots))
	}
	slot := slots.Slots[0].ID
	var reservation struct{ Booking struct{ ID string } }
	c.request("POST", api+"/bookings/create", organizer, map[string]string{"slotId": slot}, 201, &reservation)
	var sub struct {
		Subscription struct{ ID, NotifiedAt string }
	}
	c.request("POST", api+"/subscriptions", recipient, map[string]any{
		"start": start, "building": building, "equipment": []string{"screen"},
	}, 201, &sub)
	if sub.Subscription.ID == "" || sub.Subscription.NotifiedAt != "" {
		t.Fatal("subscription to occupied room should be pending")
	}
	for range 2 {
		c.request("POST", api+"/bookings/"+reservation.Booking.ID+"/cancel", organizer, nil, 200, nil)
	}

	body := c.waitForEmail(mailbox, email)
	if !strings.Contains(body, roomName) || !strings.Contains(body, day.Format(time.DateOnly)+" 14:00 UTC") {
		t.Fatal("unexpected room name or meeting time in mail")
	}
	var link *url.URL
	for line := range strings.SplitSeq(body, "\n") {
		if candidate, err := url.Parse(strings.TrimSpace(line)); err == nil && candidate.IsAbs() &&
			(candidate.Scheme == "http" || candidate.Scheme == "https") && candidate.Path == "/slots/"+slot+"/book" {
			link = candidate
		}
	}
	if link == nil || link.RawQuery != "" || link.User != nil {
		t.Fatal("missing or unexpected booking link")
	}
	// Use the network address of the public web service when the message points
	// at the developer's host and the test runs inside Compose.
	formURL := endpoint("WEB_URL", api) + link.RequestURI()
	form := c.readForm("GET", formURL, nil, http.StatusOK)
	key := regexp.MustCompile(`name="requestKey" value="([^"]+)"`).FindStringSubmatch(form)
	if len(key) != 2 || uuid.Validate(key[1]) != nil {
		t.Fatal("missing idempotency key in booking form")
	}
	values := url.Values{"requestKey": {key[1]}, "email": {email}, "password": {password}}
	for range 2 {
		c.readForm("POST", formURL, values, http.StatusCreated)
	}
	var mine struct{ Bookings []struct{ SlotID string } }
	c.request("GET", api+"/bookings/my", recipient, nil, 200, &mine)
	if len(mine.Bookings) != 1 || mine.Bookings[0].SlotID != slot {
		t.Fatal("mail link did not reserve exactly one released slot")
	}
}

func (c streamClient) readForm(method, uri string, form url.Values, want int) string {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), method, uri, strings.NewReader(form.Encode()))
	if err != nil {
		c.t.Fatal(err)
	}
	if method == "POST" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != want {
		c.t.Fatalf("mail link returned %d, want %d", resp.StatusCode, want)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	return string(body)
}

func (c streamClient) waitForEmail(mailbox, email string) string {
	t := c.t
	t.Helper()
	var messageID string
	eventually(t, "email captured in Mailpit", func() bool {
		req, err := http.NewRequestWithContext(t.Context(), "GET", mailbox+"/api/v1/search?query="+url.QueryEscape("to:"+email), nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.client.Do(req)
		if err != nil {
			// Mailpit can be started after a failed SMTP attempt.
			return false
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return false
		}
		var found struct{ Messages []struct{ ID string } }
		if err := json.NewDecoder(resp.Body).Decode(&found); err != nil {
			t.Fatal(err)
		}
		if len(found.Messages) > 1 {
			t.Fatal("duplicate emails for one notification")
		}
		if len(found.Messages) == 1 {
			messageID = found.Messages[0].ID
		}
		return messageID != ""
	})
	var message struct {
		To   []struct{ Address string }
		Text string
	}
	c.request("GET", mailbox+"/api/v1/message/"+messageID, "", nil, 200, &message)
	if len(message.To) != 1 || message.To[0].Address != email {
		t.Fatal("notification went to an unexpected recipient")
	}
	return message.Text
}
