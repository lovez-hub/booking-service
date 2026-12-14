//go:build integration

package pg

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"room-booking/services/booking/internal/domain"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL must point to a PostgreSQL test database")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := "test_booking_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return New(pool)
}

func TestConcurrentMaterialization(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	room, err := s.CreateRoom(ctx, domain.RoomInput{Name: "Design"})
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2040, 1, 2, 0, 0, 0, 0, time.UTC) // Monday
	schedule := domain.Schedule{RoomID: room.ID, DaysOfWeek: []int{1}, StartTime: "08:05", EndTime: "09:20"}
	if _, err = s.CreateSchedule(ctx, schedule); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateSchedule(ctx, schedule); !errors.Is(err, domain.ErrScheduleExists) {
		t.Fatalf("repeated schedule: %v", err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	const readers = 8
	results := make([][]domain.Slot, readers)
	for i := range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			slots, err := s.Slots(ctx, room.ID, date)
			if err != nil {
				t.Error(err)
			}
			results[i] = slots
		}()
	}
	close(start)
	wg.Wait()
	for _, slots := range results {
		if len(slots) != 2 || len(results[0]) != 2 {
			t.Fatalf("expected two complete intervals, got %v", results)
		}
		for i, slot := range slots {
			start := date.Add(8*time.Hour + 5*time.Minute + time.Duration(i)*30*time.Minute)
			if slot.ID != results[0][i].ID || !slot.Start.Equal(start) || !slot.End.Equal(start.Add(30*time.Minute)) {
				t.Fatalf("unexpected interval or unstable ID: %+v", slot)
			}
		}
	}
	offDay, err := s.Slots(ctx, room.ID, date.AddDate(0, 0, 1))
	if err != nil || len(offDay) != 0 {
		t.Fatalf("unscheduled weekday: %v, %v", offDay, err)
	}
}
