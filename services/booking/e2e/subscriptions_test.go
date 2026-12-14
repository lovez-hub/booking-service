//go:build integration

package e2e_test

import (
	"fmt"
	"testing"
	"time"

	"room-booking/services/booking/internal/domain"
)

func TestSubscriptionHTTP(t *testing.T) {
	f := newFixture(t)
	decode(t, f.call("POST", f.schedule, f.admin, f.scheduleBody()), 201, nil)
	day := time.Now().UTC().AddDate(0, 0, 20)
	start := time.Date(day.Year(), day.Month(), day.Day(), 9, 0, 0, 0, time.UTC)
	body := fmt.Sprintf(`{"start":%q,"minCapacity":4}`, start.Format(time.RFC3339))
	checkError(t, f.call("POST", "/subscriptions", "", body), 401, "UNAUTHORIZED")
	checkError(t, f.call("GET", "/notifications", f.admin, ""), 403, "FORBIDDEN")
	checkError(t, f.call("POST", "/subscriptions", f.user, `{"start":"2000-01-01T10:00:00Z"}`), 400, "INVALID_REQUEST")
	checkError(t, f.call("POST", "/subscriptions", f.user, fmt.Sprintf(`{"start":%q,"minCapacity":0}`, start.Format(time.RFC3339))), 400, "INVALID_REQUEST")
	checkError(t, f.call("DELETE", "/subscriptions/bad", f.user, ""), 400, "INVALID_REQUEST")
	var created struct{ Subscription domain.Subscription }
	for _, response := range concurrent(func() *httpResult {
		return f.call("POST", "/subscriptions", f.user, body)
	}) {
		id := created.Subscription.ID
		decode(t, response, 201, &created)
		sub := created.Subscription
		if sub.ID == "" || (id != "" && sub.ID != id) || sub.NotifiedAt == nil || !sub.Start.Equal(start) || sub.MinCapacity == nil || *sub.MinCapacity != 4 {
			t.Fatalf("unexpected subscription: %+v", sub)
		}
	}
	var subs struct{ Subscriptions []domain.Subscription }
	decode(t, f.call("GET", "/subscriptions", f.user, ""), 200, &subs)
	if len(subs.Subscriptions) != 1 || subs.Subscriptions[0].ID != created.Subscription.ID {
		t.Fatalf("subscriptions=%v", subs.Subscriptions)
	}
	decode(t, f.call("DELETE", "/subscriptions/"+created.Subscription.ID, f.user, ""), 204, nil)
	decode(t, f.call("GET", "/subscriptions", f.user, ""), 200, &subs)
	if subs.Subscriptions == nil || len(subs.Subscriptions) != 0 {
		t.Fatalf("expected empty subscriptions, got %v", subs.Subscriptions)
	}
	var inbox struct{ Notifications []domain.AvailabilityNotice }
	decode(t, f.call("GET", "/notifications", f.user, ""), 200, &inbox)
	if len(inbox.Notifications) != 1 || inbox.Notifications[0].SubscriptionID != created.Subscription.ID || inbox.Notifications[0].RoomID != f.room {
		t.Fatalf("inbox=%+v", inbox)
	}
	readBooking(t, f.call("POST", "/bookings/create", f.user, fmt.Sprintf(`{"slotId":%q}`, inbox.Notifications[0].SlotID)), 201)
}
