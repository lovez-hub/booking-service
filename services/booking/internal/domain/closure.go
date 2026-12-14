package domain

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrRoomClosed      = errors.New("room is closed during this slot")
	ErrClosureNotFound = errors.New("room closure not found")
	ErrClosureConflict = errors.New("a closure with different details already exists for this interval")
)

type Closure struct {
	ID     string    `json:"id"`
	RoomID string    `json:"roomId"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Reason string    `json:"reason"`
}

func (c Closure) Valid() bool {
	return !c.Start.IsZero() && c.Start.UTC().Year() >= 1 && c.End.UTC().Year() <= 9999 &&
		c.End.After(c.Start) &&
		c.Start.Nanosecond()%1000 == 0 && c.End.Nanosecond()%1000 == 0 &&
		strings.TrimSpace(c.Reason) != "" && len(c.Reason) <= 500 && !strings.ContainsRune(c.Reason, '\x00')
}

type AffectedBooking struct {
	BookingID string     `json:"bookingId"`
	SlotID    string     `json:"slotId"`
	UserID    string     `json:"userId"`
	Start     time.Time  `json:"start"`
	End       time.Time  `json:"end"`
	Filter    RoomFilter `json:"-"`
}
