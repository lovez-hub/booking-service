package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"room-booking/services/booking/internal/domain"
)

const closureColumns = "id, room_id, starts_at, ends_at, reason"

func scanClosure(row pgx.Row) (domain.Closure, error) {
	var c domain.Closure
	err := row.Scan(&c.ID, &c.RoomID, &c.Start, &c.End, &c.Reason)
	c.Start, c.End = c.Start.UTC(), c.End.UTC()
	return c, err
}

// Claim room locks before locking any slot rows. Reopening may match a waitlist
// entry that takes a foreign-key lock on the same slot.
func lockSlotRooms(ctx context.Context, tx pgx.Tx, slotIDs ...string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('room-closures:' || room_id::text,0))
		FROM (SELECT DISTINCT room_id FROM slots WHERE id=ANY($1::uuid[]) ORDER BY room_id) rooms`, slotIDs)
	return err
}

func lockRoomAvailability(ctx context.Context, tx pgx.Tx, room string) error {
	var exists bool
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('room-closures:' || $1::text,0))", room); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM rooms WHERE id=$1)", room).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return domain.ErrRoomNotFound
	}
	return nil
}

func (s *Store) CloseRoom(ctx context.Context, adminID, key string, c domain.Closure) (domain.Closure, error) {
	var saved domain.Closure
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if key != "" {
			// Serialize the key even when competing requests refer to different rooms.
			_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "closure-request:"+adminID+":"+key)
			if err != nil {
				return err
			}
			saved, err = scanClosure(tx.QueryRow(ctx, `SELECT closure_id, room_id, starts_at, ends_at, reason
				FROM room_closure_requests WHERE admin_id=$1 AND request_key=$2`, adminID, key))
			if err == nil {
				if saved.RoomID != c.RoomID || !saved.Start.Equal(c.Start) || !saved.End.Equal(c.End) || saved.Reason != c.Reason {
					return domain.ErrIdempotencyConflict
				}
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		var err error
		saved, err = closeInterval(ctx, tx, c)
		if err != nil || key == "" {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO room_closure_requests
			(admin_id, request_key, closure_id, room_id, starts_at, ends_at, reason) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			adminID, key, saved.ID, saved.RoomID, saved.Start, saved.End, saved.Reason)
		return err
	})
	return saved, err
}

func closeInterval(ctx context.Context, tx pgx.Tx, c domain.Closure) (domain.Closure, error) {
	if err := lockRoomAvailability(ctx, tx, c.RoomID); err != nil {
		return domain.Closure{}, err
	}
	var future bool
	if err := tx.QueryRow(ctx, "SELECT $1::timestamptz > clock_timestamp()", c.End).Scan(&future); err != nil {
		return domain.Closure{}, err
	}
	if !future {
		return domain.Closure{}, fmt.Errorf("%w: the repair interval has already ended", domain.ErrInvalidRequest)
	}
	saved, err := scanClosure(tx.QueryRow(ctx, "SELECT "+closureColumns+" FROM room_closures WHERE room_id=$1 AND starts_at=$2 AND ends_at=$3", c.RoomID, c.Start, c.End))
	if err == nil {
		if saved.Reason != c.Reason {
			return domain.Closure{}, domain.ErrClosureConflict
		}
		return saved, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Closure{}, err
	}
	saved, err = scanClosure(tx.QueryRow(ctx, "INSERT INTO room_closures(room_id,starts_at,ends_at,reason) VALUES ($1,$2,$3,$4) RETURNING "+closureColumns, c.RoomID, c.Start, c.End, c.Reason))
	if err != nil {
		return domain.Closure{}, err
	}
	_, err = tx.Exec(ctx, "UPDATE rooms SET availability_version=availability_version+1 WHERE id=$1", c.RoomID)
	return saved, err
}

func (s *Store) Closures(ctx context.Context, room string) ([]domain.Closure, error) {
	if _, err := s.SlotsVersion(ctx, room); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT "+closureColumns+" FROM room_closures WHERE room_id=$1 AND ends_at > statement_timestamp() ORDER BY starts_at,id", room)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Closure, error) { return scanClosure(row) })
}

func (s *Store) AffectedBookings(ctx context.Context, room, id string) ([]domain.AffectedBooking, error) {
	var bookings []domain.AffectedBooking
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		c, err := scanClosure(tx.QueryRow(ctx, "SELECT "+closureColumns+" FROM room_closures WHERE room_id=$1 AND id=$2", room, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrClosureNotFound
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT b.id,s.id,b.user_id,s.starts_at,s.ends_at,NULLIF(r.capacity,0),r.building,r.equipment
			FROM slots s JOIN rooms r ON r.id=s.room_id JOIN bookings b ON b.slot_id=s.id AND b.status='active'
			WHERE s.room_id=$1 AND s.starts_at<$3 AND s.ends_at>$2 ORDER BY s.starts_at,b.id`, room, c.Start, c.End)
		if err != nil {
			return err
		}
		bookings, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.AffectedBooking, error) {
			var b domain.AffectedBooking
			err := row.Scan(&b.BookingID, &b.SlotID, &b.UserID, &b.Start, &b.End, &b.Filter.MinCapacity, &b.Filter.Building, &b.Filter.Equipment)
			b.Start, b.End = b.Start.UTC(), b.End.UTC()
			return b, err
		})
		return err
	})
	return bookings, err
}

func (s *Store) ReopenRoom(ctx context.Context, room, id string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockRoomAvailability(ctx, tx, room); err != nil {
			return err
		}
		c, err := scanClosure(tx.QueryRow(ctx, "DELETE FROM room_closures WHERE room_id=$1 AND id=$2 RETURNING "+closureColumns, room, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// An early reopening can release previously unmaterialized dates. Serialize
		// this rare range operation with signups so that neither side misses a match.
		if _, err = tx.Exec(ctx, "LOCK TABLE room_subscriptions IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT DISTINCT starts_at FROM room_subscriptions WHERE removed_at IS NULL AND notified_at IS NULL
			AND starts_at > statement_timestamp() AND starts_at < $2 AND starts_at + interval '30 minutes' > $1`, c.Start, c.End)
		if err != nil {
			return err
		}
		starts, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
		if err != nil {
			return err
		}
		if len(starts) > 0 {
			if err := matchSubscriptions(ctx, tx, starts); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "UPDATE rooms SET availability_version=availability_version+1 WHERE id=$1", room)
		return err
	})
}
