package main

import (
	"slices"
	"strings"
	"testing"

	"room-booking/internal/events"
)

func TestAvailabilityRequiresSeparateTopic(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/example")
	t.Setenv("KAFKA_BROKERS", "localhost:9092")
	t.Setenv("KAFKA_TOPIC", "booking")
	t.Setenv("AVAILABILITY_TOPIC", " booking ")
	if err := run(t.Context()); err == nil || !strings.Contains(err.Error(), "must be separate") {
		t.Fatalf("shared topic was accepted: %v", err)
	}
}

func TestReleasedSlots(t *testing.T) {
	states := []events.BookingState{
		{SlotID: "occupied", Status: "active"},
		{SlotID: "after-move", PreviousSlotID: "before-move", Status: "active"},
		{SlotID: "cancelled-slot", Status: "cancelled"},
	}
	if got := releasedSlots(states); !slices.Equal(got, []string{"before-move", "cancelled-slot"}) {
		t.Fatalf("released slots %v", got)
	}
}
