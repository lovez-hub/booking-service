//go:build integration

package analytics

import (
	"time"

	"github.com/google/uuid"

	"room-booking/internal/events"
)

func sampleState() events.BookingState {
	return events.BookingState{
		SchemaVersion: events.SchemaVersion, EventID: uuid.NewString(),
		BookingID: uuid.NewString(), RoomID: uuid.NewString(), SlotID: uuid.NewString(),
		SlotStart: time.Date(2500, 7, 1, 10, 0, 0, 0, time.UTC),
		Status:    "active", Revision: 1,
	}
}
