package usecase

import (
	"context"
	"fmt"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/repository"
)

type Bookings struct {
	repo repository.BookingRepository
}

func (u *Bookings) Reschedule(ctx context.Context, userID, bookingID, fromSlotID, slotID string) (domain.Booking, error) {
	return u.repo.Reschedule(ctx, userID, bookingID, fromSlotID, slotID)
}

func NewBookings(repo repository.BookingRepository) *Bookings {
	return &Bookings{repo: repo}
}

func (u *Bookings) CreateBooking(ctx context.Context, userID string, req domain.BookingRequest) (domain.Booking, error) {
	return u.repo.CreateBooking(ctx, userID, req)
}

func (u *Bookings) CancelBooking(ctx context.Context, userID, bookingID string) (domain.Booking, error) {
	return u.repo.CancelBooking(ctx, userID, bookingID)
}

func (u *Bookings) MyBookings(ctx context.Context, userID string, includeOngoing bool) ([]domain.PersonalBookingDetails, error) {
	return u.repo.MyBookings(ctx, userID, includeOngoing)
}

func (u *Bookings) Bookings(ctx context.Context, page, pageSize int) ([]domain.BookingDetails, int, error) {
	if page < 1 || pageSize < 1 || pageSize > 100 {
		return nil, 0, fmt.Errorf("%w: invalid page or pageSize (maximum pageSize is 100)", domain.ErrInvalidRequest)
	}
	return u.repo.Bookings(ctx, page, pageSize)
}
