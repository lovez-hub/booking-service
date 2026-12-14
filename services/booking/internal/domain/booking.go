package domain

import "time"

type BookingRequest struct {
	SlotID               string
	IdempotencyKey       string
	CreateConferenceLink bool
}

type Booking struct {
	ID             string
	SlotID         string
	UserID         string
	Status         string
	CreatedAt      time.Time
	ConferenceLink *string
	CheckedInAt    *time.Time
	SeriesID       *string
}

// BookingDetails includes the room and actual slot used by a listed booking.
type BookingDetails struct {
	Booking
	RoomID              string
	RoomName            string
	Start               time.Time
	End                 time.Time
	ConferenceRequested bool
}

// PersonalBookingDetails carries current closure information for the owner.
type PersonalBookingDetails struct {
	BookingDetails
	RoomFilter RoomFilter
	Closures   []BookingClosure
}

type BookingClosure struct {
	ID     string    `json:"id"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Reason string    `json:"reason"`
}
