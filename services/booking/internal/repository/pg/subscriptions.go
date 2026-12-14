package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"room-booking/services/booking/internal/domain"
)

const subscriptionColumns = "id, starts_at, min_capacity, building_key, equipment, created_at, notified_at"

func scanSubscription(row pgx.Row) (domain.Subscription, error) {
	var s domain.Subscription
	err := row.Scan(&s.ID, &s.Start, &s.MinCapacity, &s.Building, &s.Equipment, &s.CreatedAt, &s.NotifiedAt)
	s.Start, s.CreatedAt = s.Start.UTC(), s.CreatedAt.UTC()
	if s.NotifiedAt != nil {
		utc := s.NotifiedAt.UTC()
		s.NotifiedAt = &utc
	}
	return s, err
}

// Both signup and release delivery lock the affected starts in chronological order.
// Thus a cancellation cannot be consumed between checking and publishing a signup.
func lockSubscriptionTimes(ctx context.Context, tx pgx.Tx, starts []time.Time) error {
	// Take the table lock before either time locks or slot generation. Schedule
	// edits and reopenings serialize their range-wide matches with these writes.
	if _, err := tx.Exec(ctx, "LOCK TABLE room_subscriptions IN ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(
			'room-watches:' || extract(epoch FROM t)::bigint::text, 0))
		FROM (SELECT DISTINCT unnest($1::timestamptz[]) AS t ORDER BY t) times`, starts)
	return err
}

// A subscription stores its first suggested slot. Retrying a Kafka batch, or
// replaying an older release after the slot was taken, never creates a second notice.
func matchSubscriptions(ctx context.Context, tx pgx.Tx, starts []time.Time) error {
	_, err := tx.Exec(ctx, `UPDATE room_subscriptions dest
		SET matched_slot_id = available.id, notified_at = statement_timestamp()
		FROM room_subscriptions sub
		CROSS JOIN LATERAL (
			SELECT s.id FROM scheduled_slots s JOIN rooms r ON r.id = s.room_id
			WHERE s.starts_at = sub.starts_at AND (sub.min_capacity IS NULL OR r.capacity >= sub.min_capacity)
			  AND (sub.building_key IS NULL OR r.building_key = sub.building_key)
			  AND r.equipment @> sub.equipment AND NOT room_slot_closed(s.room_id, s.starts_at, s.ends_at)
			  AND NOT EXISTS (SELECT 1 FROM bookings b WHERE b.slot_id = s.id AND b.status = 'active')
			ORDER BY r.capacity NULLS LAST, r.name, r.id LIMIT 1
		) available
		WHERE sub.starts_at = ANY($1::timestamptz[]) AND sub.starts_at > statement_timestamp() AND sub.id = dest.id
		  AND sub.removed_at IS NULL AND sub.notified_at IS NULL
		  AND dest.removed_at IS NULL AND dest.notified_at IS NULL`, starts)
	return err
}

func (s *Store) Subscribe(ctx context.Context, userID string, start time.Time, filter domain.RoomFilter) (domain.Subscription, error) {
	start = start.UTC()
	filter, err := filter.Normalized()
	if err != nil {
		return domain.Subscription{}, err
	}
	if err := domain.ValidateSubscription(start, filter.MinCapacity, time.Now()); err != nil {
		return domain.Subscription{}, err
	}
	var sub domain.Subscription
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		starts := []time.Time{start}
		if err := lockSubscriptionTimes(ctx, tx, starts); err != nil {
			return err
		}
		// Subscriptions can target days outside the precomputed window.
		if _, err := tx.Exec(ctx, generateSlotsSQL, nil, start, 1); err != nil {
			return err
		}
		var id string
		err := tx.QueryRow(ctx, `INSERT INTO room_subscriptions (user_id, starts_at, min_capacity, building_key, equipment)
			SELECT $1, $2, $3, $4, $5 WHERE $2::timestamptz > clock_timestamp()
			ON CONFLICT (user_id, starts_at, min_capacity, building_key, equipment) WHERE removed_at IS NULL
			DO UPDATE SET min_capacity = excluded.min_capacity RETURNING id`, userID, start, filter.MinCapacity, filter.Building, filter.Equipment).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: start must be in the future", domain.ErrInvalidRequest)
		}
		if err != nil {
			return err
		}
		if err := matchSubscriptions(ctx, tx, starts); err != nil {
			return err
		}
		sub, err = scanSubscription(tx.QueryRow(ctx, "SELECT "+subscriptionColumns+" FROM room_subscriptions WHERE id=$1", id))
		return err
	})
	return sub, err
}

func (s *Store) Subscriptions(ctx context.Context, userID string) ([]domain.Subscription, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+subscriptionColumns+` FROM room_subscriptions
		WHERE user_id=$1 AND removed_at IS NULL ORDER BY starts_at DESC, id`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Subscription, error) { return scanSubscription(row) })
}

func (s *Store) Unsubscribe(ctx context.Context, userID, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE room_subscriptions SET removed_at = statement_timestamp()
		WHERE user_id=$1 AND id=$2 AND removed_at IS NULL`, userID, id)
	return err
}

func (s *Store) Notifications(ctx context.Context, userID string) ([]domain.AvailabilityNotice, error) {
	rows, err := s.pool.Query(ctx, `SELECT sub.id, sl.room_id, sl.id, sl.starts_at, sub.notified_at
		FROM room_subscriptions sub JOIN slots sl ON sl.id=sub.matched_slot_id
		WHERE sub.user_id=$1 ORDER BY sub.notified_at DESC, sub.id`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.AvailabilityNotice, error) {
		var n domain.AvailabilityNotice
		err := row.Scan(&n.SubscriptionID, &n.RoomID, &n.SlotID, &n.Start, &n.CreatedAt)
		n.Start, n.CreatedAt = n.Start.UTC(), n.CreatedAt.UTC()
		return n, err
	})
}

// NotifyReleasedSlots rechecks PostgreSQL for each affected future time. The
// event is a wakeup, not proof that a slot is still available.
func (s *Store) NotifyReleasedSlots(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT starts_at FROM slots
		WHERE id = ANY($1::uuid[]) AND starts_at > statement_timestamp() ORDER BY starts_at`, ids)
	if err != nil {
		return err
	}
	starts, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return err
	}
	if len(starts) == 0 {
		return nil
	}
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if err := lockSubscriptionTimes(ctx, tx, starts); err != nil {
			return err
		}
		return matchSubscriptions(ctx, tx, starts)
	})
}
