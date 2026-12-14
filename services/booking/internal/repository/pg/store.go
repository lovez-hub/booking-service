// Package pg implements the repository ports using PostgreSQL.
package pg

import "github.com/jackc/pgx/v5/pgxpool"

type Store struct {
	pool             *pgxpool.Pool
	conferenceWakeup chan<- struct{}
}

func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// NewWithConferenceWakeup sends a best-effort hint when a new job has committed.
func NewWithConferenceWakeup(pool *pgxpool.Pool, wakeup chan<- struct{}) *Store {
	return &Store{pool: pool, conferenceWakeup: wakeup}
}
