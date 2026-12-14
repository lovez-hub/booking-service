// Package app wires the API and owns the lifecycle of the server and its dependencies.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"

	"room-booking/internal/metrics"
	"room-booking/internal/servertls"
	"room-booking/services/booking/internal/cache"
	"room-booking/services/booking/internal/conference"
	"room-booking/services/booking/internal/config"
	"room-booking/services/booking/internal/repository/pg"
	httpapi "room-booking/services/booking/internal/transport/http"
	"room-booking/services/booking/internal/usecase"
)

// NewHandler wires the production HTTP stack for the server and integration tests.
func NewHandler(
	store *pg.Store,
	client *redis.Client,
	namespace string,
	auth httpapi.AuthConfig,
	collectors ...prometheus.Collector,
) http.Handler {
	rooms := usecase.NewRooms(cache.NewRooms(store, client, namespace))
	bookings := usecase.NewBookings(store)
	api := httpapi.New(rooms, bookings, usecase.NewAccounts(store), store, store, auth)
	return metrics.NewHandler(api, append(collectors, store.OutboxMetrics())...)
}

func openDatabase(ctx context.Context, url string) (*pgxpool.Pool, error) {
	dbConfig, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("invalid DATABASE_URL")
	}
	dbConfig.ConnConfig.RuntimeParams["timezone"] = "UTC"
	dbConfig.ConnConfig.RuntimeParams["statement_timeout"] = "10000"
	db, err := pgxpool.NewWithConfig(ctx, dbConfig)
	if err != nil {
		return nil, errors.New("could not initialize database connection pool")
	}
	return db, nil
}

func Run(ctx context.Context, cfg config.Config) error {
	key, err := cfg.SigningKey()
	if err != nil {
		return fmt.Errorf("load JWT key: %w", err)
	}
	db, err := openDatabase(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	var conferenceWakeup chan struct{}
	if cfg.ConferenceSignal {
		conferenceWakeup = make(chan struct{}, 1)
	}
	store := pg.NewWithConferenceWakeup(db, conferenceWakeup)
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = store.Migrate(startup)
	if err == nil {
		err = store.EnsureWindow(startup)
	}
	cancel()
	if err != nil {
		return fmt.Errorf("initialize database: %w", err)
	}
	meetings, err := conference.New(db, cfg.ConferenceURL)
	if err != nil {
		return fmt.Errorf("configure conference worker: %w", err)
	}
	defer func() { _ = meetings.Close() }()
	var client *redis.Client
	if cfg.RedisAddr != "" {
		client = cache.NewClient(cfg.RedisAddr)
		defer func() { _ = client.Close() }()
	}
	auth := httpapi.AuthConfig{SigningKey: key, LegacySecret: cfg.LegacyKey, Demo: cfg.DemoAuth}
	srv := &http.Server{
		TLSConfig:         cfg.ServerTLS,
		Handler:           NewHandler(store, client, "room-booking", auth, meetings.ClaimAttempts()),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return err
	}
	slog.Info("serving room booking API", "address", listener.Addr())
	worker, stop := context.WithCancel(ctx)
	var workers sync.WaitGroup
	workers.Go(func() { usecase.RunSlotGenerator(worker, store.EnsureWindow) })
	workers.Go(func() { meetings.Run(worker, cfg.ConferencePollInterval, conferenceWakeup) })
	defer func() {
		stop()
		workers.Wait()
	}()
	done := make(chan error, 1)
	go func() { done <- servertls.ServeHTTP(srv, listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			_ = srv.Close()
			return err
		}
		return nil
	}
}
