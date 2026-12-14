package httpapi_test

import (
	"context"
	"testing"

	"room-booking/services/booking/internal/domain"
)

func (s *storeStub) PreviewCancelFollowing(_ context.Context, user, id string) ([]string, error) {
	s.userID, s.bookingID = user, id
	return []string{id}, s.err
}

func (s *storeStub) CancelFollowing(_ context.Context, user, id string, expected []string) (int, error) {
	s.userID, s.bookingID = user, id
	return len(expected), s.err
}

func TestCancelFollowingHTTP(t *testing.T) {
	s := &storeStub{}
	h := testHandler(t, s)
	user, admin := login(t, h, "user"), login(t, h, "admin")
	path := "/bookings/" + bookingID + "/cancel-following"
	body := `{"bookingIds":["` + bookingID + `"]}`
	for _, method := range []string{"GET", "POST"} {
		status(t, request(h, method, path, "", body), 401)
		status(t, request(h, method, path, admin, body), 403)
	}
	w := request(h, "GET", path, user, "")
	status(t, w, 200)
	if w.Body.String() != body+"\n" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected preview: %s %v", w.Body, w.Header())
	}
	for _, invalid := range []string{`{}`, `{"bookingIds":[]}`, `{"bookingIds":["invalid"]}`,
		`{"bookingIds":["` + slotID + `"]}`, `{"bookingIds":["` + bookingID + `","` + bookingID + `"]}`} {
		status(t, request(h, "POST", path, user, invalid), 400)
	}
	w = request(h, "POST", path, user, body)
	status(t, w, 200)
	if s.userID != domain.UserID || s.bookingID != bookingID || w.Body.String() != "{\"cancelledCount\":1}\n" {
		t.Fatalf("unexpected cancellation: %s %s %s", s.userID, s.bookingID, w.Body)
	}
	s.err = domain.ErrSeriesChanged
	status(t, request(h, "POST", path, user, body), 409)
}
