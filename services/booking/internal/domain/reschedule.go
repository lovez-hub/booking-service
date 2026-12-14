package domain

import "time"

// OccupiedSlot carries the time from which the client can request alternatives.
type OccupiedSlot struct {
	Start time.Time
}

func (e *OccupiedSlot) Error() string { return ErrSlotBooked.Error() }
func (e *OccupiedSlot) Unwrap() error { return ErrSlotBooked }
