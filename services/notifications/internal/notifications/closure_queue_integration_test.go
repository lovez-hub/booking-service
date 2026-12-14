//go:build integration

package notifications

import (
	"context"
	"errors"
	"io"
	"mime/quotedprintable"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"room-booking/internal/events"
)

func TestClosureMailDuplicateReplayAndExpiry(t *testing.T) {
	q := closureQueue{testQueue(t)}
	ctx := t.Context()
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	e := events.BookingAffectedByClosure{
		SchemaVersion: 1, EventID: uuid.NewString(), ClosureID: uuid.NewString(), BookingID: uuid.NewString(),
		RecipientEmail: "owner@example.test", RoomID: uuid.NewString(), RoomName: "Атлас",
		SlotStart: start, SlotEnd: start.Add(30 * time.Minute), ClosureStart: start, ClosureEnd: start.Add(time.Hour), Reason: "Ремонт вентиляции",
	}
	duplicate := e
	duplicate.EventID = uuid.NewString() // The logical identity is the closure + booking.
	if err := q.enqueue(ctx, []events.BookingAffectedByClosure{e, e, duplicate}); err != nil {
		t.Fatal(err)
	}
	other := worker{q.queue, func(context.Context, *delivery) error { return errors.New("availability worker claimed closure mail") }}
	if worked, err := other.process(ctx); worked || err != nil {
		t.Fatalf("availability queue worked=%t: %v", worked, err)
	}

	addr, mails := capturedSMTP(t)
	sender := smtpSender{addr: addr, from: "rooms@example.test", publicURL: testURL()}
	retries := newRetryCounter()
	w := worker{q, countRetries(retries, sender.send)}
	if worked, err := w.process(ctx); !worked || err != nil {
		t.Fatalf("SMTP lost acknowledgement worked=%t: %v", worked, err)
	}
	if _, err := q.pool.Exec(ctx, "UPDATE closure_mail_deliveries SET next_attempt_at=now()"); err != nil {
		t.Fatal(err)
	}
	if worked, err := w.process(ctx); !worked || err != nil {
		t.Fatalf("SMTP retry worked=%t: %v", worked, err)
	}
	if err := q.enqueue(ctx, []events.BookingAffectedByClosure{duplicate, e}); err != nil {
		t.Fatal(err)
	}
	if worked, err := w.process(ctx); worked || err != nil {
		t.Fatalf("replayed closure notified again: %t %v", worked, err)
	}
	for range 2 {
		select {
		case raw := <-mails:
			msg, err := mail.ReadMessage(strings.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
			if err != nil {
				t.Fatal(err)
			}
			if msg.Header.Get("Message-ID") != "<closure."+e.ClosureID+"."+e.BookingID+"@room-booking.invalid>" || msg.Header.Get("To") != e.RecipientEmail {
				t.Fatal("closure mail recipient or message identity changed")
			}
			for _, detail := range []string{e.RoomName, e.Reason, e.SlotStart.Format("2006-01-02 15:04"), e.ClosureEnd.Format("2006-01-02 15:04"),
				"https://booking.example.test/#bookings/" + e.BookingID} {
				if !strings.Contains(string(body), detail) {
					t.Fatalf("missing mail detail %q", detail)
				}
			}
		case <-time.After(time.Second):
			t.Fatal("missing closure mail")
		}
	}
	var sent int
	if err := q.pool.QueryRow(ctx, "SELECT count(*) FROM closure_mail_deliveries WHERE status='sent' AND attempts=2").Scan(&sent); err != nil || sent != 1 {
		t.Fatalf("sent rows=%d, error=%v", sent, err)
	}
	expired := e
	expired.EventID, expired.ClosureID = uuid.NewString(), uuid.NewString()
	expired.ClosureEnd = start.Add(time.Second)
	if err := q.enqueue(ctx, []events.BookingAffectedByClosure{expired}); err != nil {
		t.Fatal(err)
	}
	if job, err := q.claim(ctx); err != nil || job != nil {
		t.Fatalf("expired closure was claimed: %v, %v", job, err)
	}
	scrape := httptest.NewRecorder()
	q.metricsHandler(retries).ServeHTTP(scrape, httptest.NewRequest("GET", "/metrics", nil))
	if scrape.Code != 200 {
		t.Fatal(scrape.Body.String())
	}
	for _, line := range []string{
		`room_booking_mail_pending{queue="closure"} 0`,
		`room_booking_mail_expired{queue="closure"} 1`,
		`room_booking_smtp_retries_total{queue="closure"} 1`,
		`room_booking_smtp_retries_total{queue="availability"} 0`,
	} {
		if !strings.Contains(scrape.Body.String(), line+"\n") {
			t.Errorf("missing metric %s", line)
		}
	}
}
