package pg

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"room-booking/services/booking/internal/domain"
)

const roomColumns = "id, name, description, capacity, building, equipment, created_at"

// All room reads apply the same intersection of capacity, building and equipment.
const roomMatchesFilter = `($1::bigint IS NULL OR r.capacity >= $1)
	AND ($2::text IS NULL OR r.building_key = $2) AND r.equipment @> coalesce($3::text[], '{}')`

func scanRoom(row pgx.Row) (domain.Room, error) {
	var r domain.Room
	err := row.Scan(&r.ID, &r.Name, &r.Description, &r.Capacity, &r.Building, &r.Equipment, &r.CreatedAt)
	r.CreatedAt = r.CreatedAt.UTC()
	return r, err
}

func (s *Store) CreateRoom(ctx context.Context, input domain.RoomInput) (domain.Room, error) {
	return scanRoom(s.pool.QueryRow(ctx, `INSERT INTO rooms (name, description, capacity, building, building_key, equipment)
		VALUES ($1, $2, $3, $4, $5, coalesce($6::text[], '{}')) RETURNING `+roomColumns,
		input.Name, input.Description, input.Capacity, input.Building, domain.BuildingKey(input.Building), input.Equipment))
}

func (s *Store) Rooms(ctx context.Context, filter domain.RoomFilter) ([]domain.Room, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+roomColumns+" FROM rooms r WHERE "+roomMatchesFilter+" ORDER BY created_at, id",
		filter.MinCapacity, filter.Building, filter.Equipment)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Room, error) { return scanRoom(row) })
}

func (s *Store) RoomsVersion(ctx context.Context) (int64, error) {
	var count int64
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM rooms").Scan(&count)
	return count, err
}

func (s *Store) Search(ctx context.Context, start time.Time, filter domain.RoomFilter) ([]domain.RoomMatch, error) {
	return s.availableMatches(ctx, start, start, filter, nil)
}

func (s *Store) Alternatives(ctx context.Context, start, end time.Time, filter domain.RoomFilter, limit int) ([]domain.RoomMatch, error) {
	// Compare instants at PostgreSQL precision without rounding a caller's
	// nanosecond boundary onto a slot outside the requested half-open window.
	first := start.Truncate(time.Microsecond)
	if first.Before(start) {
		first = first.Add(time.Microsecond)
	}
	last := end.Add(-time.Nanosecond).Truncate(time.Microsecond)
	if last.Before(first) {
		return []domain.RoomMatch{}, nil
	}
	return s.availableMatches(ctx, first, last, filter, &limit)
}

func (s *Store) availableMatches(ctx context.Context, first, last time.Time, filter domain.RoomFilter, limit *int) ([]domain.RoomMatch, error) {
	// A schedule edit can add intervals within a previously materialized day.
	day := first.UTC().Truncate(24 * time.Hour)
	days := int(last.UTC().Truncate(24*time.Hour).Sub(day)/(24*time.Hour)) + 1
	var missing bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS("+missingSlotsSQL+")", nil, day, days).Scan(&missing)
	if err != nil {
		return nil, err
	}
	if missing {
		if _, err := s.pool.Exec(ctx, generateSlotsSQL, nil, day, days); err != nil {
			return nil, err
		}
	}
	// A separate statement sees slots committed by a concurrent generator.
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.name, r.description, r.capacity, r.building, r.equipment, r.created_at, s.id, s.starts_at, s.ends_at
		FROM rooms r JOIN scheduled_slots s ON s.room_id = r.id
		WHERE `+roomMatchesFilter+` AND s.starts_at BETWEEN $4 AND $5 AND s.starts_at >= statement_timestamp()
		  AND NOT room_slot_closed(s.room_id, s.starts_at, s.ends_at)
		  AND NOT EXISTS (SELECT 1 FROM bookings b WHERE b.slot_id = s.id AND b.status = 'active')
		ORDER BY s.starts_at, r.capacity NULLS LAST, r.name, r.id LIMIT $6`,
		filter.MinCapacity, filter.Building, filter.Equipment, first, last, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.RoomMatch, error) {
		var m domain.RoomMatch
		err := row.Scan(&m.Room.ID, &m.Room.Name, &m.Room.Description, &m.Room.Capacity, &m.Room.Building, &m.Room.Equipment, &m.Room.CreatedAt,
			&m.Slot.ID, &m.Slot.Start, &m.Slot.End)
		m.Slot.RoomID = m.Room.ID
		return m, err
	})
}
