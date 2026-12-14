package events

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDecode(t *testing.T) {
	const payload = `{"schemaVersion":1,"eventId":"00000000-0000-4000-8000-000000000001","bookingId":"00000000-0000-4000-8000-000000000002","roomId":"00000000-0000-4000-8000-000000000003","slotId":"00000000-0000-4000-8000-000000000004","slotStart":"2030-07-02T00:30:00+03:00","status":"active","revision":1,"extra":true}`
	state, err := Decode([]byte(payload))
	if err != nil || state.SlotStart.Format("2006-01-02T15:04Z07:00") != "2030-07-01T21:30Z" {
		t.Fatalf("unexpected decoded event: %+v, %v", state, err)
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if next, err := Decode(encoded); err != nil || next != state {
		t.Fatalf("round trip: %+v, %v", next, err)
	}
	for _, invalid := range []string{
		"{}",
		payload + "{}",
		strings.Replace(payload, `"schemaVersion":1`, `"schemaVersion":3`, 1),
		strings.Replace(payload, state.EventID, "invalid", 1),
		strings.Replace(payload, `"2030-07-02T00:30:00+03:00"`, "null", 1),
		strings.Replace(payload, "active", "cancelled", 1),
	} {
		if _, err := Decode([]byte(invalid)); err == nil {
			t.Error("accepted invalid booking state")
		}
	}
}

func TestDecodeMovedAndCheckedIn(t *testing.T) {
	const payload = `{"schemaVersion":2,"eventId":"00000000-0000-4000-8000-000000000001","bookingId":"00000000-0000-4000-8000-000000000002","roomId":"00000000-0000-4000-8000-000000000003","slotId":"00000000-0000-4000-8000-000000000004","slotStart":"2030-07-02T00:30:00+03:00","status":"active","revision":257,"previousSlotId":"00000000-0000-4000-8000-000000000005","checkedInAt":"2030-07-02T00:32:00+03:00"}`
	s, err := Decode([]byte(payload))
	if err != nil || s.Revision != 257 || s.PreviousSlotID == "" || s.CheckedInAt == nil || s.CheckedInAt.Location() != time.UTC {
		t.Fatalf("unexpected moved state: %+v, %v", s, err)
	}
	for _, invalid := range []string{
		strings.Replace(payload, s.PreviousSlotID, "no-slot", 1),
		strings.Replace(payload, `"revision":257`, `"revision":0`, 1),
		strings.Replace(payload, `"schemaVersion":2`, `"schemaVersion":1`, 1),
	} {
		if _, err := Decode([]byte(invalid)); err == nil {
			t.Fatal("invalid booking snapshot accepted")
		}
	}
}
