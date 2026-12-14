// Package events defines the wire contract shared by the booking relay and analytics consumer.
package events

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const (
	SchemaVersion = 2
	DefaultTopic  = "room-booking.booking-state.v1"
)

// BookingState is a complete snapshot. A higher revision supersedes a lower one.
type BookingState struct {
	SchemaVersion  int        `json:"schemaVersion"`
	EventID        string     `json:"eventId"`
	BookingID      string     `json:"bookingId"`
	RoomID         string     `json:"roomId"`
	SlotID         string     `json:"slotId"`
	SlotStart      time.Time  `json:"slotStart"`
	Status         string     `json:"status"`
	Revision       uint64     `json:"revision"`
	PreviousSlotID string     `json:"previousSlotId,omitempty"`
	CheckedInAt    *time.Time `json:"checkedInAt,omitempty"`
}

func Decode(raw []byte) (BookingState, error) {
	var wire struct {
		BookingState
		SlotStart *time.Time `json:"slotStart"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return BookingState{}, fmt.Errorf("decode booking state: %w", err)
	}
	state := wire.BookingState
	if state.SchemaVersion != 1 && state.SchemaVersion != SchemaVersion {
		return BookingState{}, fmt.Errorf("unsupported booking schema version %d", state.SchemaVersion)
	}
	ids := []string{state.EventID, state.BookingID, state.RoomID, state.SlotID}
	if state.PreviousSlotID != "" {
		ids = append(ids, state.PreviousSlotID)
	}
	for _, id := range ids {
		if len(id) != 36 || uuid.Validate(id) != nil {
			return BookingState{}, errors.New("invalid booking state identifier")
		}
	}
	if wire.SlotStart == nil {
		return BookingState{}, errors.New("missing slot start")
	}
	state.SlotStart = wire.SlotStart.UTC()
	if state.SlotStart.Year() < 1 || state.SlotStart.Year() > 9999 {
		return BookingState{}, errors.New("invalid UTC slot date")
	}
	if state.Status != "active" && state.Status != "cancelled" || state.Revision == 0 {
		return BookingState{}, errors.New("invalid booking status or revision")
	}
	if state.SchemaVersion == 1 {
		if state.Status == "active" && state.Revision != 1 || state.Status == "cancelled" && state.Revision != 2 {
			return BookingState{}, errors.New("invalid legacy booking revision")
		}
		if state.PreviousSlotID != "" || state.CheckedInAt != nil {
			return BookingState{}, errors.New("unexpected fields for legacy booking")
		}
	}
	if state.CheckedInAt != nil {
		inUTC := state.CheckedInAt.UTC()
		state.CheckedInAt = &inUTC
	}
	return state, nil
}
