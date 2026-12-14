package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/dto"
)

var requestKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,128}$`)

func readRequestKey(w http.ResponseWriter, r *http.Request, required bool) (string, bool) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) == 0 && !required {
		return "", true
	}
	if len(keys) != 1 || !requestKeyPattern.MatchString(keys[0]) {
		invalid(w, "Idempotency-Key must be one token of 1 to 128 letters, digits, or ._:-")
		return "", false
	}
	return keys[0], true
}

func (s *server) rescheduleBooking(w http.ResponseWriter, r *http.Request, userID string) {
	bookingID, ok := pathID(w, r, "bookingId")
	if !ok {
		return
	}
	var input struct{ FromSlotID, SlotID string }
	if !decode(w, r, &input) {
		return
	}
	from, validFrom := canonicalID(input.FromSlotID)
	to, validTo := canonicalID(input.SlotID)
	if !validFrom || !validTo {
		invalid(w, "fromSlotId and slotId must be UUIDs")
		return
	}
	_, filter, ok := readRoomQuery(w, r)
	if !ok {
		return
	}
	filter, err := filter.Normalized()
	if err != nil {
		serviceError(w, err)
		return
	}
	b, err := s.bookings.Reschedule(r.Context(), userID, bookingID, from, to)
	var occupied *domain.OccupiedSlot
	if errors.As(err, &occupied) {
		end := occupied.Start.Add(2 * time.Hour)
		if end.Year() > 9999 {
			end = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
		}
		q := url.Values{"start": {occupied.Start.Format(time.RFC3339Nano)}, "end": {end.Format(time.RFC3339Nano)}}
		if filter.MinCapacity != nil {
			q.Set("minCapacity", strconv.Itoa(*filter.MinCapacity))
		}
		if filter.Building != nil {
			q.Set("building", *filter.Building)
		}
		q["equipment"] = filter.Equipment
		w.Header().Set("Link", "</rooms/alternatives?"+q.Encode()+`>; rel="alternate"`)
	}
	respond(w, 200, "booking", dto.FromBooking(b), err)
}

func (s *server) createBooking(w http.ResponseWriter, r *http.Request, userID string) {
	var input dto.BookingInput
	if !decode(w, r, &input) {
		return
	}
	slotID, ok := canonicalID(input.SlotID)
	if !ok {
		invalid(w, "slotId must be a UUID")
		return
	}
	key, ok := readRequestKey(w, r, false)
	if !ok {
		return
	}
	req := domain.BookingRequest{SlotID: slotID, CreateConferenceLink: input.CreateConferenceLink, IdempotencyKey: key}
	booked, err := s.bookings.CreateBooking(r.Context(), userID, req)
	respond(w, 201, "booking", dto.FromBooking(booked), err)
}

func (s *server) cancelBooking(w http.ResponseWriter, r *http.Request, userID string) {
	bookingID, ok := pathID(w, r, "bookingId")
	if !ok {
		return
	}
	cancelled, err := s.bookings.CancelBooking(r.Context(), userID, bookingID)
	respond(w, 200, "booking", dto.FromBooking(cancelled), err)
}

func (s *server) myBookings(w http.ResponseWriter, r *http.Request, userID string) {
	query := r.URL.Query()
	includeOngoing := query.Get("includeOngoing")
	if query.Has("includeOngoing") && (len(query["includeOngoing"]) != 1 || (includeOngoing != "true" && includeOngoing != "false")) {
		invalid(w, "includeOngoing must be true or false")
		return
	}
	items, err := s.bookings.MyBookings(r.Context(), userID, includeOngoing == "true")
	now := time.Now()
	respond(w, 200, "bookings", mapList(items, func(b domain.PersonalBookingDetails) dto.PersonalBookingDetails {
		var alternativesURL string
		if len(b.Closures) != 0 {
			alternativesURL = alternativeRoomSearch(b.Start, b.RoomFilter, now)
		}
		return dto.FromPersonalBookingDetails(b, alternativesURL)
	}), err)
}

func intParam(query url.Values, key string, fallback int) (int, bool) {
	if !query.Has(key) {
		return fallback, true
	}
	value, err := strconv.Atoi(query.Get(key))
	return value, err == nil
}

func (s *server) listBookings(w http.ResponseWriter, r *http.Request, _ string) {
	query := r.URL.Query()
	page, validPage := intParam(query, "page", 1)
	size, validSize := intParam(query, "pageSize", 20)
	if !validPage || !validSize {
		invalid(w, "page and pageSize must be integers")
		return
	}
	items, total, err := s.bookings.Bookings(r.Context(), page, size)
	if err != nil {
		serviceError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"bookings":   mapList(items, dto.FromBookingDetails),
		"pagination": map[string]int{"page": page, "pageSize": size, "total": total},
	})
}
