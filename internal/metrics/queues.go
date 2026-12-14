package metrics

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// QueueGauges exports one database snapshot per scrape. The query returns the
// queue name and two numeric columns, including zeroes for empty queues.
type QueueGauges struct {
	Pool   *pgxpool.Pool
	Query  string
	First  *prometheus.Desc
	Second *prometheus.Desc
}

func (g QueueGauges) Describe(ch chan<- *prometheus.Desc) {
	ch <- g.First
	ch <- g.Second
}

func (g QueueGauges) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rows, err := g.Pool.Query(ctx, g.Query)
	if err != nil {
		ch <- prometheus.NewInvalidMetric(g.First, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var queue string
		var first, second float64
		if err := rows.Scan(&queue, &first, &second); err != nil {
			ch <- prometheus.NewInvalidMetric(g.First, err)
			return
		}
		ch <- prometheus.MustNewConstMetric(g.First, prometheus.GaugeValue, first, queue)
		ch <- prometheus.MustNewConstMetric(g.Second, prometheus.GaugeValue, second, queue)
	}
	if err := rows.Err(); err != nil {
		ch <- prometheus.NewInvalidMetric(g.First, err)
	}
}
