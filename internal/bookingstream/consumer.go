// Package bookingstream persists batches from the booking service's Kafka topics.
package bookingstream

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"room-booking/internal/events"
)

type saveBatch[T any] func(context.Context, []T) error

// ObserveAge receives the age of each timestamped Kafka record after its batch
// has been persisted. Redelivery is another observation of the same record.
type ObserveAge func(time.Duration)

// decodeRecord returns the routing key expected in the message envelope.
type decodeRecord[T any] func([]byte) (T, string, error)

func bookingRecord(raw []byte) (events.BookingState, string, error) {
	state, err := events.Decode(raw)
	return state, state.BookingID, err
}

func newConsumer(brokers []string, topic, group string) (*kgo.Client, error) {
	return kgo.NewClient(
		kgo.SeedBrokers(brokers...), kgo.ConsumerGroup(group), kgo.ConsumeTopics(topic),
		kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll(), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.FetchMinBytes(64<<10), kgo.FetchMaxWait(time.Second),
	)
}

// consume returns on the first failure. The caller must rejoin with a fresh client
// to resume from committed offsets, rather than polling past an unsaved batch.
func consume[T any](ctx context.Context, client *kgo.Client, decode decodeRecord[T], save saveBatch[T], observe ObserveAge) error {
	for ctx.Err() == nil {
		fetches := client.PollRecords(ctx, 500)
		err := fetches.Err()
		if err == nil {
			err = project(ctx, fetches.Records(), decode, save, client.CommitRecords, observe)
		}
		client.AllowRebalance()
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func project[T any](ctx context.Context, records []*kgo.Record, decode decodeRecord[T], save saveBatch[T], commit func(context.Context, ...*kgo.Record) error, observe ObserveAge) error {
	if len(records) == 0 {
		return nil
	}
	states := make([]T, 0, len(records))
	for _, r := range records {
		s, key, err := decode(r.Value)
		if err != nil {
			return fmt.Errorf("invalid event %s[%d] offset %d: %w", r.Topic, r.Partition, r.Offset, err)
		}
		if key != string(r.Key) {
			return fmt.Errorf("event key mismatch at %s[%d] offset %d", r.Topic, r.Partition, r.Offset)
		}
		states = append(states, s)
	}
	write, cancel := context.WithTimeout(ctx, 15*time.Second)
	err := save(write, states)
	cancel()
	if err != nil {
		return fmt.Errorf("save events: %w", err)
	}
	if observe != nil {
		persisted := time.Now()
		for _, record := range records {
			if !record.Timestamp.IsZero() && !record.Timestamp.After(persisted) {
				observe(persisted.Sub(record.Timestamp))
			}
		}
	}
	ack, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := commit(ack, records...); err != nil {
		return fmt.Errorf("commit persisted event offsets: %w", err)
	}
	return nil
}

func Run(ctx context.Context, brokers []string, topic, group string, save saveBatch[events.BookingState], observe ObserveAge) {
	run(ctx, brokers, topic, group, bookingRecord, save, observe)
}

func RunAvailability(ctx context.Context, brokers []string, topic, group string, save saveBatch[events.AvailabilityMatched]) {
	run(ctx, brokers, topic, group, func(raw []byte) (events.AvailabilityMatched, string, error) {
		event, err := events.DecodeAvailability(raw)
		return event, event.SubscriptionID, err
	}, save, nil)
}

func RunClosures(ctx context.Context, brokers []string, topic, group string, save saveBatch[events.BookingAffectedByClosure]) {
	run(ctx, brokers, topic, group, func(raw []byte) (events.BookingAffectedByClosure, string, error) {
		event, err := events.DecodeClosure(raw)
		return event, event.BookingID, err
	}, save, nil)
}

func run[T any](ctx context.Context, brokers []string, topic, group string, decode decodeRecord[T], save saveBatch[T], observe ObserveAge) {
	backoff := time.Second
	for ctx.Err() == nil {
		client, err := newConsumer(brokers, topic, group)
		if err == nil {
			err = consume(ctx, client, decode, save, observe)
			// The poll context is already canceled on shutdown. Give LeaveGroup
			// its own deadline so the coordinator can reassign partitions immediately.
			leave, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			if err := client.LeaveGroupContext(leave); err != nil {
				slog.Warn("could not leave Kafka group", "group", group, "error", err)
			}
			cancel()
			client.CloseAllowingRebalance()
		}
		if ctx.Err() != nil {
			return
		}
		slog.Error("consumer will resume from committed offsets", "group", group, "error", err, "retry_in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			backoff = min(backoff*2, 30*time.Second)
		}
	}
}
