package bookingstream

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"

	"room-booking/internal/events"
)

func sampleState() events.BookingState {
	return events.BookingState{
		SchemaVersion: events.SchemaVersion, EventID: uuid.NewString(),
		BookingID: uuid.NewString(), RoomID: uuid.NewString(), SlotID: uuid.NewString(),
		SlotStart: time.Date(2500, 7, 1, 10, 0, 0, 0, time.UTC),
		Status:    "active", Revision: 1,
	}
}

func TestProjectAcknowledgesOnlySavedRecords(t *testing.T) {
	testErr := errors.New("injected failure")
	state := sampleState()
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	valid := &kgo.Record{Topic: events.DefaultTopic, Offset: 9, Key: []byte(state.BookingID), Value: raw, Timestamp: time.Now().Add(-time.Minute)}
	for _, tt := range []struct {
		name                             string
		records                          []*kgo.Record
		writeErr, commitErr              error
		wantWrite, wantCommit, wantError bool
	}{
		{name: "empty poll"},
		{name: "successful batch", records: []*kgo.Record{valid}, wantWrite: true, wantCommit: true},
		{name: "invalid second record", records: []*kgo.Record{valid, {Value: []byte("{")}}, wantError: true},
		{name: "wrong record key", records: []*kgo.Record{{Value: raw, Key: []byte("wrong")}}, wantError: true},
		{name: "failed insert", records: []*kgo.Record{valid}, writeErr: testErr, wantWrite: true, wantError: true},
		{name: "lost commit", records: []*kgo.Record{valid}, commitErr: testErr, wantWrite: true, wantCommit: true, wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var wrote, committed, observed bool
			save := func(_ context.Context, batch []events.BookingState) error {
				wrote = true
				if len(batch) != 1 || batch[0].BookingID != state.BookingID {
					t.Fatalf("unexpected batch %v", batch)
				}
				return tt.writeErr
			}
			err := project(t.Context(), tt.records, bookingRecord, save, func(_ context.Context, records ...*kgo.Record) error {
				if !wrote || len(records) != 1 || records[0] != valid {
					t.Fatal("commit did not follow a complete write")
				}
				committed = true
				return tt.commitErr
			}, func(age time.Duration) {
				if !wrote || committed || age < time.Minute {
					t.Fatal("age must be observed after successful persistence and before commit")
				}
				observed = true
			})
			if wrote != tt.wantWrite || committed != tt.wantCommit || (err != nil) != tt.wantError {
				t.Fatalf("write %v, commit %v, error %v", wrote, committed, err)
			}
			if observed != tt.wantCommit {
				t.Fatalf("age observation = %t, want %t", observed, tt.wantCommit)
			}
		})
	}
}
