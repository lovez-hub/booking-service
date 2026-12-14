package outbox

import (
	"context"
	"encoding/json"

	"github.com/twmb/franz-go/pkg/kgo"

	"room-booking/internal/events"
)

func KafkaPublisher(client *kgo.Client, topic string) PublishFunc {
	return publisher(client, topic, func(e events.BookingState) string { return e.BookingID })
}

func KafkaAvailabilityPublisher(client *kgo.Client, topic string) func(context.Context, []events.AvailabilityMatched) error {
	return publisher(client, topic, func(e events.AvailabilityMatched) string { return e.SubscriptionID })
}

func KafkaClosurePublisher(client *kgo.Client, topic string) func(context.Context, []events.BookingAffectedByClosure) error {
	return publisher(client, topic, func(e events.BookingAffectedByClosure) string { return e.BookingID })
}

func publisher[T any](client *kgo.Client, topic string, key func(T) string) func(context.Context, []T) error {
	return func(ctx context.Context, batch []T) error {
		records := make([]*kgo.Record, 0, len(batch))
		for _, e := range batch {
			value, err := json.Marshal(e)
			if err != nil {
				return err
			}
			records = append(records, &kgo.Record{Topic: topic, Key: []byte(key(e)), Value: value})
		}
		return client.ProduceSync(ctx, records...).FirstErr()
	}
}
