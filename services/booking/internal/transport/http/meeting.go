package httpapi

import (
	"net/http"
	"time"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/dto"
)

type seriesInput struct {
	RoomID   string      `json:"roomId"`
	Start    time.Time   `json:"start"`
	Until    string      `json:"until"`
	Selected []time.Time `json:"selectedStarts"`
}

func readSeries(w http.ResponseWriter, r *http.Request) (domain.WeeklySeries, []time.Time, bool) {
	var input seriesInput
	if !decode(w, r, &input) {
		return domain.WeeklySeries{}, nil, false
	}
	room, valid := canonicalID(input.RoomID)
	last, err := time.Parse(time.DateOnly, input.Until)
	if !valid || err != nil || input.Start.IsZero() {
		invalid(w, "provide a roomId, an RFC3339 start and an inclusive YYYY-MM-DD end date (until)")
		return domain.WeeklySeries{}, nil, false
	}
	return domain.WeeklySeries{RoomID: room, Start: input.Start.UTC(), Until: last}, input.Selected, true
}

func (s *server) previewSeries(w http.ResponseWriter, r *http.Request, _ string) {
	spec, _, ok := readSeries(w, r)
	if !ok {
		return
	}
	items, err := s.bookings.PreviewSeries(r.Context(), spec)
	respond(w, http.StatusOK, "occurrences", items, err)
}

func (s *server) confirmSeries(w http.ResponseWriter, r *http.Request, userID string) {
	key, ok := readRequestKey(w, r, true)
	if !ok {
		return
	}
	spec, selected, ok := readSeries(w, r)
	if !ok {
		return
	}
	result, err := s.bookings.ConfirmSeries(r.Context(), userID, key, spec, selected)
	respond(w, http.StatusCreated, "series", result, err)
}

func (s *server) checkIn(w http.ResponseWriter, r *http.Request, userID string) {
	id, ok := pathID(w, r, "bookingId")
	if !ok {
		return
	}
	b, err := s.bookings.CheckIn(r.Context(), userID, id)
	respond(w, http.StatusOK, "booking", dto.FromBooking(b), err)
}

func (s *server) previewCancelFollowing(w http.ResponseWriter, r *http.Request, userID string) {
	id, ok := pathID(w, r, "bookingId")
	if !ok {
		return
	}
	ids, err := s.bookings.PreviewCancelFollowing(r.Context(), userID, id)
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, "bookingIds", ids, err)
}

func (s *server) cancelFollowing(w http.ResponseWriter, r *http.Request, userID string) {
	id, ok := pathID(w, r, "bookingId")
	if !ok {
		return
	}
	var input struct {
		BookingIDs []string `json:"bookingIds"`
	}
	if !decode(w, r, &input) {
		return
	}
	for i, raw := range input.BookingIDs {
		value, valid := canonicalID(raw)
		if !valid {
			invalid(w, "bookingIds must contain UUIDs")
			return
		}
		input.BookingIDs[i] = value
	}
	count, err := s.bookings.CancelFollowing(r.Context(), userID, id, input.BookingIDs)
	respond(w, http.StatusOK, "cancelledCount", count, err)
}
