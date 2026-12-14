//go:build integration

package e2e_test

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestIdempotentBookingCreation(t *testing.T) {
	f := newFixture(t)
	decode(t, f.call("POST", f.schedule, f.admin, f.scheduleBody()), 201, nil)
	slots := readSlots(t, f.call("GET", f.slots+time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly), f.user, ""))
	create := func(slotID string, conference bool, keys ...string) *httpResult {
		body := fmt.Sprintf(`{"slotId":%q,"createConferenceLink":%t}`, slotID, conference)
		return f.callWithHeaders("POST", "/bookings/create", f.user, body, http.Header{"Idempotency-Key": keys})
	}
	for _, invalid := range [][]string{{""}, {"two words"}, {"a", "b"}, {strings.Repeat("x", 129)}} {
		checkError(t, create(slots[0].ID, true, invalid...), 400, "INVALID_REQUEST")
	}
	results := concurrent(func() *httpResult { return create(slots[0].ID, true, "same-key") })
	original := results[0]
	first := readBooking(t, original, 201)
	for _, result := range results[1:] {
		decode(t, result, 201, nil)
		if !bytes.Equal(result.body, original.body) {
			t.Fatal("concurrent retry returned a different representation")
		}
	}
	var bookings, events, jobs int
	err := f.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM bookings),
		(SELECT count(*) FROM booking_outbox), (SELECT count(*) FROM conference_jobs)`).Scan(&bookings, &events, &jobs)
	if err != nil || bookings != 1 || events != 1 || jobs != 1 {
		t.Fatalf("bookings=%d, events=%d, conference jobs=%d, error=%v", bookings, events, jobs, err)
	}
	checkError(t, create(slots[1].ID, true, "same-key"), 409, "IDEMPOTENCY_CONFLICT")
	checkError(t, create(slots[0].ID, false, "same-key"), 409, "IDEMPOTENCY_CONFLICT")
	checkError(t, create(slots[0].ID, false, "retry-later"), 409, "SLOT_ALREADY_BOOKED")
	decode(t, f.call("POST", "/bookings/"+first.ID+"/cancel", f.user, ""), 200, nil)
	replacement := readBooking(t, create(slots[0].ID, false, "retry-later"), 201)
	if replacement.ID == first.ID {
		t.Fatal("new request after cancellation reused the old booking")
	}
	replayed := create(slots[0].ID, true, "same-key")
	decode(t, replayed, 201, nil)
	if !bytes.Equal(replayed.body, original.body) {
		t.Fatal("late retry must replay the original creation result")
	}
}
