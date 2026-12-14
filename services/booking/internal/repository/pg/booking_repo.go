package pg

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"room-booking/services/booking/internal/domain"
)

const bookingColumns = "id, slot_id, user_id, status, created_at, conference_link, checked_in_at, series_id"

func scanBooking(row pgx.Row) (domain.Booking, error) {
	var b domain.Booking
	err := row.Scan(&b.ID, &b.SlotID, &b.UserID, &b.Status, &b.CreatedAt, &b.ConferenceLink, &b.CheckedInAt, &b.SeriesID)
	b.CreatedAt = b.CreatedAt.UTC()
	return b, err
}

// replayCreation returns the original 201 representation even if the booking later changed.
func replayCreation(ctx context.Context, tx pgx.Tx, userID string, req domain.BookingRequest) (domain.Booking, bool, error) {
	// Serialize the first use even when two requests name different slots.
	// A hash collision can delay another request; the lookup always compares the full key.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", userID+":"+req.IdempotencyKey); err != nil {
		return domain.Booking{}, false, err
	}
	b := domain.Booking{UserID: userID, Status: "active"}
	var requested bool
	err := tx.QueryRow(ctx, `SELECT id, coalesce(initial_slot_id, slot_id), created_at, conference_requested FROM bookings
		WHERE user_id = $1 AND request_key = $2`, userID, req.IdempotencyKey).Scan(&b.ID, &b.SlotID, &b.CreatedAt, &requested)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Booking{}, false, nil
	}
	if err != nil {
		return domain.Booking{}, false, err
	}
	if b.SlotID != req.SlotID || requested != req.CreateConferenceLink {
		return domain.Booking{}, false, domain.ErrIdempotencyConflict
	}
	b.CreatedAt = b.CreatedAt.UTC()
	return b, true, nil
}

func (s *Store) CreateBooking(ctx context.Context, userID string, req domain.BookingRequest) (domain.Booking, error) {
	var b domain.Booking
	var enqueued bool
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if req.IdempotencyKey != "" {
			original, found, err := replayCreation(ctx, tx, userID, req)
			if err != nil || found {
				b = original
				return err
			}
		}
		if err := lockSlotRooms(ctx, tx, req.SlotID); err != nil {
			return err
		}
		var start time.Time
		err := tx.QueryRow(ctx, "SELECT starts_at FROM slots WHERE id = $1 FOR UPDATE", req.SlotID).Scan(&start)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrSlotNotFound
		}
		if err != nil {
			return err
		}
		// Check the database clock after waiting for any concurrent creator.
		b, err = scanBooking(tx.QueryRow(ctx, `INSERT INTO bookings (slot_id, user_id, request_key, conference_requested)
			SELECT $1, $2, NULLIF($4, ''), $5 WHERE $3::timestamptz >= clock_timestamp() RETURNING `+bookingColumns,
			req.SlotID, userID, start, req.IdempotencyKey, req.CreateConferenceLink))
		var pgErr *pgconn.PgError
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return domain.ErrPastSlot
		case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "bookings_active_slot":
			return domain.ErrSlotBooked
		}
		if err == nil && req.CreateConferenceLink {
			_, err = tx.Exec(ctx, "INSERT INTO conference_jobs (booking_id) VALUES ($1)", b.ID)
			enqueued = err == nil
		}
		return err
	})
	if err == nil && enqueued {
		// A single pending hint covers all committed jobs. Polling also recovers
		// work committed by another process or left behind during a restart.
		select {
		case s.conferenceWakeup <- struct{}{}:
		default:
		}
	}
	return b, slotGuardError(err)
}

func slotGuardError(err error) error {
	var guard *pgconn.PgError
	if errors.As(err, &guard) {
		switch guard.Code {
		case "P4001":
			return domain.ErrRoomClosed
		case "P4002":
			return domain.ErrSlotNotFound
		}
	}
	return err
}

func (s *Store) CancelBooking(ctx context.Context, userID, bookingID string) (domain.Booking, error) {
	b, err := scanBooking(s.pool.QueryRow(ctx, `UPDATE bookings SET status = 'cancelled', conference_link = NULL
		WHERE id = $1 AND user_id = $2 AND status = 'active' RETURNING `+bookingColumns, bookingID, userID))
	if !errors.Is(err, pgx.ErrNoRows) {
		return b, err
	}
	b, err = scanBooking(s.pool.QueryRow(ctx, "SELECT "+bookingColumns+" FROM bookings WHERE id = $1", bookingID))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return domain.Booking{}, domain.ErrBookingNotFound
	case err != nil:
		return domain.Booking{}, err
	case b.UserID != userID:
		return domain.Booking{}, domain.ErrForbidden
	default:
		return b, nil
	}
}

const bookingListColumns = `b.id, b.slot_id, b.user_id, b.status, b.created_at, b.conference_link, b.checked_in_at, b.series_id,
        r.id, r.name, s.starts_at, s.ends_at, b.conference_requested`
const bookingListFrom = ` FROM bookings b JOIN slots s ON s.id=b.slot_id JOIN rooms r ON r.id=s.room_id`

func bookingList(rows pgx.Rows, err error) ([]domain.BookingDetails, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.BookingDetails])
}

func (s *Store) MyBookings(ctx context.Context, userID string, includeOngoing bool) ([]domain.PersonalBookingDetails, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+bookingListColumns+`,
        jsonb_build_object('minCapacity', NULLIF(r.capacity,0), 'building', r.building, 'equipment', r.equipment),
        COALESCE((SELECT jsonb_agg(jsonb_build_object('id', c.id, 'start', c.starts_at, 'end', c.ends_at, 'reason', c.reason)
                                   ORDER BY c.starts_at, c.id)
                  FROM room_closures c WHERE b.status='active' AND c.room_id=s.room_id
                    AND c.ends_at > statement_timestamp() AND c.starts_at < s.ends_at AND s.starts_at < c.ends_at),
                 '[]'::jsonb)`+bookingListFrom+`
        WHERE b.user_id=$1 AND (s.starts_at >= statement_timestamp() OR ($2 AND s.ends_at > statement_timestamp()))
        ORDER BY s.starts_at, b.created_at DESC, b.id DESC`, userID, includeOngoing)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.PersonalBookingDetails])
}

func (s *Store) Bookings(ctx context.Context, page, pageSize int) ([]domain.BookingDetails, int, error) {
	items := []domain.BookingDetails{}
	var total int
	// The page and its total must describe the same snapshot.
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, s.pool, opts, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM bookings").Scan(&total); err != nil {
			return err
		}
		if total == 0 || page-1 > (total-1)/pageSize {
			return nil
		}
		var err error
		items, err = bookingList(tx.Query(ctx, "SELECT "+bookingListColumns+bookingListFrom+`
			ORDER BY b.created_at DESC, b.id DESC LIMIT $1 OFFSET $2`, pageSize, (page-1)*pageSize))
		return err
	})
	return items, total, err
}
