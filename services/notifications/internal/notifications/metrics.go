package notifications

import (
	"context"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"room-booking/internal/metrics"
)

func (q queue) metricsHandler(retries *prometheus.CounterVec) http.Handler {
	gauges := metrics.QueueGauges{
		Pool: q.pool,
		First: prometheus.NewDesc("room_booking_mail_pending",
			"Durable deliveries awaiting an SMTP acknowledgement or expiry, including leased deliveries.", []string{"queue"}, nil),
		Second: prometheus.NewDesc("room_booking_mail_expired",
			"Retained deliveries marked expired, including messages already expired at ingestion.", []string{"queue"}, nil),
		Query: `SELECT 'availability', (SELECT count(*) FROM mail_deliveries WHERE status='pending'),
				(SELECT count(*) FROM mail_deliveries WHERE status='expired')
			UNION ALL SELECT 'closure', (SELECT count(*) FROM closure_mail_deliveries WHERE status='pending'),
				(SELECT count(*) FROM closure_mail_deliveries WHERE status='expired')`,
	}
	registry := prometheus.NewRegistry()
	registry.MustRegister(gauges, retries)
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	return mux
}

func newRetryCounter() *prometheus.CounterVec {
	counter := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "room_booking_smtp_retries_total",
		Help: "SMTP sends started after a repeated queue claim, including recovered leases, since this worker started.",
	}, []string{"queue"})
	counter.WithLabelValues("closure")
	counter.WithLabelValues("availability")
	return counter
}

func countRetries(counter *prometheus.CounterVec, send func(context.Context, *delivery) error) func(context.Context, *delivery) error {
	return func(ctx context.Context, d *delivery) error {
		if d.Attempts > 1 {
			kind := "availability"
			if d.Closure != nil {
				kind = "closure"
			}
			counter.WithLabelValues(kind).Inc()
		}
		return send(ctx, d)
	}
}
