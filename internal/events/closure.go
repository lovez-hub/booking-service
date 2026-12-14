package events

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const DefaultClosureTopic = "room-booking.booking-affected-by-closure.v1"

// BookingAffectedByClosure snapshots one affected booking at the instant a room is closed.
type BookingAffectedByClosure struct {
	SchemaVersion  int       `json:"schemaVersion"`
	EventID        string    `json:"eventId"`
	ClosureID      string    `json:"closureId"`
	BookingID      string    `json:"bookingId"`
	RecipientEmail string    `json:"recipientEmail"`
	RoomID         string    `json:"roomId"`
	RoomName       string    `json:"roomName"`
	SlotStart      time.Time `json:"slotStart"`
	SlotEnd        time.Time `json:"slotEnd"`
	ClosureStart   time.Time `json:"closureStart"`
	ClosureEnd     time.Time `json:"closureEnd"`
	Reason         string    `json:"reason"`
}

func DecodeClosure(raw []byte) (BookingAffectedByClosure, error) {
	var e BookingAffectedByClosure
	if err := json.Unmarshal(raw, &e); err != nil {
		return e, errors.New("invalid closure event JSON")
	}
	if e.SchemaVersion != 1 {
		return e, errors.New("unsupported closure event version")
	}
	if !validMailIDs(e.EventID, e.ClosureID, e.BookingID, e.RoomID) || !validRecipient(e.RecipientEmail) {
		return e, errors.New("invalid closure event identifiers or recipient")
	}
	e.SlotStart, e.SlotEnd = e.SlotStart.UTC(), e.SlotEnd.UTC()
	e.ClosureStart, e.ClosureEnd = e.ClosureStart.UTC(), e.ClosureEnd.UTC()
	for _, instant := range []time.Time{e.SlotStart, e.SlotEnd, e.ClosureStart, e.ClosureEnd} {
		if !validMailTime(instant) {
			return e, errors.New("invalid closure event time")
		}
	}
	overlaps := e.ClosureStart.Before(e.SlotEnd) && e.SlotStart.Before(e.ClosureEnd)
	if !e.ClosureStart.Before(e.ClosureEnd) || !e.SlotStart.Before(e.SlotEnd) || !overlaps {
		return e, errors.New("invalid affected meeting interval")
	}
	if !validMailText(e.RoomName) || !validMailText(e.Reason) || len(e.Reason) > 500 {
		return e, errors.New("invalid closure event details")
	}
	return e, nil
}

func validMailText(value string) bool {
	return strings.TrimSpace(value) != "" && !strings.ContainsRune(value, 0)
}
