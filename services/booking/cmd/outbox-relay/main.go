package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"

	"room-booking/internal/bookingstream"
	"room-booking/internal/events"
	"room-booking/services/booking/internal/outbox"
	"room-booking/services/booking/internal/repository/pg"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("outbox relay stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	url, seeds := os.Getenv("DATABASE_URL"), strings.TrimSpace(os.Getenv("KAFKA_BROKERS"))
	if url == "" || seeds == "" {
		return errors.New("DATABASE_URL and KAFKA_BROKERS are required")
	}
	brokers := strings.Split(seeds, ",")
	for i := range brokers {
		brokers[i] = strings.TrimSpace(brokers[i])
		if brokers[i] == "" {
			return errors.New("empty address in KAFKA_BROKERS")
		}
	}
	topic := strings.TrimSpace(os.Getenv("KAFKA_TOPIC"))
	if topic == "" {
		topic = events.DefaultTopic
	}
	availabilityTopic := strings.TrimSpace(os.Getenv("AVAILABILITY_TOPIC"))
	if availabilityTopic == "" {
		availabilityTopic = events.DefaultAvailabilityTopic
	}
	if availabilityTopic == topic {
		return errors.New("AVAILABILITY_TOPIC must be separate from KAFKA_TOPIC")
	}
	closureTopic := strings.TrimSpace(os.Getenv("CLOSURE_TOPIC"))
	if closureTopic == "" {
		closureTopic = events.DefaultClosureTopic
	}
	if closureTopic == topic || closureTopic == availabilityTopic {
		return errors.New("CLOSURE_TOPIC must be separate from the booking and availability topics")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return errors.New("invalid DATABASE_URL")
	}
	cfg.MaxConns = 4
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "5000"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return errors.New("could not initialize outbox database pool")
	}
	defer pool.Close()
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ClientID("room-booking-outbox"),
		kgo.RequiredAcks(kgo.AllISRAcks()), kgo.RecordDeliveryTimeout(8*time.Second),
		kgo.ProduceRequestTimeout(4*time.Second), kgo.AllowIdempotentProduceCancellation())
	if err != nil {
		return err
	}
	defer client.Close()
	group := os.Getenv("WAITLIST_KAFKA_GROUP")
	if group == "" {
		group = "room-booking-waitlist-v1"
	}
	var workers sync.WaitGroup
	store := pg.New(pool)
	workers.Go(func() {
		outbox.NewAvailability(pool, outbox.KafkaAvailabilityPublisher(client, availabilityTopic)).Run(ctx)
	})
	workers.Go(func() {
		outbox.NewClosures(pool, outbox.KafkaClosurePublisher(client, closureTopic)).Run(ctx)
	})
	workers.Go(func() {
		bookingstream.Run(ctx, brokers, topic, group, func(ctx context.Context, states []events.BookingState) error {
			return store.NotifyReleasedSlots(ctx, releasedSlots(states))
		}, nil)
	})
	outbox.New(pool, outbox.KafkaPublisher(client, topic)).Run(ctx)
	workers.Wait()
	return nil
}

func releasedSlots(states []events.BookingState) []string {
	var ids []string
	for _, state := range states {
		if state.PreviousSlotID != "" {
			ids = append(ids, state.PreviousSlotID)
		}
		if state.Status == "cancelled" {
			ids = append(ids, state.SlotID)
		}
	}
	return ids
}
