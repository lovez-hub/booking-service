package analytics

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/prometheus/client_golang/prometheus"

	"room-booking/internal/bookingstream"
	"room-booking/internal/events"
	"room-booking/internal/servertls"
)

type Config struct {
	ServerTLS      *tls.Config
	HTTPAddr       string
	KeyPath        string
	Brokers        []string
	Topic          string
	Group          string
	ClickHouseAddr string
	Database       string
	User           string
	Password       string
}

func LoadConfig() (Config, error) {
	value := func(name, fallback string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return fallback
	}
	brokers := strings.Split(os.Getenv("KAFKA_BROKERS"), ",")
	for i := range brokers {
		brokers[i] = strings.TrimSpace(brokers[i])
		if brokers[i] == "" {
			return Config{}, errors.New("KAFKA_BROKERS must contain broker addresses")
		}
	}
	serverTLS, err := servertls.Load()
	if err != nil {
		return Config{}, err
	}
	return Config{
		ServerTLS:      serverTLS,
		HTTPAddr:       value("HTTP_ADDR", ":8081"),
		KeyPath:        value("JWT_PUBLIC_KEY_PATH", "secrets/public.pem"),
		Topic:          value("KAFKA_TOPIC", events.DefaultTopic),
		Group:          value("KAFKA_GROUP", "room-booking-analytics-v1"),
		Brokers:        brokers,
		ClickHouseAddr: value("CLICKHOUSE_ADDR", "127.0.0.1:9000"),
		Database:       value("CLICKHOUSE_DATABASE", "analytics"),
		User:           value("CLICKHOUSE_USER", "default"),
		Password:       os.Getenv("CLICKHOUSE_PASSWORD"),
	}, nil
}

func Run(ctx context.Context, cfg Config) error {
	pem, err := os.ReadFile(cfg.KeyPath)
	if err != nil {
		return fmt.Errorf("read JWT public key: %w", err)
	}
	key, err := jwt.ParseRSAPublicKeyFromPEM(pem)
	if err != nil || key.N.BitLen() < 2048 {
		return errors.New("expected an RSA public key of at least 2048 bits")
	}
	store, err := Open(cfg.ClickHouseAddr, cfg.Database, cfg.User, cfg.Password)
	if err != nil {
		return fmt.Errorf("configure analytics store: %w", err)
	}
	defer func() { _ = store.Close() }()
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	err = store.Migrate(startup)
	cancel()
	if err != nil {
		return fmt.Errorf("initialize analytics store: %w", err)
	}
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return err
	}
	projectionAge := prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "room_booking_report_projection_age_seconds",
		Help:    "Time from the Kafka record timestamp to successful ClickHouse persistence, including replayed records.",
		Buckets: []float64{0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60, 300, 1800, 3600},
	})
	srv := &http.Server{
		TLSConfig:         cfg.ServerTLS,
		Handler:           NewHandler(store, key, projectionAge),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	worker, stop := context.WithCancel(ctx)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		bookingstream.Run(worker, cfg.Brokers, cfg.Topic, cfg.Group, store.Save, func(age time.Duration) {
			projectionAge.Observe(age.Seconds())
		})
	}()
	defer func() {
		stop()
		<-finished
	}()
	slog.Info("serving room analytics", "address", listener.Addr())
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
