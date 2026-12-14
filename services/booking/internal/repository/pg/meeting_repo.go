package pg

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"room-booking/services/booking/internal/domain"
)

func (s *Store) CheckIn(ctx context.Context, userID, bookingID string) (domain.Booking, error) {
	var b domain.Booking
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		b, err = scanBooking(tx.QueryRow(ctx, "SELECT "+bookingColumns+" FROM bookings WHERE id=$1 FOR UPDATE", bookingID))
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return domain.ErrBookingNotFound
		case err != nil:
			return err
		case b.UserID != userID:
			return domain.ErrForbidden
		case b.Status != "active":
			return domain.ErrCheckInUnavailable
		case b.CheckedInAt != nil:
			return nil
		}
		// This statement starts after the booking lock is acquired.
		b, err = scanBooking(tx.QueryRow(ctx, `UPDATE bookings SET checked_in_at=statement_timestamp()
			WHERE id=$1 AND EXISTS (SELECT 1 FROM slots WHERE id=bookings.slot_id
			    AND starts_at <= statement_timestamp() AND ends_at > statement_timestamp())
			RETURNING `+bookingColumns, bookingID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrCheckInUnavailable
		}
		return err
	})
	return b, err
}

func (s *Store) PreviewSeries(ctx context.Context, roomID string, dates []time.Time) ([]domain.SeriesOccurrence, error) {
	var result []domain.SeriesOccurrence
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		result, err = seriesAvailability(ctx, tx, roomID, dates, false)
		return err
	})
	return result, err
}

// Generate complete days with the same SQL as individual slot lookup. Only dates
// in this weekly series are touched. Confirmations lock target slots before writing.
func seriesAvailability(ctx context.Context, tx pgx.Tx, roomID string, dates []time.Time, lock bool) ([]domain.SeriesOccurrence, error) {
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM rooms WHERE id=$1)", roomID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, domain.ErrRoomNotFound
	}
	if lock {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtextextended('room-closures:' || $1::text,0))", roomID); err != nil {
			return nil, err
		}
	}
	batch := &pgx.Batch{}
	for _, date := range dates {
		batch.Queue(generateSlotsSQL, roomID, date, 1)
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return nil, err
	}
	if lock {
		// A separate following statement observes bookings committed while waiting.
		if _, err := tx.Exec(ctx, `SELECT id FROM slots WHERE room_id=$1 AND starts_at=ANY($2::timestamptz[])
			ORDER BY id FOR UPDATE`, roomID, dates); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query(ctx, `SELECT s.id, s.starts_at,
		CASE WHEN s.starts_at < clock_timestamp() THEN 'past'
		     WHEN room_slot_closed(s.room_id,s.starts_at,s.ends_at) THEN 'closed'
             WHEN EXISTS(SELECT 1 FROM bookings b WHERE b.slot_id=s.id AND b.status='active') THEN 'occupied'
		     ELSE 'available' END
		FROM scheduled_slots s WHERE s.room_id=$1 AND s.starts_at=ANY($2::timestamptz[])`, roomID, dates)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	slots := make(map[time.Time]domain.SeriesOccurrence, len(dates))
	for rows.Next() {
		var occ domain.SeriesOccurrence
		if err := rows.Scan(&occ.SlotID, &occ.Start, &occ.Status); err != nil {
			return nil, err
		}
		occ.Start = occ.Start.UTC()
		slots[occ.Start] = occ
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result := make([]domain.SeriesOccurrence, 0, len(dates))
	for _, date := range dates {
		occ, found := slots[date]
		if !found {
			occ = domain.SeriesOccurrence{Start: date, Status: "unscheduled"}
		}
		result = append(result, occ)
	}
	return result, nil
}

func (s *Store) ConfirmSeries(ctx context.Context, userID, key string, series domain.WeeklySeries, selected []time.Time) (domain.SeriesResult, error) {
	var result domain.SeriesResult
	spec, err := json.Marshal(struct {
		domain.WeeklySeries
		Selected []time.Time
	}{series, selected})
	if err != nil {
		return result, err
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO booking_series (user_id, request_key, request)
			VALUES ($1,$2,$3) ON CONFLICT (user_id,request_key) DO NOTHING RETURNING id`, userID, key, spec).Scan(&result.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			var same bool
			var snapshot []byte
			if err := tx.QueryRow(ctx, `SELECT request=$3::jsonb, result FROM booking_series
				WHERE user_id=$1 AND request_key=$2`, userID, key, spec).Scan(&same, &snapshot); err != nil {
				return err
			}
			if !same {
				return domain.ErrIdempotencyConflict
			}
			return json.Unmarshal(snapshot, &result)
		}
		if err != nil {
			return err
		}
		result.Occurrences, err = seriesAvailability(ctx, tx, series.RoomID, selected, true)
		if err != nil {
			return err
		}
		for i := range result.Occurrences {
			occ := &result.Occurrences[i]
			if occ.Status != "available" {
				continue
			}
			// Slot rows are locked, including against concurrent single bookings.
			err := tx.QueryRow(ctx, `INSERT INTO bookings(user_id, slot_id, series_id)
				SELECT $1, $2, $3 WHERE $4::timestamptz >= clock_timestamp()
				RETURNING id`, userID, occ.SlotID, result.ID, occ.Start).Scan(&occ.BookingID)
			if errors.Is(err, pgx.ErrNoRows) {
				occ.Status = "past"
				continue
			}
			if err != nil {
				return err
			}
			occ.Status = "booked"
		}
		_, err = tx.Exec(ctx, "UPDATE booking_series SET result=$2 WHERE id=$1", result.ID, result)
		return err
	})
	return result, err
}
