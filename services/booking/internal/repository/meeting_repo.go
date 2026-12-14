package repository

import (
	"context"
	"time"

	"room-booking/services/booking/internal/domain"
)

type MeetingRepository interface {
	PreviewCancelFollowing(ctx context.Context, userID, bookingID string) ([]string, error)
	CancelFollowing(ctx context.Context, userID, bookingID string, expected []string) (int, error)
	Calendar(ctx context.Context, userID string) ([]domain.CalendarEntry, error)
	CheckIn(ctx context.Context, userID, bookingID string) (domain.Booking, error)
	PreviewSeries(ctx context.Context, roomID string, dates []time.Time) ([]domain.SeriesOccurrence, error)
	ConfirmSeries(ctx context.Context, userID, key string, series domain.WeeklySeries, selected []time.Time) (domain.SeriesResult, error)
}
