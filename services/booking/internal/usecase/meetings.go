package usecase

import (
	"context"
	"fmt"
	"slices"
	"time"

	"room-booking/services/booking/internal/domain"
)

func (u *Bookings) CheckIn(ctx context.Context, userID, bookingID string) (domain.Booking, error) {
	return u.repo.CheckIn(ctx, userID, bookingID)
}

func (u *Bookings) Calendar(ctx context.Context, userID string) ([]domain.CalendarEntry, error) {
	return u.repo.Calendar(ctx, userID)
}

func (u *Bookings) PreviewSeries(ctx context.Context, spec domain.WeeklySeries) ([]domain.SeriesOccurrence, error) {
	dates, err := spec.Dates()
	if err != nil {
		return nil, err
	}
	if !spec.Start.After(time.Now()) {
		return nil, domain.ErrPastSlot
	}
	return u.repo.PreviewSeries(ctx, spec.RoomID, dates)
}

func (u *Bookings) ConfirmSeries(ctx context.Context, userID, key string, spec domain.WeeklySeries, selected []time.Time) (domain.SeriesResult, error) {
	spec.Start, spec.Until = spec.Start.UTC(), spec.Until.UTC()
	dates, err := spec.Dates()
	if err != nil {
		return domain.SeriesResult{}, err
	}
	if len(selected) == 0 || len(selected) > len(dates) {
		return domain.SeriesResult{}, fmt.Errorf("%w: select dates from the weekly series", domain.ErrInvalidRequest)
	}
	picks := make(map[time.Time]bool, len(selected))
	for _, day := range selected {
		picks[day.UTC()] = true
	}
	ordered := make([]time.Time, 0, len(selected))
	for _, day := range dates {
		if picks[day] {
			ordered = append(ordered, day)
		}
	}
	if len(ordered) != len(selected) {
		return domain.SeriesResult{}, fmt.Errorf("%w: selected dates must be distinct occurrences in this series", domain.ErrInvalidRequest)
	}
	return u.repo.ConfirmSeries(ctx, userID, key, spec, ordered)
}

func (u *Bookings) PreviewCancelFollowing(ctx context.Context, userID, bookingID string) ([]string, error) {
	return u.repo.PreviewCancelFollowing(ctx, userID, bookingID)
}

func (u *Bookings) CancelFollowing(ctx context.Context, userID, bookingID string, expected []string) (int, error) {
	if len(expected) > domain.MaxSeriesOccurrences || !slices.Contains(expected, bookingID) {
		return 0, fmt.Errorf("%w: expected 1 to %d bookingIds including the selected booking", domain.ErrInvalidRequest, domain.MaxSeriesOccurrences)
	}
	sorted := slices.Clone(expected)
	slices.Sort(sorted)
	if len(slices.Compact(sorted)) != len(expected) {
		return 0, fmt.Errorf("%w: bookingIds must be distinct", domain.ErrInvalidRequest)
	}
	return u.repo.CancelFollowing(ctx, userID, bookingID, sorted)
}
