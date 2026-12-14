package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"room-booking/internal/identity"
	"room-booking/services/booking/internal/domain"
)

type ClosureService interface {
	CloseRoom(ctx context.Context, adminID, key string, c domain.Closure) (domain.Closure, error)
	Closures(context.Context, string) ([]domain.Closure, error)
	AffectedBookings(context.Context, string, string) ([]domain.AffectedBooking, error)
	ReopenRoom(context.Context, string, string) error
}

func (s *server) mountClosures(mux *http.ServeMux, auth *identity.Authorization) {
	mux.HandleFunc("POST /rooms/{roomId}/closures", auth.Require(identity.RoleAdmin, s.closeRoom))
	mux.HandleFunc("GET /rooms/{roomId}/closures", auth.Require(identity.RoleAdmin, s.listClosures))
	mux.HandleFunc("GET /rooms/{roomId}/closures/{closureId}/bookings", auth.Require(identity.RoleAdmin, s.affectedBookings))
	mux.HandleFunc("DELETE /rooms/{roomId}/closures/{closureId}", auth.Require(identity.RoleAdmin, s.reopenRoom))
}

func (s *server) closeRoom(w http.ResponseWriter, r *http.Request, adminID string) {
	room, ok := pathID(w, r, "roomId")
	if !ok {
		return
	}
	key, ok := readRequestKey(w, r, false)
	if !ok {
		return
	}
	var input domain.Closure
	if !decode(w, r, &input) {
		return
	}
	input.RoomID = room
	input.Start, input.End, input.Reason = input.Start.UTC(), input.End.UTC(), strings.TrimSpace(input.Reason)
	if !input.Valid() {
		invalid(w, "provide an increasing interval ending in the future (microsecond precision) and a reason of 1–500 bytes")
		return
	}
	result, err := s.closures.CloseRoom(r.Context(), adminID, key, input)
	respond(w, http.StatusCreated, "closure", result, err)
}

func (s *server) listClosures(w http.ResponseWriter, r *http.Request, _ string) {
	room, ok := pathID(w, r, "roomId")
	if !ok {
		return
	}
	items, err := s.closures.Closures(r.Context(), room)
	respond(w, http.StatusOK, "closures", items, err)
}

func (s *server) affectedBookings(w http.ResponseWriter, r *http.Request, _ string) {
	room, ok := pathID(w, r, "roomId")
	if !ok {
		return
	}
	id, ok := pathID(w, r, "closureId")
	if !ok {
		return
	}
	items, err := s.closures.AffectedBookings(r.Context(), room, id)
	if err != nil {
		serviceError(w, err)
		return
	}
	type item struct {
		domain.AffectedBooking
		AlternativesURL string `json:"alternativesUrl,omitempty"`
	}
	result := make([]item, 0, len(items))
	now := time.Now()
	for _, b := range items {
		result = append(result, item{AffectedBooking: b, AlternativesURL: alternativeRoomSearch(b.Start, b.Filter, now)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"bookings": result})
}

func alternativeRoomSearch(start time.Time, filter domain.RoomFilter, now time.Time) string {
	if !start.After(now) {
		return ""
	}
	q := url.Values{"start": {start.UTC().Format(time.RFC3339Nano)}, "equipment": filter.Equipment}
	if filter.Building != nil {
		q.Set("building", *filter.Building)
	}
	if filter.MinCapacity != nil {
		q.Set("minCapacity", strconv.Itoa(*filter.MinCapacity))
	}
	return "/rooms/search?" + q.Encode()
}

func (s *server) reopenRoom(w http.ResponseWriter, r *http.Request, _ string) {
	room, ok := pathID(w, r, "roomId")
	if !ok {
		return
	}
	id, ok := pathID(w, r, "closureId")
	if !ok {
		return
	}
	if err := s.closures.ReopenRoom(r.Context(), room, id); err != nil {
		serviceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
