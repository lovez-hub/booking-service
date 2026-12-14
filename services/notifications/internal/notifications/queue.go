// Package notifications delivers room availability and closure mail independently of booking.
package notifications

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"room-booking/internal/events"
)

//go:embed schema.sql
var schema string

type queue struct{ pool *pgxpool.Pool }

func (q queue) migrate(ctx context.Context) error {
	return pgx.BeginFunc(ctx, q.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('room_booking_notification_migrations'))"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, schema)
		return err
	})
}

func (q queue) enqueue(ctx context.Context, matches []events.AvailabilityMatched) error {
	batch := new(pgx.Batch)
	for _, m := range matches {
		batch.Queue(`INSERT INTO mail_deliveries
				(subscription_id, event_id, recipient, room_name, slot_id, slot_start, status)
			VALUES ($1,$2,$3,$4,$5,$6,CASE WHEN $6::timestamptz > statement_timestamp() THEN 'pending' ELSE 'expired' END)
			ON CONFLICT (subscription_id) DO NOTHING`,
			m.SubscriptionID, m.EventID, m.RecipientEmail, m.RoomName, m.SlotID, m.SlotStart)
	}
	// pgx executes a batch in a single implicit transaction.
	return q.pool.SendBatch(ctx, batch).Close()
}

type delivery struct {
	ID         string
	Recipient  string
	RoomName   string
	SlotID     string
	SlotStart  time.Time
	LeaseToken string
	Attempts   int
	Closure    *events.BookingAffectedByClosure
}

func (d *delivery) expiresAt() time.Time {
	if d.Closure == nil {
		return d.SlotStart
	}
	if d.Closure.ClosureEnd.Before(d.Closure.SlotEnd) {
		return d.Closure.ClosureEnd
	}
	return d.Closure.SlotEnd
}

// Table, key and returned columns are static parts of the two delivery queues.
func (q queue) reserve(ctx context.Context, table, key, columns string) pgx.Row {
	return q.pool.QueryRow(ctx, `WITH next AS (
			SELECT `+key+` FROM `+table+`
			WHERE status='pending' AND next_attempt_at <= statement_timestamp()
			ORDER BY next_attempt_at, `+key+` LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		UPDATE `+table+` AS m SET attempts=m.attempts+1, lease_token=gen_random_uuid(),
			next_attempt_at=statement_timestamp()+interval '30 seconds'
		FROM next WHERE m.`+key+`=next.`+key+`
		RETURNING m.`+key+`,m.lease_token,m.attempts,`+columns)
}

func (q queue) claim(ctx context.Context) (*delivery, error) {
	var d delivery
	err := q.reserve(ctx, "mail_deliveries", "subscription_id", "m.recipient,m.room_name,m.slot_id,m.slot_start").
		Scan(&d.ID, &d.LeaseToken, &d.Attempts, &d.Recipient, &d.RoomName, &d.SlotID, &d.SlotStart)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &d, err
}

func (q queue) finish(ctx context.Context, d *delivery, status string, retry time.Duration) error {
	table, key := "mail_deliveries", "subscription_id"
	if d.Closure != nil {
		table, key = "closure_mail_deliveries", "event_id"
	}
	_, err := q.pool.Exec(ctx, `UPDATE `+table+` SET status=$3, lease_token=NULL,
		next_attempt_at=least($5::timestamptz, statement_timestamp()+$4::bigint*interval '1 second'),
		sent_at=CASE WHEN $3='sent' THEN statement_timestamp() END
		WHERE `+key+`=$1 AND lease_token=$2`, d.ID, d.LeaseToken, status, int64(retry/time.Second), d.expiresAt())
	return err
}

type closureQueue struct{ queue }

func (q closureQueue) enqueue(ctx context.Context, notices []events.BookingAffectedByClosure) error {
	batch := new(pgx.Batch)
	for _, e := range notices {
		batch.Queue(`INSERT INTO closure_mail_deliveries (event_id, closure_id, booking_id, notice, status)
			VALUES ($1,$2,$3,$4,CASE WHEN least($5::timestamptz,$6::timestamptz) > statement_timestamp() THEN 'pending' ELSE 'expired' END)
			ON CONFLICT (closure_id, booking_id) DO NOTHING`, e.EventID, e.ClosureID, e.BookingID, e, e.SlotEnd, e.ClosureEnd)
	}
	return q.pool.SendBatch(ctx, batch).Close()
}

func (q closureQueue) claim(ctx context.Context) (*delivery, error) {
	var e events.BookingAffectedByClosure
	d := delivery{Closure: &e}
	err := q.reserve(ctx, "closure_mail_deliveries", "event_id", "m.notice").
		Scan(&d.ID, &d.LeaseToken, &d.Attempts, &e)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	d.Recipient = e.RecipientEmail
	return &d, err
}
