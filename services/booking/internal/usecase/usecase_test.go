package usecase_test

import (
	"context"
	"errors"
	"testing"

	"room-booking/internal/identity"
	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/repository"
	"room-booking/services/booking/internal/usecase"
)

func TestDummyIdentity(t *testing.T) {
	for _, want := range []domain.Identity{
		{UserID: domain.AdminID, Role: identity.RoleAdmin},
		{UserID: domain.UserID, Role: identity.RoleUser},
	} {
		for range 2 {
			got, err := usecase.DummyIdentity(want.Role)
			if err != nil || got != want {
				t.Fatalf("identity = %+v, %v; want %+v", got, err, want)
			}
		}
	}
	if _, err := usecase.DummyIdentity("other"); !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatalf("unsupported role: %v", err)
	}
}

type pageRepository struct {
	repository.BookingRepository
	page, size int
}

func (r *pageRepository) Bookings(_ context.Context, page, size int) ([]domain.BookingDetails, int, error) {
	r.page, r.size = page, size
	return []domain.BookingDetails{{Booking: domain.Booking{ID: "reservation"}}}, 150, nil
}

func TestBookingPagination(t *testing.T) {
	for _, tt := range []struct{ page, size int }{{0, 20}, {1, 0}, {1, 101}} {
		_, _, err := usecase.NewBookings(nil).Bookings(t.Context(), tt.page, tt.size)
		if !errors.Is(err, domain.ErrInvalidRequest) {
			t.Fatalf("page %d, size %d: error = %v", tt.page, tt.size, err)
		}
	}
	repo := new(pageRepository)
	rows, total, err := usecase.NewBookings(repo).Bookings(t.Context(), 2, 100)
	if err != nil || total != 150 || len(rows) != 1 || rows[0].ID != "reservation" || repo.page != 2 || repo.size != 100 {
		t.Fatalf("second page = %+v, total %d, error %v", rows, total, err)
	}
}

func TestRejectInvalidRoomAndScheduleBeforeWriting(t *testing.T) {
	rooms := usecase.NewRooms(nil)
	if _, err := rooms.CreateRoom(t.Context(), domain.RoomInput{Name: " "}); !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatalf("blank room name: %v", err)
	}
	if _, err := rooms.CreateSchedule(t.Context(), domain.Schedule{}); !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatalf("missing weekdays: %v", err)
	}
	if _, err := rooms.UpdateSchedule(t.Context(), domain.Schedule{}); !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatalf("update with missing weekdays: %v", err)
	}
}
