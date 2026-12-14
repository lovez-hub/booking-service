//go:build integration

package notifications

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"room-booking/internal/events"
)

func testQueue(t *testing.T) queue {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("TEST_DATABASE_URL must point to a PostgreSQL test database")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := "test_mail_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	q := queue{pool}
	if err := q.migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return q
}

func testMatch(start time.Time) events.AvailabilityMatched {
	return events.AvailabilityMatched{
		SchemaVersion: 1, EventID: uuid.NewString(), SubscriptionID: uuid.NewString(), RecipientEmail: "owner@example.test",
		RoomID: uuid.NewString(), RoomName: "Signals", SlotID: uuid.NewString(), SlotStart: start,
	}
}

// capturedSMTP loses the acknowledgement of the first accepted message. A
// second, confirmed delivery must reuse the same logical Message-ID.
func capturedSMTP(t *testing.T) (string, <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mails := make(chan string, 2)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 2; i++ {
			conn, err := ln.Accept()
			if err != nil {
				if !errors.Is(err, net.ErrClosed) {
					t.Error(err)
				}
				return
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			c := textproto.NewConn(conn)
			err = c.PrintfLine("220 localhost ESMTP")
			for err == nil {
				var cmd string
				cmd, err = c.ReadLine()
				if err != nil {
					break
				}
				if cmd == "DATA" {
					if err = c.PrintfLine("354 send message"); err == nil {
						var body []byte
						body, err = c.ReadDotBytes()
						if err == nil {
							mails <- string(body)
							if i == 1 {
								err = c.PrintfLine("250 accepted")
							}
						}
					}
					break
				}
				err = c.PrintfLine("250 OK")
			}
			_ = c.Close()
			if err != nil {
				t.Error(err)
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})
	return ln.Addr().String(), mails
}

func TestDurableMailReplayAfterLostAcknowledgement(t *testing.T) {
	q := testQueue(t)
	ctx := t.Context()
	m := testMatch(time.Now().Add(time.Hour))
	addr, mails := capturedSMTP(t)
	sender := smtpSender{addr: addr, from: "rooms@example.test", publicURL: testURL()}
	w := worker{q, sender.send}
	var writers sync.WaitGroup
	for range 6 {
		writers.Go(func() {
			if err := q.enqueue(ctx, []events.AvailabilityMatched{m, m}); err != nil {
				t.Error(err)
			}
		})
	}
	writers.Wait()
	if worked, err := w.process(ctx); !worked || err != nil {
		t.Fatalf("first attempt=%t err=%v", worked, err)
	}
	var pending bool
	if err := q.pool.QueryRow(ctx, `SELECT status='pending' AND next_attempt_at>statement_timestamp() AND attempts=1
		FROM mail_deliveries WHERE subscription_id=$1`, m.SubscriptionID).Scan(&pending); err != nil || !pending {
		t.Fatalf("uncertain delivery not scheduled for retry: %v", err)
	}
	if _, err := q.pool.Exec(ctx, "UPDATE mail_deliveries SET next_attempt_at=now()"); err != nil {
		t.Fatal(err)
	}
	if worked, err := w.process(ctx); !worked || err != nil {
		t.Fatalf("retry=%t err=%v", worked, err)
	}
	if err := q.enqueue(ctx, []events.AvailabilityMatched{m}); err != nil {
		t.Fatal(err)
	}
	if worked, err := w.process(ctx); worked || err != nil {
		t.Fatalf("handled duplicate after successful delivery: %v", err)
	}
	var sent int
	if err := q.pool.QueryRow(ctx, "SELECT count(*) FROM mail_deliveries WHERE status='sent' AND sent_at IS NOT NULL AND attempts=2").Scan(&sent); err != nil || sent != 1 {
		t.Fatalf("sent deliveries %d, err=%v", sent, err)
	}
	for range 2 {
		select {
		case raw := <-mails:
			if !strings.Contains(raw, fmt.Sprintf("Message-ID: <availability.%s@room-booking.invalid>", m.SubscriptionID)) {
				t.Fatal("Message-ID changed between SMTP attempts")
			}
		case <-time.After(time.Second):
			t.Fatal("mail did not reach SMTP server")
		}
	}
}

func TestMailExpiryAndLeaseRecovery(t *testing.T) {
	q := testQueue(t)
	ctx := t.Context()
	m := testMatch(time.Now().Add(time.Hour))
	if err := q.enqueue(ctx, []events.AvailabilityMatched{testMatch(time.Now().Add(-time.Hour)), m}); err != nil {
		t.Fatal(err)
	}
	first, err := q.claim(ctx)
	if err != nil || first == nil || first.ID != m.SubscriptionID {
		t.Fatalf("first claim: %+v, %v", first, err)
	}
	if dup, err := q.claim(ctx); err != nil || dup != nil {
		t.Fatalf("duplicate lease: %+v, %v", dup, err)
	}
	if _, err := q.pool.Exec(ctx, "UPDATE mail_deliveries SET next_attempt_at=now(),slot_start=now()-interval '1 minute' WHERE subscription_id=$1", m.SubscriptionID); err != nil {
		t.Fatal(err)
	}
	w := worker{q, func(context.Context, *delivery) error { t.Fatal("attempted to mail an expired slot"); return nil }}
	if worked, err := w.process(ctx); err != nil || !worked {
		t.Fatalf("expiry %v, %v", worked, err)
	}
	if err := q.finish(ctx, first, "sent", 0); err != nil {
		t.Fatal(err)
	}
	var expired int
	if err := q.pool.QueryRow(ctx, "SELECT count(*) FROM mail_deliveries WHERE status='expired' AND sent_at IS NULL").Scan(&expired); err != nil || expired != 2 {
		t.Fatalf("expired=%d, error=%v", expired, err)
	}
}
