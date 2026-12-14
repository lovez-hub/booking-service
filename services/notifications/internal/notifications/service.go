package notifications

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"room-booking/internal/bookingstream"
	"room-booking/internal/events"
)

type config struct {
	database, topic, group, closureTopic string
	brokers                              []string
	smtp                                 smtpSender
}

func setting(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func loadConfig() (config, error) {
	cfg := config{
		database:     os.Getenv("DATABASE_URL"),
		brokers:      strings.Split(os.Getenv("KAFKA_BROKERS"), ","),
		topic:        setting("AVAILABILITY_TOPIC", events.DefaultAvailabilityTopic),
		closureTopic: setting("CLOSURE_TOPIC", events.DefaultClosureTopic),
		group:        setting("NOTIFICATIONS_KAFKA_GROUP", "room-booking-mail-v1"),
		smtp: smtpSender{
			addr: setting("SMTP_ADDR", "mailpit:1025"), from: setting("SMTP_FROM", "rooms@example.test"),
			username: os.Getenv("SMTP_USERNAME"), password: os.Getenv("SMTP_PASSWORD"),
		},
	}
	if cfg.topic == cfg.closureTopic {
		return config{}, errors.New("CLOSURE_TOPIC must differ from AVAILABILITY_TOPIC")
	}
	for i := range cfg.brokers {
		cfg.brokers[i] = strings.TrimSpace(cfg.brokers[i])
		if cfg.brokers[i] == "" {
			return config{}, errors.New("KAFKA_BROKERS must contain broker addresses")
		}
	}
	if cfg.database == "" {
		return config{}, errors.New("DATABASE_URL is required")
	}
	s := &cfg.smtp
	base, err := url.Parse(setting("BOOKING_PUBLIC_URL", "http://localhost:8083"))
	if err != nil || base.Hostname() == "" || (base.Scheme != "https" && base.Scheme != "http") ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return config{}, errors.New("BOOKING_PUBLIC_URL must be an absolute HTTP(S) base URL")
	}
	s.publicURL = base
	address, err := mail.ParseAddress(s.from)
	if err != nil || address.Address != s.from || strings.ContainsAny(s.from, "\r\n") {
		return config{}, errors.New("SMTP_FROM must be a single mailbox")
	}
	host, port, err := net.SplitHostPort(s.addr)
	if err != nil || host == "" || port == "" {
		return config{}, errors.New("SMTP_ADDR must contain host and port")
	}
	if (s.username == "") != (s.password == "") {
		return config{}, errors.New("SMTP_USERNAME and SMTP_PASSWORD must be configured together")
	}
	s.requireTLS, err = strconv.ParseBool(setting("SMTP_REQUIRE_TLS", "false"))
	if err != nil {
		return config{}, errors.New("SMTP_REQUIRE_TLS must be a boolean")
	}
	return cfg, nil
}

func Run(ctx context.Context) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	db, err := pgxpool.ParseConfig(cfg.database)
	if err != nil {
		return errors.New("invalid notifications DATABASE_URL")
	}
	db.ConnConfig.RuntimeParams["statement_timeout"] = "5000"
	pool, err := pgxpool.NewWithConfig(ctx, db)
	if err != nil {
		return errors.New("could not initialize notifications database pool")
	}
	defer pool.Close()
	q := queue{pool: pool}
	start, cancel := context.WithTimeout(ctx, 15*time.Second)
	err = q.migrate(start)
	cancel()
	if err != nil {
		return errors.New("could not initialize mail delivery schema")
	}
	listener, err := net.Listen("tcp", setting("METRICS_ADDR", "127.0.0.1:8084"))
	if err != nil {
		return err
	}
	retries := newRetryCounter()
	srv := &http.Server{Handler: q.metricsHandler(retries), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	stopHTTP := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stopHTTP()
	workerCtx, cancelWorkers := context.WithCancel(ctx)
	send := countRetries(retries, cfg.smtp.send)
	var workers sync.WaitGroup
	workers.Go(func() { bookingstream.RunAvailability(workerCtx, cfg.brokers, cfg.topic, cfg.group, q.enqueue) })
	closures := closureQueue{q}
	workers.Go(func() {
		bookingstream.RunClosures(workerCtx, cfg.brokers, cfg.closureTopic, cfg.group+"-closures", closures.enqueue)
	})
	workers.Go(func() { worker{queue: closures, send: send}.run(workerCtx) })
	workers.Go(func() { worker{queue: q, send: send}.run(workerCtx) })
	err = srv.Serve(listener)
	cancelWorkers()
	workers.Wait()
	if ctx.Err() != nil && errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
