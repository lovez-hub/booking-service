package domain

import (
	"fmt"
	"time"
)

func ValidateSubscription(start time.Time, minCapacity *int, now time.Time) error {
	start = start.UTC()
	if start.Year() < 1 || start.Year() > 9999 || !start.After(now) || start.Second() != 0 || start.Nanosecond() != 0 {
		return fmt.Errorf("%w: start must be a future whole minute", ErrInvalidRequest)
	}
	if minCapacity != nil && *minCapacity < 1 {
		return fmt.Errorf("%w: minCapacity must be positive", ErrInvalidRequest)
	}
	return nil
}

type Subscription struct {
	ID    string    `json:"id"`
	Start time.Time `json:"start"`
	RoomFilter
	CreatedAt  time.Time  `json:"createdAt"`
	NotifiedAt *time.Time `json:"notifiedAt,omitempty"`
}

type AvailabilityNotice struct {
	SubscriptionID string    `json:"subscriptionId"`
	RoomID         string    `json:"roomId"`
	SlotID         string    `json:"slotId"`
	Start          time.Time `json:"start"`
	CreatedAt      time.Time `json:"createdAt"`
}
