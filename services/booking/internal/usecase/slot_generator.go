package usecase

import (
	"context"
	"log/slog"
	"time"
)

// RunSlotGenerator extends the initial window at UTC midnight, retrying failed refreshes.
func RunSlotGenerator(ctx context.Context, refresh func(context.Context) error) {
	var retry bool
	for ctx.Err() == nil {
		next := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		delay := time.Until(next)
		if retry {
			delay = time.Minute
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		err := refresh(ctx)
		retry = err != nil
		if retry && ctx.Err() == nil {
			slog.Error("refresh slot window", "error", err)
		}
	}
}
