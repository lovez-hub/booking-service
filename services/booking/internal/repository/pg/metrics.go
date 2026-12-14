package pg

import (
	"github.com/prometheus/client_golang/prometheus"

	"room-booking/internal/metrics"
)

// OutboxMetrics includes leased rows until the relay acknowledges publication.
func (s *Store) OutboxMetrics() prometheus.Collector {
	return metrics.QueueGauges{
		Pool: s.pool,
		First: prometheus.NewDesc("room_booking_outbox_pending_events",
			"Events awaiting publication acknowledgement.", []string{"queue"}, nil),
		Second: prometheus.NewDesc("room_booking_outbox_oldest_age_seconds",
			"Age of the oldest queued event awaiting publication acknowledgement, zero for an empty queue.", []string{"queue"}, nil),
		Query: `SELECT queue, pending, GREATEST(0, EXTRACT(EPOCH FROM (statement_timestamp() - oldest)))::float8
			FROM (
				SELECT 'booking' AS queue, count(*) AS pending, min(queued_at) AS oldest FROM booking_outbox
				UNION ALL SELECT 'availability', count(*), min(queued_at) FROM availability_outbox
				UNION ALL SELECT 'closure', count(*), min(queued_at) FROM closure_outbox
			) AS outboxes`,
	}
}
