//go:build integration

package pg

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	conferencev1 "room-booking/internal/conference/v1"
	"room-booking/services/booking/internal/conference"
	"room-booking/services/booking/internal/domain"
)

func conferenceBooking(t *testing.T, s *Store) string {
	t.Helper()
	ctx := t.Context()
	room, err := s.CreateRoom(ctx, domain.RoomInput{Name: "Meeting"})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := s.pool.QueryRow(ctx, `WITH slot AS (
		INSERT INTO slots (room_id, starts_at, ends_at)
		VALUES ($1, now() + interval '1 day', now() + interval '1 day 30 minutes') RETURNING id
	), booking AS (
		INSERT INTO bookings (slot_id, user_id) SELECT id, $2 FROM slot RETURNING id
	)
	INSERT INTO conference_jobs (booking_id) SELECT id FROM booking RETURNING booking_id`, room.ID, domain.UserID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

var errLostReply = errors.New("connection lost after meeting creation")

func TestConferenceWakeupAfterCommit(t *testing.T) {
	ctx := t.Context()
	wakeup := make(chan struct{}, 1)
	store := NewWithConferenceWakeup(testStore(t).pool, wakeup)
	_, slots := subscriptionSlots(t, store)
	req := domain.BookingRequest{SlotID: slots[0].ID, IdempotencyKey: "with-video", CreateConferenceLink: true}

	// Force Commit to fail after a successful INSERT into conference_jobs.
	_, err := store.pool.Exec(ctx, `CREATE TABLE accepted_jobs (id uuid PRIMARY KEY);
		ALTER TABLE conference_jobs ADD CONSTRAINT accepted_job FOREIGN KEY (booking_id)
		REFERENCES accepted_jobs(id) DEFERRABLE INITIALLY DEFERRED`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateBooking(ctx, domain.UserID, req); err == nil || len(wakeup) != 0 {
		t.Fatalf("rollback: err=%v pending hints=%d", err, len(wakeup))
	}
	if _, err := store.pool.Exec(ctx, "ALTER TABLE conference_jobs DROP CONSTRAINT accepted_job"); err != nil {
		t.Fatal(err)
	}
	for _, slot := range slots {
		request := req
		request.SlotID = slot.ID
		request.IdempotencyKey = "video-" + slot.ID
		if _, err := store.CreateBooking(ctx, domain.UserID, request); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-wakeup:
	default:
		t.Fatal("committed conference jobs did not wake the worker")
	}
	req.IdempotencyKey = "video-" + req.SlotID
	if _, err := store.CreateBooking(ctx, domain.UserID, req); err != nil || len(wakeup) != 0 {
		t.Fatalf("idempotent replay: err=%v pending hints=%d", err, len(wakeup))
	}
	var jobs int
	if err := store.pool.QueryRow(ctx, "SELECT count(*) FROM conference_jobs").Scan(&jobs); err != nil || jobs != 2 {
		t.Fatalf("durable jobs=%d error=%v", jobs, err)
	}

	// A fresh worker has no hint from the old process and must drain both jobs
	// at startup, even when its fallback timer has not fired.
	delivered := make(chan string, 2)
	endpoint := conferenceTestEndpoint(t, "http", func(_ context.Context, id string) (string, error) {
		delivered <- id
		return "https://meet.example.test/" + id, nil
	})
	worker, err := conference.New(store.pool, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(runCtx, time.Hour, nil)
	}()
	defer func() {
		stop()
		<-done
		_ = worker.Close()
	}()
	seen := map[string]bool{}
	for range slots {
		select {
		case id := <-delivered:
			if seen[id] {
				t.Fatal("duplicate delivery after restart")
			}
			seen[id] = true
		case <-time.After(5 * time.Second):
			t.Fatal("worker waited for a hint instead of draining the committed backlog")
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var linked int
		err := store.pool.QueryRow(ctx, "SELECT count(*) FROM bookings WHERE conference_link IS NOT NULL").Scan(&linked)
		if err != nil {
			t.Fatal(err)
		}
		if linked == len(slots) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d recovered links are visible", linked)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type testMeetingService struct {
	conferencev1.UnimplementedConferenceServiceServer
	ensure func(context.Context, string) (string, error)
}

func (s testMeetingService) EnsureMeeting(ctx context.Context, req *conferencev1.EnsureMeetingRequest) (*conferencev1.EnsureMeetingResponse, error) {
	link, err := s.ensure(ctx, req.GetBookingId())
	if err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}
	return &conferencev1.EnsureMeetingResponse{ConferenceLink: link}, nil
}

func conferenceTestEndpoint(t *testing.T, transport string, ensure func(context.Context, string) (string, error)) string {
	t.Helper()
	if transport == "grpc" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		server := grpc.NewServer()
		conferencev1.RegisterConferenceServiceServer(server, testMeetingService{ensure: ensure})
		t.Cleanup(server.Stop)
		go func() { _ = server.Serve(listener) }()
		return "grpc://" + listener.Addr().String()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /meetings/{id}", func(w http.ResponseWriter, r *http.Request) {
		link, err := ensure(r.Context(), r.PathValue("id"))
		switch {
		case errors.Is(err, errLostReply):
			w.Header().Set("Content-Length", "100")
			_, _ = fmt.Fprint(w, "{")
		case err != nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			_, _ = fmt.Fprintf(w, `{"conferenceLink":%q}`, link)
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

func TestConferenceJobRetryAndCancellation(t *testing.T) {
	for _, transport := range []string{"http", "grpc"} {
		t.Run(transport, func(t *testing.T) { testConferenceDelivery(t, transport) })
	}
}

func testConferenceDelivery(t *testing.T, transport string) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	id := conferenceBooking(t, s)
	firstID := id
	link := "https://meet.example.test/meetings/" + id
	var requests atomic.Int32
	var created sync.Map
	entered, release := make(chan struct{}, 1), make(chan struct{}, 1)
	var cancelDuringRequest atomic.Bool
	endpoint := conferenceTestEndpoint(t, transport, func(ctx context.Context, bookingID string) (string, error) {
		n := requests.Add(1)
		if n <= 3 && bookingID != firstID {
			t.Errorf("retry used unexpected booking ID %s", bookingID)
		}
		if n == 1 {
			return "", errors.New("provider temporarily unavailable")
		}
		link, reused := created.LoadOrStore(bookingID, "https://meet.example.test/meetings/"+bookingID)
		if n == 2 {
			return "", errLostReply
		}
		if n == 3 && !reused {
			t.Error("retry created another meeting after the provider lost its reply")
		}
		if cancelDuringRequest.Load() {
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return link.(string), nil
	})
	newWorker := func() *conference.Worker {
		t.Helper()
		w, err := conference.New(s.pool, endpoint)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		return w
	}
	worker := newWorker()
	for range 2 {
		if processed, err := worker.RunOnce(ctx); !processed || err == nil {
			t.Fatalf("failed delivery: processed=%v err=%v", processed, err)
		}
		var attempt int
		var future bool
		if err := s.pool.QueryRow(ctx, "SELECT attempts, available_at > now() FROM conference_jobs WHERE booking_id=$1", id).Scan(&attempt, &future); err != nil || attempt == 0 || !future {
			t.Fatalf("retry was not scheduled: attempts=%d future=%t err=%v", attempt, future, err)
		}
		if _, err := s.pool.Exec(ctx, "UPDATE conference_jobs SET available_at=now() WHERE booking_id=$1", id); err != nil {
			t.Fatal(err)
		}
		worker = newWorker()
	}
	run := func(w *conference.Worker, want bool) {
		t.Helper()
		if processed, err := w.RunOnce(ctx); processed != want || err != nil {
			t.Fatalf("processed=%v want=%v err=%v", processed, want, err)
		}
	}
	assertState := func(wantLink string) {
		t.Helper()
		var got string
		var jobs int
		if err := s.pool.QueryRow(ctx, `SELECT coalesce(conference_link, ''),
			(SELECT count(*) FROM conference_jobs WHERE booking_id=b.id) FROM bookings b WHERE id=$1`, id).Scan(&got, &jobs); err != nil || got != wantLink || jobs != 0 {
			t.Fatalf("link=%q want=%q jobs=%d err=%v", got, wantLink, jobs, err)
		}
	}
	run(worker, true)
	assertState(link)
	run(worker, false)
	if _, err := s.CancelBooking(ctx, domain.UserID, id); err != nil {
		t.Fatal(err)
	}
	assertState("")

	// No network request is needed for an already cancelled booking.
	id = conferenceBooking(t, s)
	if _, err := s.CancelBooking(ctx, domain.UserID, id); err != nil {
		t.Fatal(err)
	}
	run(worker, true)
	assertState("")
	if requests.Load() != 3 {
		t.Fatalf("provider received %d calls", requests.Load())
	}

	// While the provider is running, cancellation and another worker must progress.
	id = conferenceBooking(t, s)
	cancelDuringRequest.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := worker.RunOnce(ctx)
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not receive call")
	}
	run(newWorker(), false)
	if _, err := s.CancelBooking(ctx, domain.UserID, id); err != nil {
		t.Fatal(err)
	}
	release <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	assertState("")
}

func TestConferenceStaleWorkerCannotCompleteNewLease(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	id := conferenceBooking(t, s)
	nextToken := uuid.New()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Simulate a lease takeover that happens before the first HTTP call returns.
		_, err := s.pool.Exec(ctx, "UPDATE conference_jobs SET lease_token=$2 WHERE booking_id=$1", id, nextToken)
		if err != nil {
			t.Error(err)
		}
		_, _ = fmt.Fprint(w, `{"conferenceLink":"https://meet.example.test/stale"}`)
	}))
	defer provider.Close()
	worker, err := conference.New(s.pool, provider.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = worker.Close() })
	if _, err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var token uuid.UUID
	err = s.pool.QueryRow(ctx, `SELECT j.lease_token FROM conference_jobs j JOIN bookings b ON b.id=j.booking_id
		WHERE j.booking_id=$1 AND b.conference_link IS NULL`, id).Scan(&token)
	if err != nil || token != nextToken {
		t.Fatalf("stale worker completed another lease: token=%s err=%v", token, err)
	}
}
