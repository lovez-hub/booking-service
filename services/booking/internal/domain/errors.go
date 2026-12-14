// Package domain contains the booking service's business types and rules.
package domain

import "errors"

var (
	ErrSeriesChanged       = errors.New("the meetings available for cancellation have changed")
	ErrCheckInUnavailable  = errors.New("check-in requires an active booking during its slot")
	ErrInvalidRequest      = errors.New("invalid request")
	ErrRoomNotFound        = errors.New("room not found")
	ErrSlotNotFound        = errors.New("slot not found")
	ErrBookingNotFound     = errors.New("booking not found")
	ErrBookingChanged      = errors.New("booking no longer occupies the expected slot")
	ErrBookingInactive     = errors.New("booking is not active")
	ErrScheduleExists      = errors.New("schedule already exists")
	ErrScheduleNotFound    = errors.New("schedule not found")
	ErrScheduleConflict    = errors.New("schedule conflicts with an active booking")
	ErrSlotBooked          = errors.New("slot is already booked")
	ErrIdempotencyConflict = errors.New("idempotency key already used for a different request")
	ErrPastSlot            = errors.New("slot has already started")
	ErrForbidden           = errors.New("access forbidden")
)
