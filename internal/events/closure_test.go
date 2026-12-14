package events

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestClosureWireContract(t *testing.T) {
	start := time.Date(2030, 7, 12, 14, 0, 0, 0, time.FixedZone("MSK", 3*3600))
	valid := BookingAffectedByClosure{
		SchemaVersion: 1, EventID: uuid.NewString(), ClosureID: uuid.NewString(), BookingID: uuid.NewString(),
		RecipientEmail: "owner@example.test", RoomID: uuid.NewString(), RoomName: "Атлас", Reason: "Ремонт",
		SlotStart: start, SlotEnd: start.Add(30 * time.Minute), ClosureStart: start.Add(10 * time.Minute), ClosureEnd: start.Add(time.Hour),
	}
	for _, tt := range []struct {
		name   string
		change func(*BookingAffectedByClosure)
		want   bool
	}{
		{"overlap", func(*BookingAffectedByClosure) {}, true},
		{"wrong version", func(e *BookingAffectedByClosure) { e.SchemaVersion++ }, false},
		{"missing booking", func(e *BookingAffectedByClosure) { e.BookingID = "" }, false},
		{"invalid recipient", func(e *BookingAffectedByClosure) { e.RecipientEmail += "\r\n" }, false},
		{"missing reason", func(e *BookingAffectedByClosure) { e.Reason = " " }, false},
		{"adjacent interval", func(e *BookingAffectedByClosure) { e.ClosureStart = e.SlotEnd }, false},
		{"reversed interval", func(e *BookingAffectedByClosure) { e.ClosureEnd = e.ClosureStart }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := valid
			tt.change(&e)
			raw, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			got, err := DecodeClosure(raw)
			if (err == nil) != tt.want {
				t.Fatalf("valid=%t, error=%v", tt.want, err)
			}
			if tt.want && (got.BookingID != e.BookingID || got.SlotStart.Location() != time.UTC || !got.ClosureStart.Equal(e.ClosureStart)) {
				t.Fatal("invalid booking or UTC time in decoded closure")
			}
		})
	}
}
