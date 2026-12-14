package domain

import (
	"fmt"
	"slices"
	"time"
)

type Schedule struct {
	ID         string
	RoomID     string
	DaysOfWeek []int
	StartTime  string
	EndTime    string
}

// ForCreation validates a schedule and returns the canonical value to persist.
func (s Schedule) ForCreation() (Schedule, error) {
	if s.DaysOfWeek == nil {
		return Schedule{}, fmt.Errorf("%w: daysOfWeek must be an array", ErrInvalidRequest)
	}
	for _, day := range s.DaysOfWeek {
		if day < 1 || day > 7 {
			return Schedule{}, fmt.Errorf("%w: daysOfWeek must contain weekdays from 1 through 7", ErrInvalidRequest)
		}
	}
	start, startErr := time.Parse("15:04", s.StartTime)
	end, endErr := time.Parse("15:04", s.EndTime)
	if startErr != nil || endErr != nil || !start.Before(end) {
		return Schedule{}, fmt.Errorf("%w: startTime and endTime must be valid UTC times in ascending order", ErrInvalidRequest)
	}

	s.ID = ""
	s.DaysOfWeek = slices.Clone(s.DaysOfWeek)
	slices.Sort(s.DaysOfWeek)
	s.DaysOfWeek = slices.Compact(s.DaysOfWeek)
	s.StartTime = start.Format("15:04")
	s.EndTime = end.Format("15:04")
	return s, nil
}
