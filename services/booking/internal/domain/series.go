package domain

import (
	"fmt"
	"time"
)

const MaxSeriesOccurrences = 26

type WeeklySeries struct {
	RoomID string
	Start  time.Time
	Until  time.Time
}

// Dates expands a half-hour meeting at the same UTC time every seven days.
func (s WeeklySeries) Dates() ([]time.Time, error) {
	first := s.Start.UTC()
	lastDay := s.Until.UTC()
	firstDay := first.Truncate(24 * time.Hour)
	if first.Year() < 1 || first.Year() > 9999 || lastDay.Year() < 1 || lastDay.Year() > 9999 ||
		first.Second() != 0 || first.Nanosecond() != 0 || lastDay.Before(firstDay) ||
		!lastDay.Before(firstDay.AddDate(0, 0, MaxSeriesOccurrences*7)) {
		return nil, fmt.Errorf("%w: choose a whole-minute start and an inclusive end date covering 1 to 26 weeks", ErrInvalidRequest)
	}
	var dates []time.Time
	for day := first; !day.Truncate(24 * time.Hour).After(lastDay); day = day.AddDate(0, 0, 7) {
		dates = append(dates, day)
	}
	return dates, nil
}

type SeriesOccurrence struct {
	Start     time.Time `json:"start"`
	Status    string    `json:"status"`
	SlotID    string    `json:"slotId,omitempty"`
	BookingID string    `json:"bookingId,omitempty"`
}

type SeriesResult struct {
	ID          string             `json:"id"`
	Occurrences []SeriesOccurrence `json:"occurrences"`
}
