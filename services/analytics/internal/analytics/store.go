// Package analytics projects booking states into daily room reports.
package analytics

import (
	"context"
	_ "embed"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"room-booking/internal/events"
)

//go:embed schema.sql
var schema string

type Store struct {
	conn driver.Conn
}

func Open(addr, database, user, password string) (*Store, error) {
	conn, err := clickhouse.Open(&clickhouse.Options{
		Addr:        []string{addr},
		Auth:        clickhouse.Auth{Database: database, Username: user, Password: password},
		DialTimeout: 5 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	return &Store{conn: conn}, nil
}

func (s *Store) Close() error { return s.conn.Close() }

func (s *Store) Migrate(ctx context.Context) error {
	if err := s.conn.Exec(ctx, schema); err != nil {
		return err
	}
	// Older rows retain their recorded day; the time of day was never stored.
	return s.conn.Exec(ctx, `ALTER TABLE booking_states
		MODIFY COLUMN revision UInt64,
		ADD COLUMN IF NOT EXISTS slot_start_us Nullable(Int64),
		ADD COLUMN IF NOT EXISTS checked_in UInt8 DEFAULT 0`)
}

func (s *Store) Save(ctx context.Context, states []events.BookingState) error {
	if len(states) == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(ctx, "INSERT INTO booking_states (slot_day, room_id, booking_id, slot_id, event_id, status, revision, slot_start_us, checked_in)")
	if err != nil {
		return err
	}
	for _, state := range states {
		// The ISO date preserves the full calendar range supported by the booking API.
		day := state.SlotStart.UTC().Format(time.DateOnly)
		var checkedIn uint8
		if state.CheckedInAt != nil {
			checkedIn = 1
		}
		if err := batch.Append(day, state.RoomID, state.BookingID, state.SlotID, state.EventID, state.Status, state.Revision, state.SlotStart.UnixMicro(), checkedIn); err != nil {
			_ = batch.Abort()
			return err
		}
	}
	return batch.Send()
}

type RoomDaily struct {
	RoomID      string `json:"roomId"`
	Bookings    uint64 `json:"bookings"`
	Active      uint64 `json:"active"`
	Cancelled   uint64 `json:"cancelled"`
	CheckedIn   uint64 `json:"checkedIn"`
	Unconfirmed uint64 `json:"unconfirmed"`
}

func (s *Store) Daily(ctx context.Context, day time.Time) ([]RoomDaily, error) {
	now := time.Now().UTC()
	// Choose the latest booking before filtering its location. A move can change
	// both grouping dimensions, even if an old Kafka record arrives later.
	rows, err := s.conn.Query(ctx, `
		SELECT toString(latest.2), count(), countIf(latest.3 = 'active'), countIf(latest.3 = 'cancelled'),
			countIf(latest.3 = 'active' AND latest.5 = 1),
			countIf(latest.3 = 'active' AND latest.5 = 0 AND ifNull(latest.4 <= ?, latest.1 < ?))
		FROM (
			SELECT argMax(tuple(slot_day, room_id, status, slot_start_us, checked_in),
				tuple(revision, isNotNull(slot_start_us))) AS latest
			FROM booking_states GROUP BY booking_id
		)
		WHERE latest.1 = ? GROUP BY latest.2 ORDER BY latest.2`, now.UnixMicro(),
		now.Format(time.DateOnly), day.UTC().Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	rooms := []RoomDaily{}
	for rows.Next() {
		var room RoomDaily
		if err := rows.Scan(&room.RoomID, &room.Bookings, &room.Active, &room.Cancelled, &room.CheckedIn, &room.Unconfirmed); err != nil {
			return nil, err
		}
		rooms = append(rooms, room)
	}
	return rooms, rows.Err()
}
