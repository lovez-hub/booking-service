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
	"github.com/jackc/pgx/v5"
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

type scheduleEditTracer struct {
	once sync.Once
	edit func()
}

func (tr *scheduleEditTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
	if strings.Contains(query.SQL, "scheduled_slots") {
		tr.once.Do(tr.edit)
	}
	return ctx
}

func (*scheduleEditTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestScheduleEditDuringAvailabilityRead(t *testing.T) {
	for _, path := range []string{"slots", "alternatives"} {
		t.Run(path, func(t *testing.T) {
			ctx := t.Context()
			s := testStore(t)
			if err := s.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			room, err := s.CreateRoom(ctx, domain.RoomInput{Name: "Design"})
			if err != nil {
				t.Fatal(err)
			}
			day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 45)
			schedule := domain.Schedule{RoomID: room.ID, DaysOfWeek: []int{1, 2, 3, 4, 5, 6, 7}, StartTime: "09:00", EndTime: "10:00"}
			if _, err := s.CreateSchedule(ctx, schedule); err != nil {
				t.Fatal(err)
			}
			if slots, err := s.Slots(ctx, room.ID, day); err != nil || len(slots) != 2 {
				t.Fatalf("initial slots = %v, err = %v", slots, err)
			}
			cfg := s.pool.Config()
			edited := false
			cfg.ConnConfig.Tracer = &scheduleEditTracer{edit: func() {
				schedule.StartTime, schedule.EndTime = "09:15", "10:15"
				if _, err := s.UpdateSchedule(ctx, schedule); err != nil {
					t.Fatal(err)
				}
				edited = true
			}}
			pool, err := pgxpool.NewWithConfig(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			reader := New(pool)
			read := func() ([]domain.Slot, error) {
				if path == "slots" {
					return reader.Slots(ctx, room.ID, day)
				}
				matches, err := reader.Alternatives(ctx, day, day.Add(24*time.Hour), domain.RoomFilter{}, 10)
				slots := make([]domain.Slot, len(matches))
				for i, match := range matches {
					slots[i] = match.Slot
				}
				return slots, err
			}
			slots, err := read()
			if !edited || err != nil || len(slots) != 2 || slots[1].Start.Sub(slots[0].Start) != 30*time.Minute {
				t.Fatalf("inconsistent read during edit: edited=%t slots=%v err=%v", edited, slots, err)
			}
			slots, err = read()
			if err != nil || len(slots) != 2 || !slots[0].Start.Equal(day.Add(9*time.Hour+15*time.Minute)) {
				t.Fatalf("expected updated schedule: slots=%v err=%v", slots, err)
			}
		})
	}
}
