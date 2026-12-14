// Package outbox delivers committed booking changes from PostgreSQL to Kafka.
package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"room-booking/internal/events"
)

type PublishFunc func(context.Context, []events.BookingState) error

type Relay[T any] struct {
	pool     *pgxpool.Pool
	table    string
	claimSQL string
	scan     pgx.RowToFunc[T]
	eventID  func(T) string
	publish  func(context.Context, []T) error
}

func New(pool *pgxpool.Pool, publish PublishFunc) *Relay[events.BookingState] {
	return &Relay[events.BookingState]{
		pool: pool, table: "booking_outbox", claimSQL: claimBookingSQL, scan: scanBookingState,
		eventID: func(e events.BookingState) string { return e.EventID }, publish: publish,
	}
}

func scanBookingState(row pgx.CollectableRow) (events.BookingState, error) {
	var e events.BookingState
	err := row.Scan(&e.SchemaVersion, &e.EventID, &e.BookingID, &e.RoomID, &e.SlotID, &e.SlotStart,
		&e.Status, &e.Revision, &e.PreviousSlotID, &e.CheckedInAt)
	e.SlotStart = e.SlotStart.UTC()
	return e, err
}

// Each short claim transaction leases at most one revision per booking.
// The broker never holds a database connection or row lock while acknowledging a write.
const claimBookingSQL = `WITH candidates AS (
	SELECT pending.event_id FROM booking_outbox AS pending
	WHERE pending.lease_until <= statement_timestamp()
	AND NOT EXISTS (
		SELECT 1 FROM booking_outbox AS earlier
		WHERE earlier.booking_id = pending.booking_id AND earlier.revision < pending.revision
	)
	ORDER BY pending.queued_at, pending.event_id
	LIMIT 64 FOR UPDATE OF pending SKIP LOCKED
)
UPDATE booking_outbox AS o
SET lease_token = $1, lease_until = statement_timestamp() + interval '30 seconds'
FROM candidates WHERE o.event_id = candidates.event_id
RETURNING o.wire_version, o.event_id, o.booking_id, o.room_id, o.slot_id, o.slot_start,
	o.status, o.revision, coalesce(o.previous_slot_id::text, ''), o.checked_in_at`

// RunOnce publishes one batch and returns its size. An expired lease can cause
// redelivery with the same event ID and revision, including after a lost ACK.
func (r *Relay[T]) RunOnce(parent context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	token := uuid.New()
	rows, err := r.pool.Query(ctx, r.claimSQL, token)
	if err != nil {
		return 0, fmt.Errorf("claim events: %w", err)
	}
	batch, err := pgx.CollectRows(rows, r.scan)
	if err != nil || len(batch) == 0 {
		return 0, err
	}
	ids := make([]string, len(batch))
	for i := range batch {
		ids[i] = r.eventID(batch[i])
	}
	publishErr := r.publish(ctx, batch)
	finish, finishCancel := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
	defer finishCancel()
	if publishErr != nil {
		_, releaseErr := r.pool.Exec(finish, "UPDATE "+r.table+` SET lease_until = statement_timestamp() + interval '1 second', lease_token = NULL
			WHERE event_id = ANY($1::uuid[]) AND lease_token = $2`, ids, token)
		return 0, errors.Join(fmt.Errorf("publish outbox events: %w", publishErr), releaseErr)
	}
	result, err := r.pool.Exec(finish, "DELETE FROM "+r.table+" WHERE event_id = ANY($1::uuid[]) AND lease_token = $2", ids, token)
	if err != nil {
		return 0, fmt.Errorf("acknowledge published events: %w", err)
	}
	if result.RowsAffected() != int64(len(batch)) {
		return 0, errors.New("lease lost before acknowledging published events")
	}
	return len(batch), nil
}

// Run drains the queue until cancellation. Startup can precede the booking migration.
func (r *Relay[T]) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		n, err := r.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		delay := 250 * time.Millisecond
		if err != nil {
			slog.Warn("event delivery will retry", "queue", r.table, "error", err, "delay", backoff)
			delay = backoff
			backoff = min(10*time.Second, 2*backoff)
		} else {
			backoff = time.Second
			if n > 0 {
				continue
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
