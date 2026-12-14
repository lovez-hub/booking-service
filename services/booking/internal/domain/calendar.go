package domain

import "time"

type CalendarEntry struct {
	BookingID string
	RoomName  string
	Status    string
	Start     time.Time
	End       time.Time
	UpdatedAt time.Time
	Sequence  int64
}
