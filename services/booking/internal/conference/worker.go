// Package conference delivers meeting requests from the booking service to a provider.
package conference

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

type Worker struct {
	pool          *pgxpool.Pool
	provider      provider
	claimAttempts prometheus.Counter
}

func New(pool *pgxpool.Pool, providerURL string) (*Worker, error) {
	provider, err := newProvider(providerURL)
	if err != nil {
		return nil, err
	}
	return &Worker{pool: pool, provider: provider, claimAttempts: prometheus.NewCounter(prometheus.CounterOpts{
		Name: "conference_job_claim_attempts_total",
		Help: "Number of conference queue claim queries, including empty and failed attempts.",
	})}, nil
}

func (w *Worker) Close() error { return w.provider.Close() }

func (w *Worker) ClaimAttempts() prometheus.Collector { return w.claimAttempts }

// Claim one durable job. No locks or database connections are held while calling the provider.
const claim = `WITH next AS (
	SELECT j.booking_id, b.status
	FROM conference_jobs AS j JOIN bookings AS b ON b.id = j.booking_id
	WHERE j.available_at <= statement_timestamp()
	ORDER BY j.available_at, j.booking_id
	LIMIT 1 FOR UPDATE OF j SKIP LOCKED
)
UPDATE conference_jobs AS j
SET lease_token = $1, available_at = statement_timestamp() + interval '30 seconds'
FROM next WHERE next.booking_id = j.booking_id
RETURNING j.booking_id, next.status`

func (w *Worker) RunOnce(parent context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	token := uuid.New()
	var id, status string
	w.claimAttempts.Inc()
	err := w.pool.QueryRow(ctx, claim, token).Scan(&id, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim conference job: %w", err)
	}

	var link string
	if status == "active" {
		link, err = w.provider.meeting(ctx, id)
		if err != nil {
			// A crash or expired context leaves the lease available for a future retry.
			_, retryErr := w.pool.Exec(ctx, `UPDATE conference_jobs SET lease_token = NULL,
				available_at = statement_timestamp() + interval '1 second' * (1 << least(attempts, 6)),
				attempts = least(attempts + 1, 6)
				WHERE booking_id = $1 AND lease_token = $2`, id, token)
			return true, errors.Join(err, retryErr)
		}
	}

	// Consuming the fenced job and setting the link must commit together. Recheck
	// booking status under the UPDATE lock in case cancellation raced with the provider.
	_, err = w.pool.Exec(ctx, `WITH finished AS (
		DELETE FROM conference_jobs WHERE booking_id = $1 AND lease_token = $2 RETURNING booking_id
	)
	UPDATE bookings AS b SET conference_link = $3
	FROM finished WHERE b.id = finished.booking_id AND b.status = 'active'`, id, token, link)
	return true, err
}

func (w *Worker) Run(ctx context.Context, pollInterval time.Duration, wakeup <-chan struct{}) {
	for ctx.Err() == nil {
		processed, err := w.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Warn("conference job will retry", "error", err)
		}
		if processed && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pollInterval):
		case <-wakeup:
		}
	}
}
