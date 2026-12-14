package outbox

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"room-booking/internal/events"
)

// Mail notices are independent snapshots. Table and column names are constants at the call sites.
func claimMailSQL(table, fields string) string {
	return `WITH candidates AS (
	SELECT event_id FROM ` + table + ` WHERE lease_until <= statement_timestamp()
	ORDER BY queued_at, event_id LIMIT 64 FOR UPDATE SKIP LOCKED
)
UPDATE ` + table + ` AS o
SET lease_token = $1, lease_until = statement_timestamp() + interval '30 seconds'
FROM candidates WHERE o.event_id = candidates.event_id
RETURNING ` + fields
}

func NewAvailability(pool *pgxpool.Pool, publish func(context.Context, []events.AvailabilityMatched) error) *Relay[events.AvailabilityMatched] {
	return &Relay[events.AvailabilityMatched]{
		pool: pool, table: "availability_outbox", scan: scanMatch,
		claimSQL: claimMailSQL("availability_outbox", "o.event_id, o.subscription_id, o.recipient_email, o.room_id, o.room_name, o.slot_id, o.slot_start"),
		eventID:  func(e events.AvailabilityMatched) string { return e.EventID }, publish: publish,
	}
}

func NewClosures(pool *pgxpool.Pool, publish func(context.Context, []events.BookingAffectedByClosure) error) *Relay[events.BookingAffectedByClosure] {
	return &Relay[events.BookingAffectedByClosure]{
		pool: pool, table: "closure_outbox", scan: scanClosure,
		claimSQL: claimMailSQL("closure_outbox", `o.event_id, o.closure_id, o.booking_id, o.recipient_email, o.room_id, o.room_name,
			o.slot_start, o.slot_end, o.closure_start, o.closure_end, o.reason`),
		eventID: func(e events.BookingAffectedByClosure) string { return e.EventID }, publish: publish,
	}
}

func scanClosure(row pgx.CollectableRow) (events.BookingAffectedByClosure, error) {
	e := events.BookingAffectedByClosure{SchemaVersion: 1}
	err := row.Scan(&e.EventID, &e.ClosureID, &e.BookingID, &e.RecipientEmail, &e.RoomID, &e.RoomName,
		&e.SlotStart, &e.SlotEnd, &e.ClosureStart, &e.ClosureEnd, &e.Reason)
	e.SlotStart, e.SlotEnd = e.SlotStart.UTC(), e.SlotEnd.UTC()
	e.ClosureStart, e.ClosureEnd = e.ClosureStart.UTC(), e.ClosureEnd.UTC()
	return e, err
}

func scanMatch(row pgx.CollectableRow) (events.AvailabilityMatched, error) {
	e := events.AvailabilityMatched{SchemaVersion: 1}
	err := row.Scan(&e.EventID, &e.SubscriptionID, &e.RecipientEmail, &e.RoomID, &e.RoomName, &e.SlotID, &e.SlotStart)
	e.SlotStart = e.SlotStart.UTC()
	return e, err
}
