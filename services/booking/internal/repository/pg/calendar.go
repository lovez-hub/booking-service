package pg

import (
	"context"

	"github.com/jackc/pgx/v5"

	"room-booking/services/booking/internal/domain"
)

func (s *Store) Calendar(ctx context.Context, userID string) ([]domain.CalendarEntry, error) {
	rows, err := s.pool.Query(ctx, `SELECT b.id, r.name, b.status, s.starts_at, s.ends_at,
		b.calendar_updated_at, b.state_revision - 1
		FROM bookings b JOIN slots s ON s.id = b.slot_id JOIN rooms r ON r.id = s.room_id
		WHERE b.user_id = $1 AND s.ends_at > statement_timestamp() ORDER BY s.starts_at, b.id`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.CalendarEntry])
}
