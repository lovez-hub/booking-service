package pg

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"room-booking/services/booking/internal/domain"
)

const windowDays = 7

// A nil room selects all schedules; a nil date starts at the current UTC day.
// The ordering is shared by the background and request paths to avoid opposite
// lock orders when they materialize overlapping dates.
const missingSlotsSQL = `
	SELECT s.room_id, slot_start AT TIME ZONE 'UTC', (slot_start + interval '30 minutes') AT TIME ZONE 'UTC'
	FROM schedules s
	CROSS JOIN generate_series(0, $3::int - 1) AS offsets(day_offset)
	CROSS JOIN LATERAL (
		SELECT COALESCE($2::date, (statement_timestamp() AT TIME ZONE 'UTC')::date) + day_offset AS day
	) AS dates
	CROSS JOIN LATERAL generate_series(day + s.start_time, day + s.end_time - interval '30 minutes',
		interval '30 minutes') AS times(slot_start)
	WHERE ($1::uuid IS NULL OR s.room_id = $1)
	  AND extract(isodow FROM day)::int = ANY(s.days_of_week)
	  AND NOT EXISTS (
		SELECT 1 FROM slots existing WHERE existing.room_id = s.room_id
		AND existing.starts_at = slot_start AT TIME ZONE 'UTC'
	  )`

const generateSlotsSQL = "INSERT INTO slots (room_id, starts_at, ends_at) " + missingSlotsSQL + `
	ORDER BY s.room_id, slot_start
	ON CONFLICT (room_id, starts_at) DO NOTHING`

func (s *Store) EnsureWindow(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, generateSlotsSQL, nil, nil, windowDays)
	return err
}

func (s *Store) SlotsVersion(ctx context.Context, roomID string) (int64, error) {
	var version int64
	err := s.pool.QueryRow(ctx, "SELECT availability_version FROM rooms WHERE id = $1", roomID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrRoomNotFound
	}
	return version, err
}

func readAvailable[T any](ctx context.Context, s *Store, roomID *string, day time.Time, days int, read func(pgx.Tx) ([]T, error)) ([]T, error) {
	const maxAttempts = 3
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead}
	for attempt := 1; ; attempt++ {
		var result []T
		err := pgx.BeginTxFunc(ctx, s.pool, opts, func(tx pgx.Tx) error {
			var exists, missing bool
			err := tx.QueryRow(ctx, "SELECT $1::uuid IS NULL OR EXISTS(SELECT 1 FROM rooms WHERE id=$1), EXISTS("+missingSlotsSQL+")",
				roomID, day, days).Scan(&exists, &missing)
			if err != nil {
				return err
			}
			if !exists {
				return domain.ErrRoomNotFound
			}
			if missing {
				if _, err := tx.Exec(ctx, generateSlotsSQL, roomID, day, days); err != nil {
					return err
				}
			}
			result, err = read(tx)
			return err
		})
		if err == nil {
			return result, nil
		}
		var pgErr *pgconn.PgError
		if attempt == maxAttempts || !errors.As(err, &pgErr) || pgErr.Code != "40001" {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
}

func (s *Store) Slots(ctx context.Context, roomID string, date time.Time) ([]domain.Slot, error) {
	day := date.UTC().Truncate(24 * time.Hour)
	return readAvailable(ctx, s, &roomID, day, 1, func(tx pgx.Tx) ([]domain.Slot, error) {
		rows, err := tx.Query(ctx, `SELECT s.id, s.starts_at, s.ends_at
		FROM scheduled_slots s WHERE s.room_id = $1 AND s.starts_at >= $2 AND s.starts_at < $3
		  AND NOT room_slot_closed(s.room_id,s.starts_at,s.ends_at)
		  AND NOT EXISTS (SELECT 1 FROM bookings b WHERE b.slot_id = s.id AND b.status = 'active')
		ORDER BY s.starts_at`, roomID, day, day.AddDate(0, 0, 1))
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Slot, error) {
			var slot domain.Slot
			err := row.Scan(&slot.ID, &slot.Start, &slot.End)
			slot.RoomID, slot.Start, slot.End = roomID, slot.Start.UTC(), slot.End.UTC()
			return slot, err
		})
	})
}
