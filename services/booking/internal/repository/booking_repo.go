package repository

import (
	"context"

	"room-booking/services/booking/internal/domain"
)

type BookingRepository interface {
	MeetingRepository
	Reschedule(ctx context.Context, userID, bookingID, fromSlotID, slotID string) (domain.Booking, error)
	CreateBooking(ctx context.Context, userID string, req domain.BookingRequest) (domain.Booking, error)
	CancelBooking(ctx context.Context, userID, bookingID string) (domain.Booking, error)
	MyBookings(ctx context.Context, userID string, includeOngoing bool) ([]domain.PersonalBookingDetails, error)
	Bookings(ctx context.Context, page, pageSize int) ([]domain.BookingDetails, int, error)
}
