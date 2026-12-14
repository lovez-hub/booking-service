package events

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAvailabilityWireContract(t *testing.T) {
	event := AvailabilityMatched{
		SchemaVersion: 1, EventID: uuid.NewString(), SubscriptionID: uuid.NewString(), RoomID: uuid.NewString(), SlotID: uuid.NewString(),
		SlotStart: time.Now().Add(time.Hour), RoomName: "Большая\nпереговорная", RecipientEmail: "owner@example.test",
	}
	for _, tt := range []struct {
		name string
		edit func(*AvailabilityMatched)
		ok   bool
	}{
		{"valid", func(*AvailabilityMatched) {}, true},
		{"unknown version", func(e *AvailabilityMatched) { e.SchemaVersion++ }, false},
		{"missing subscription", func(e *AvailabilityMatched) { e.SubscriptionID = "" }, false},
		{"missing time", func(e *AvailabilityMatched) { e.SlotStart = time.Time{} }, false},
		{"missing room", func(e *AvailabilityMatched) { e.RoomName = "  " }, false},
		{"multiple recipients", func(e *AvailabilityMatched) { e.RecipientEmail = "one@example.test,two@example.test" }, false},
		{"malformed recipient", func(e *AvailabilityMatched) { e.RecipientEmail += "\r\n" }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := event
			tt.edit(&e)
			raw, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := DecodeAvailability(raw)
			if (err == nil) != tt.ok || tt.ok && (decoded.SubscriptionID != e.SubscriptionID || !decoded.SlotStart.Equal(e.SlotStart) || decoded.SlotStart.Location() != time.UTC) {
				t.Fatalf("unexpected availability decode: valid=%t, err=%v", tt.ok, err)
			}
		})
	}
}
