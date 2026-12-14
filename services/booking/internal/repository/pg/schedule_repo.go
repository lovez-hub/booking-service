package pg

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"room-booking/services/booking/internal/domain"
)

func (s *Store) GetSchedule(ctx context.Context, roomID string) (domain.Schedule, error) {
	schedule := domain.Schedule{RoomID: roomID}
	err := s.pool.QueryRow(ctx, `SELECT id, days_of_week, to_char(start_time, 'HH24:MI'), to_char(end_time, 'HH24:MI')
		FROM schedules WHERE room_id = $1`, roomID).Scan(&schedule.ID, &schedule.DaysOfWeek, &schedule.StartTime, &schedule.EndTime)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := s.SlotsVersion(ctx, roomID); err != nil {
			return domain.Schedule{}, err
		}
		return domain.Schedule{}, domain.ErrScheduleNotFound
	}
	if err != nil {
		return domain.Schedule{}, err
	}
	return schedule, nil
}

func (s *Store) CreateSchedule(ctx context.Context, input domain.Schedule) (domain.Schedule, error) {
	return s.saveSchedule(ctx, input, true)
}

func (s *Store) UpdateSchedule(ctx context.Context, input domain.Schedule) (domain.Schedule, error) {
	return s.saveSchedule(ctx, input, false)
}

func (s *Store) saveSchedule(ctx context.Context, input domain.Schedule, create bool) (domain.Schedule, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockRoomAvailability(ctx, tx, input.RoomID); err != nil {
			return err
		}
		query := `UPDATE schedules SET days_of_week=$2, start_time=$3::text::time, end_time=$4::text::time
			WHERE room_id=$1 AND (days_of_week,start_time,end_time) IS DISTINCT FROM ($2, $3::text::time, $4::text::time)
			RETURNING id`
		if create {
			query = `INSERT INTO schedules(room_id,days_of_week,start_time,end_time) VALUES ($1,$2,$3::text::time,$4::text::time)
				ON CONFLICT (room_id) DO NOTHING RETURNING id`
		}
		err := tx.QueryRow(ctx, query, input.RoomID, input.DaysOfWeek, input.StartTime, input.EndTime).Scan(&input.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			if create {
				return domain.ErrScheduleExists
			}
			// An identical PUT returns the same resource without advancing the cache revision.
			err = tx.QueryRow(ctx, "SELECT id FROM schedules WHERE room_id=$1", input.RoomID).Scan(&input.ID)
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrScheduleNotFound
			}
			return err
		}
		if err != nil {
			return err
		}
		var conflict bool
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM slots s JOIN bookings b ON b.slot_id=s.id
			WHERE s.room_id=$1 AND s.ends_at>statement_timestamp() AND b.status='active'
			  AND NOT schedule_includes($2::int[], $3::text::time, $4::text::time, s.starts_at))`,
			input.RoomID, input.DaysOfWeek, input.StartTime, input.EndTime).Scan(&conflict)
		if err != nil {
			return err
		}
		if conflict {
			return domain.ErrScheduleConflict
		}
		// Serialize this rare range change with signups, including subscriptions
		// beyond the prefetched week, before either side generates missing slots.
		if _, err := tx.Exec(ctx, "LOCK TABLE room_subscriptions IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, generateSlotsSQL, input.RoomID, nil, windowDays); err != nil {
			return err
		}
		return matchScheduleSubscriptions(ctx, tx, input.RoomID)
	})
	if err != nil {
		return domain.Schedule{}, err
	}
	return input, nil
}

func matchScheduleSubscriptions(ctx context.Context, tx pgx.Tx, roomID string) error {
	rows, err := tx.Query(ctx, `SELECT DISTINCT sub.starts_at FROM room_subscriptions sub JOIN schedules sc ON sc.room_id=$1
		WHERE sub.removed_at IS NULL AND sub.notified_at IS NULL AND sub.starts_at>statement_timestamp()
		  AND schedule_includes(sc.days_of_week, sc.start_time, sc.end_time, sub.starts_at) ORDER BY sub.starts_at`, roomID)
	if err != nil {
		return err
	}
	starts, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil || len(starts) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO slots(room_id,starts_at,ends_at)
		SELECT $1, start, start + interval '30 minutes' FROM unnest($2::timestamptz[]) start
		ORDER BY start ON CONFLICT (room_id,starts_at) DO NOTHING`, roomID, starts)
	if err != nil {
		return err
	}
	return matchSubscriptions(ctx, tx, starts)
}
