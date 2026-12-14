package httpapi

import (
	"net/http"
	"net/url"
	"time"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/dto"
)

// readRoomQuery preserves repeated equipment parameters. Other filter fields are scalars.
func readRoomQuery(w http.ResponseWriter, r *http.Request) (url.Values, domain.RoomFilter, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	filter := domain.RoomFilter{Equipment: query["equipment"]}
	if err != nil || len(query["minCapacity"]) > 1 || len(query["building"]) > 1 {
		invalid(w, "provide at most one building and minCapacity in a valid query")
		return nil, filter, false
	}
	if query.Has("building") {
		building := query.Get("building")
		filter.Building = &building
	}
	if query.Has("minCapacity") {
		capacity, ok := intParam(query, "minCapacity", 0)
		if !ok {
			invalid(w, "minCapacity must be a positive integer")
			return nil, filter, false
		}
		filter.MinCapacity = &capacity
	}
	return query, filter, true
}

func (s *server) listRooms(w http.ResponseWriter, r *http.Request, _ string) {
	_, filter, ok := readRoomQuery(w, r)
	if !ok {
		return
	}
	rooms, err := s.rooms.Rooms(r.Context(), filter)
	respond(w, 200, "rooms", mapList(rooms, dto.FromRoom), err)
}

func (s *server) searchRooms(w http.ResponseWriter, r *http.Request, _ string) {
	query, filter, ok := readRoomQuery(w, r)
	if !ok {
		return
	}
	start, err := time.Parse(time.RFC3339, query.Get("start"))
	if err != nil || len(query["start"]) != 1 {
		invalid(w, "provide one RFC3339 start")
		return
	}
	matches, err := s.rooms.Search(r.Context(), start, filter)
	respondMatches(w, matches, err)
}

func (s *server) roomAlternatives(w http.ResponseWriter, r *http.Request, _ string) {
	query, filter, ok := readRoomQuery(w, r)
	if !ok {
		return
	}
	if len(query["start"]) != 1 || len(query["end"]) != 1 || len(query["limit"]) > 1 {
		invalid(w, "provide one start and end, and at most one limit")
		return
	}
	start, startErr := time.Parse(time.RFC3339, query.Get("start"))
	end, endErr := time.Parse(time.RFC3339, query.Get("end"))
	limit, validLimit := intParam(query, "limit", 3)
	if startErr != nil || endErr != nil || !validLimit {
		invalid(w, "expected RFC3339 timestamps and an integer limit")
		return
	}
	matches, err := s.rooms.Alternatives(r.Context(), start, end, filter, limit)
	respondMatches(w, matches, err)
}

func respondMatches(w http.ResponseWriter, matches []domain.RoomMatch, err error) {
	type match struct {
		Room dto.Room `json:"room"`
		Slot dto.Slot `json:"slot"`
	}
	respond(w, 200, "matches", mapList(matches, func(m domain.RoomMatch) match {
		return match{Room: dto.FromRoom(m.Room), Slot: dto.FromSlot(m.Slot)}
	}), err)
}

func (s *server) createRoom(w http.ResponseWriter, r *http.Request, _ string) {
	var input dto.RoomInput
	if !decode(w, r, &input) {
		return
	}
	room, err := s.rooms.CreateRoom(r.Context(), input.Domain())
	respond(w, 201, "room", dto.FromRoom(room), err)
}

func (s *server) getSchedule(w http.ResponseWriter, r *http.Request, _ string) {
	roomID, ok := pathID(w, r, "roomId")
	if !ok {
		return
	}
	schedule, err := s.rooms.GetSchedule(r.Context(), roomID)
	respond(w, http.StatusOK, "schedule", dto.FromSchedule(schedule), err)
}

func (s *server) saveSchedule(w http.ResponseWriter, r *http.Request, _ string) {
	roomID, ok := pathID(w, r, "roomId")
	if !ok {
		return
	}
	var input dto.Schedule
	if !decode(w, r, &input) {
		return
	}
	bodyRoomID, ok := canonicalID(input.RoomID)
	if !ok || bodyRoomID != roomID {
		invalid(w, "roomId must match roomId in the URL")
		return
	}
	save, status := s.rooms.CreateSchedule, http.StatusCreated
	if r.Method == http.MethodPut {
		save, status = s.rooms.UpdateSchedule, http.StatusOK
	}
	schedule, err := save(r.Context(), input.Domain(roomID))
	respond(w, status, "schedule", dto.FromSchedule(schedule), err)
}

func (s *server) slots(w http.ResponseWriter, r *http.Request, _ string) {
	roomID, ok := pathID(w, r, "roomId")
	if !ok {
		return
	}
	date, err := time.Parse(time.DateOnly, r.URL.Query().Get("date"))
	if err != nil || date.Year() < 1 {
		invalid(w, "date must be a calendar date in YYYY-MM-DD format")
		return
	}
	slots, err := s.rooms.Slots(r.Context(), roomID, date)
	respond(w, 200, "slots", mapList(slots, dto.FromSlot), err)
}
