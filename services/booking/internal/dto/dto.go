// Package dto defines the HTTP representations of rooms, schedules, slots and bookings.
package dto

import (
	"time"

	"room-booking/services/booking/internal/domain"
)

type RoomInput struct {
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	Capacity    *int     `json:"capacity"`
	Building    *string  `json:"building,omitempty"`
	Equipment   []string `json:"equipment,omitempty"`
}

func (in RoomInput) Domain() domain.RoomInput {
	return domain.RoomInput{Name: in.Name, Description: in.Description, Capacity: in.Capacity, Building: in.Building, Equipment: in.Equipment}
}

type Room struct {
	RoomInput
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
}

func FromRoom(r domain.Room) Room {
	return Room{
		RoomInput: RoomInput{Name: r.Name, Description: r.Description, Capacity: r.Capacity, Building: r.Building, Equipment: r.Equipment},
		ID:        r.ID, CreatedAt: r.CreatedAt.UTC(),
	}
}

type Schedule struct {
	ID         string `json:"id,omitempty"`
	RoomID     string `json:"roomId"`
	DaysOfWeek []int  `json:"daysOfWeek"`
	StartTime  string `json:"startTime"`
	EndTime    string `json:"endTime"`
}

func (s Schedule) Domain(roomID string) domain.Schedule {
	return domain.Schedule{
		RoomID: roomID, DaysOfWeek: s.DaysOfWeek, StartTime: s.StartTime, EndTime: s.EndTime,
	}
}

func FromSchedule(s domain.Schedule) Schedule {
	return Schedule{ID: s.ID, RoomID: s.RoomID, DaysOfWeek: s.DaysOfWeek, StartTime: s.StartTime, EndTime: s.EndTime}
}

type Slot struct {
	ID     string    `json:"id"`
	RoomID string    `json:"roomId"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
}

func FromSlot(s domain.Slot) Slot {
	return Slot{ID: s.ID, RoomID: s.RoomID, Start: s.Start.UTC(), End: s.End.UTC()}
}

type BookingInput struct {
	SlotID               string `json:"slotId"`
	CreateConferenceLink bool   `json:"createConferenceLink"`
}

type Booking struct {
	ID             string     `json:"id"`
	SlotID         string     `json:"slotId"`
	UserID         string     `json:"userId"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"createdAt"`
	ConferenceLink *string    `json:"conferenceLink,omitempty"`
	CheckedInAt    *time.Time `json:"checkedInAt,omitempty"`
	SeriesID       *string    `json:"seriesId,omitempty"`
}

func FromBooking(b domain.Booking) Booking {
	return Booking{ID: b.ID, SlotID: b.SlotID, UserID: b.UserID, Status: b.Status, CreatedAt: b.CreatedAt.UTC(), ConferenceLink: b.ConferenceLink, CheckedInAt: b.CheckedInAt, SeriesID: b.SeriesID}
}

type BookingDetails struct {
	Booking
	RoomID              string    `json:"roomId"`
	RoomName            string    `json:"roomName"`
	Start               time.Time `json:"start"`
	End                 time.Time `json:"end"`
	ConferenceRequested bool      `json:"conferenceRequested"`
}

func FromBookingDetails(b domain.BookingDetails) BookingDetails {
	return BookingDetails{Booking: FromBooking(b.Booking), RoomID: b.RoomID, RoomName: b.RoomName,
		Start: b.Start.UTC(), End: b.End.UTC(), ConferenceRequested: b.ConferenceRequested}
}

type PersonalBookingDetails struct {
	BookingDetails
	Closures        []domain.BookingClosure `json:"closures"`
	AlternativesURL string                  `json:"alternativesUrl,omitempty"`
}

func FromPersonalBookingDetails(b domain.PersonalBookingDetails, alternativesURL string) PersonalBookingDetails {
	closures := make([]domain.BookingClosure, 0, len(b.Closures))
	for _, c := range b.Closures {
		c.Start, c.End = c.Start.UTC(), c.End.UTC()
		closures = append(closures, c)
	}
	return PersonalBookingDetails{BookingDetails: FromBookingDetails(b.BookingDetails), Closures: closures, AlternativesURL: alternativesURL}
}
