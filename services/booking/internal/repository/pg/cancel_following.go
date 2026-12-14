package pg

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"room-booking/services/booking/internal/domain"
)

type cancellationSet struct {
	eligible         bool
	activeIDs        []string
	alreadyCancelled int
}

// Read the anchor and its current tail in a single snapshot, including moved occurrences.
func readCancellationSet(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, userID, bookingID string, expected []string) (cancellationSet, error) {
	var set cancellationSet
	var owner string
	var series bool
	err := db.QueryRow(ctx, `SELECT anchor.user_id, anchor.series_id IS NOT NULL,
		anchor.status = 'active' AND first.starts_at > statement_timestamp(),
		ARRAY(SELECT b.id::text FROM bookings b JOIN slots s ON s.id = b.slot_id
			WHERE b.series_id = anchor.series_id AND b.user_id = $2 AND b.status = 'active'
			AND s.starts_at >= first.starts_at AND s.starts_at > statement_timestamp() ORDER BY b.id),
		(SELECT count(*) FROM bookings b WHERE b.series_id = anchor.series_id AND b.user_id = $2
			AND b.id = ANY($3::uuid[]) AND b.status = 'cancelled')
		FROM bookings anchor JOIN slots first ON first.id = anchor.slot_id WHERE anchor.id = $1`,
		bookingID, userID, expected).Scan(&owner, &series, &set.eligible, &set.activeIDs, &set.alreadyCancelled)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return set, domain.ErrBookingNotFound
	case err != nil:
		return set, err
	case owner != userID:
		return set, domain.ErrForbidden
	case !series:
		return set, fmt.Errorf("%w: booking is not part of a series", domain.ErrInvalidRequest)
	default:
		return set, nil
	}
}

func (s *Store) PreviewCancelFollowing(ctx context.Context, userID, bookingID string) ([]string, error) {
	set, err := readCancellationSet(ctx, s.pool, userID, bookingID, nil)
	if err != nil {
		return nil, err
	}
	if !set.eligible {
		return nil, domain.ErrSeriesChanged
	}
	return set.activeIDs, nil
}

// expected contains the sorted, distinct UUIDs from the confirmation.
func (s *Store) CancelFollowing(ctx context.Context, userID, bookingID string, expected []string) (int, error) {
	var count int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// All members are inserted in the series-creation transaction. Lock even earlier
		// members: rescheduling one can move it across the selected cutoff.
		if _, err := tx.Exec(ctx, `SELECT b.id FROM bookings b WHERE b.user_id=$2 AND b.series_id =
			(SELECT series_id FROM bookings WHERE id=$1 AND user_id=$2)
			ORDER BY b.id FOR NO KEY UPDATE OF b`, bookingID, userID); err != nil {
			return err
		}
		set, err := readCancellationSet(ctx, tx, userID, bookingID, expected)
		if err != nil {
			return err
		}
		if len(expected) > 0 && set.alreadyCancelled == len(expected) {
			return nil
		}
		if !set.eligible || !slices.Equal(expected, set.activeIDs) {
			return domain.ErrSeriesChanged
		}
		// The availability triggers update each affected room. Acquire those locks in the
		// same order as a cross-room reschedule, including when a series spans rooms.
		if _, err := tx.Exec(ctx, `SELECT r.id FROM rooms r WHERE r.id IN (
			SELECT s.room_id FROM bookings b JOIN slots s ON s.id=b.slot_id WHERE b.id=ANY($1::uuid[]))
			ORDER BY r.id FOR NO KEY UPDATE`, expected); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE bookings b SET status='cancelled', conference_link=NULL
			FROM slots s WHERE b.slot_id=s.id AND s.starts_at > statement_timestamp()
			AND b.user_id=$1 AND b.status='active' AND b.id=ANY($2::uuid[])`, userID, expected)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != int64(len(expected)) {
			return domain.ErrSeriesChanged
		}
		count = len(expected)
		return nil
	})
	return count, err
}
