//go:build integration

package cache

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/repository"
)

type slotSource struct {
	repository.RoomRepository
	version atomic.Int64
	read    func(context.Context) ([]domain.Slot, error)
}

func (s *slotSource) SlotsVersion(context.Context, string) (int64, error) {
	return s.version.Load(), nil
}

func (s *slotSource) RoomsVersion(context.Context) (int64, error) { return 0, nil }

func (s *slotSource) Slots(ctx context.Context, _ string, _ time.Time) ([]domain.Slot, error) {
	return s.read(ctx)
}

func testClient(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set TEST_REDIS_ADDR to run Redis integration tests")
	}
	client := NewClient(addr)
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	return client
}

func TestUnavailableRedisFallsBackToSource(t *testing.T) {
	client := NewClient("unused")
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	sourceErr := errors.New("source unavailable")
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"authoritative slots", nil},
		{"source error", sourceErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source := &slotSource{read: func(context.Context) ([]domain.Slot, error) {
				if tt.err != nil {
					return nil, tt.err
				}
				return []domain.Slot{{ID: "fresh"}}, nil
			}}
			slots, err := NewRooms(source, client, t.Name()).Slots(t.Context(), "room", time.Now())
			if !errors.Is(err, tt.err) || (err == nil && (len(slots) != 1 || slots[0].ID != "fresh")) {
				t.Fatalf("slots = %+v, error %v", slots, err)
			}
		})
	}
}

func TestLateCacheFillCannotOverwriteCurrentSlots(t *testing.T) {
	client := testClient(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	source := &slotSource{read: func(ctx context.Context) ([]domain.Slot, error) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return []domain.Slot{{ID: "old"}}, nil
			}
		}
		return []domain.Slot{{ID: "new"}}, nil
	}}
	rooms := NewRooms(source, client, uuid.NewString())
	date := time.Now().UTC()
	done := make(chan error, 1)
	go func() {
		_, err := rooms.Slots(ctx, "room", date)
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	source.version.Add(1)
	checkCurrent := func() {
		t.Helper()
		slots, err := rooms.Slots(ctx, "room", date)
		if err != nil || len(slots) != 1 || slots[0].ID != "new" {
			t.Fatalf("current slots = %+v, error %v", slots, err)
		}
	}
	checkCurrent()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	checkCurrent()
	if got := calls.Load(); got != 2 {
		t.Fatalf("source reads = %d, want two cache fills", got)
	}
}

func TestReloadsExpiredAndMalformedEntries(t *testing.T) {
	client := testClient(t)
	ctx := t.Context()
	for _, tt := range []struct {
		name string
		raw  string
	}{
		{"expired", `["stale"]`},
		{"malformed", `broken[`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			key := uuid.NewString()
			if err := client.Set(ctx, key, tt.raw, time.Minute).Err(); err != nil {
				t.Fatal(err)
			}
			if tt.name == "expired" {
				if err := client.PExpireAt(ctx, key, time.Unix(1, 0)).Err(); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			for range 2 {
				got, err := cached(ctx, client, key, func(context.Context) ([]string, error) {
					calls++
					return []string{"fresh"}, nil
				})
				if err != nil || len(got) != 1 || got[0] != "fresh" {
					t.Fatalf("cached data = %v, error %v", got, err)
				}
			}
			if calls != 1 {
				t.Fatalf("source reads = %d, want one cache fill", calls)
			}
		})
	}
}
