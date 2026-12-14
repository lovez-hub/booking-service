package pg

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"room-booking/services/booking/internal/domain"
)

func (s *Store) Reschedule(ctx context.Context, userID, bookingID, fromSlotID, slotID string) (domain.Booking, error) {
	var booking domain.Booking
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockSlotRooms(ctx, tx, fromSlotID, slotID); err != nil {
			return err
		}
		// Slot rows serialize creators and movers. Order both locks before touching
		// the booking; two moves may name the same pair in opposite directions.
		rows, err := tx.Query(ctx, `SELECT id, starts_at FROM slots WHERE id IN ($1, $2) ORDER BY id FOR UPDATE`, fromSlotID, slotID)
		if err != nil {
			return err
		}
		starts := make(map[string]time.Time, 2)
		var id string
		var start time.Time
		_, err = pgx.ForEachRow(rows, []any{&id, &start}, func() error {
			starts[id] = start
			return nil
		})
		if err != nil {
			return err
		}
		booking, err = scanBooking(tx.QueryRow(ctx, "SELECT "+bookingColumns+" FROM bookings WHERE id = $1 FOR UPDATE", bookingID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrBookingNotFound
		}
		if err != nil {
			return err
		}
		if booking.UserID != userID {
			return domain.ErrForbidden
		}
		if booking.Status != "active" {
			return domain.ErrBookingInactive
		}
		if booking.SlotID != fromSlotID && booking.SlotID != slotID {
			return domain.ErrBookingChanged
		}
		target, ok := starts[slotID]
		if !ok {
			return domain.ErrSlotNotFound
		}
		if booking.SlotID == slotID {
			var future bool
			if err := tx.QueryRow(ctx, "SELECT $1::timestamptz > clock_timestamp()", target).Scan(&future); err != nil {
				return err
			}
			if !future {
				return domain.ErrPastSlot
			}
			return nil
		}
		booking, err = scanBooking(tx.QueryRow(ctx, `UPDATE bookings
			SET initial_slot_id = coalesce(initial_slot_id, slot_id), slot_id = $2
			WHERE id = $1 AND least($3::timestamptz, $4::timestamptz) > clock_timestamp()
			RETURNING `+bookingColumns, bookingID, slotID, starts[fromSlotID], target))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrPastSlot
		}
		var conflict *pgconn.PgError
		if errors.As(err, &conflict) && conflict.Code == "23505" && conflict.ConstraintName == "bookings_active_slot" {
			return &domain.OccupiedSlot{Start: target.UTC()}
		}
		return err
	})
	return booking, slotGuardError(err)
}
