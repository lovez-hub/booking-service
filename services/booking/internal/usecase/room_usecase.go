// Package usecase coordinates business rules and storage operations.
package usecase

import (
	"context"
	"fmt"
	"time"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/repository"
)

type Rooms struct {
	repo repository.RoomRepository
}

func NewRooms(repo repository.RoomRepository) *Rooms {
	return &Rooms{repo: repo}
}

func (u *Rooms) CreateRoom(ctx context.Context, input domain.RoomInput) (domain.Room, error) {
	input, err := input.Normalized()
	if err != nil {
		return domain.Room{}, err
	}
	return u.repo.CreateRoom(ctx, input)
}

func (u *Rooms) Rooms(ctx context.Context, filter domain.RoomFilter) ([]domain.Room, error) {
	filter, err := filter.Normalized()
	if err != nil {
		return nil, err
	}
	return u.repo.Rooms(ctx, filter)
}

func (u *Rooms) Alternatives(ctx context.Context, start, end time.Time, filter domain.RoomFilter, limit int) ([]domain.RoomMatch, error) {
	start, end = start.UTC(), end.UTC()
	if !start.After(time.Now()) || !end.After(start) || end.Year() > 9999 || end.Sub(start) > 7*24*time.Hour {
		return nil, fmt.Errorf("%w: expected a future interval of up to seven days", domain.ErrInvalidRequest)
	}
	if limit < 1 || limit > 10 {
		return nil, fmt.Errorf("%w: limit must be between 1 and 10", domain.ErrInvalidRequest)
	}
	filter, err := filter.Normalized()
	if err != nil {
		return nil, err
	}
	return u.repo.Alternatives(ctx, start, end, filter, limit)
}

func (u *Rooms) Search(ctx context.Context, start time.Time, filter domain.RoomFilter) ([]domain.RoomMatch, error) {
	start = start.UTC()
	if start.Year() < 1 || start.Year() > 9999 || !start.After(time.Now()) {
		return nil, fmt.Errorf("%w: start must be a future date and time", domain.ErrInvalidRequest)
	}
	filter, err := filter.Normalized()
	if err != nil {
		return nil, err
	}
	// All schedules start on whole minutes. Preserve exact matching even below PostgreSQL's timestamp precision.
	if start.Second() != 0 || start.Nanosecond() != 0 {
		return []domain.RoomMatch{}, nil
	}
	return u.repo.Search(ctx, start, filter)
}

func (u *Rooms) CreateSchedule(ctx context.Context, input domain.Schedule) (domain.Schedule, error) {
	schedule, err := input.ForCreation()
	if err != nil {
		return domain.Schedule{}, err
	}
	return u.repo.CreateSchedule(ctx, schedule)
}

func (u *Rooms) Slots(ctx context.Context, roomID string, day time.Time) ([]domain.Slot, error) {
	return u.repo.Slots(ctx, roomID, day.UTC())
}

func (u *Rooms) GetSchedule(ctx context.Context, roomID string) (domain.Schedule, error) {
	return u.repo.GetSchedule(ctx, roomID)
}

func (u *Rooms) UpdateSchedule(ctx context.Context, input domain.Schedule) (domain.Schedule, error) {
	schedule, err := input.ForCreation()
	if err != nil {
		return domain.Schedule{}, err
	}
	return u.repo.UpdateSchedule(ctx, schedule)
}
