// Package repository defines the storage operations used by booking use cases.
package repository

import (
	"context"
	"time"

	"room-booking/services/booking/internal/domain"
)

type RoomRepository interface {
	Alternatives(ctx context.Context, start, end time.Time, filter domain.RoomFilter, limit int) ([]domain.RoomMatch, error)
	CreateRoom(ctx context.Context, input domain.RoomInput) (domain.Room, error)
	Rooms(ctx context.Context, filter domain.RoomFilter) ([]domain.Room, error)
	Search(ctx context.Context, start time.Time, filter domain.RoomFilter) ([]domain.RoomMatch, error)
	CreateSchedule(ctx context.Context, schedule domain.Schedule) (domain.Schedule, error)
	GetSchedule(ctx context.Context, roomID string) (domain.Schedule, error)
	UpdateSchedule(ctx context.Context, schedule domain.Schedule) (domain.Schedule, error)
	Slots(ctx context.Context, roomID string, day time.Time) ([]domain.Slot, error)
}
