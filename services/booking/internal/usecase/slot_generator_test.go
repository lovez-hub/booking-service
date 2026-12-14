package usecase_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"room-booking/services/booking/internal/usecase"
)

func TestSlotWindowRetriesAndReturnsToMidnight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls []time.Time
		done := make(chan struct{})
		go func() {
			defer close(done)
			usecase.RunSlotGenerator(ctx, func(context.Context) error {
				calls = append(calls, time.Now().UTC())
				if len(calls) == 1 {
					return errors.New("database unavailable")
				}
				return nil
			})
		}()
		synctest.Wait()
		midnight := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		time.Sleep(time.Until(midnight.Add(24*time.Hour + time.Second)))
		synctest.Wait()
		cancel()
		<-done
		if len(calls) != 3 || !calls[0].Equal(midnight) || !calls[1].Equal(midnight.Add(time.Minute)) || !calls[2].Equal(midnight.AddDate(0, 0, 1)) {
			t.Fatalf("unexpected refresh times: %v", calls)
		}
	})
}
