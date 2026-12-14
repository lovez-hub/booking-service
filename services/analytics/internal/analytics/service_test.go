package analytics

import (
	"slices"
	"testing"

	"room-booking/internal/events"
)

func TestLoadConfig(t *testing.T) {
	for _, name := range []string{"KAFKA_BROKERS", "KAFKA_TOPIC", "KAFKA_GROUP", "HTTP_ADDR", "CLICKHOUSE_DATABASE"} {
		t.Setenv(name, "")
	}
	if _, err := LoadConfig(); err == nil {
		t.Fatal("empty broker list accepted")
	}
	t.Setenv("KAFKA_BROKERS", "kafka-a:9092, kafka-b:9092")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Brokers, []string{"kafka-a:9092", "kafka-b:9092"}) || cfg.Topic != events.DefaultTopic || cfg.Group != "room-booking-analytics-v1" || cfg.HTTPAddr != ":8081" || cfg.Database != "analytics" {
		t.Fatal("unexpected analytics defaults or broker addresses")
	}
}
