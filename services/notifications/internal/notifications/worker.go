package notifications

import (
	"context"
	"log/slog"
	"time"
)

const smtpTimeout = 8 * time.Second

type worker struct {
	queue interface {
		claim(context.Context) (*delivery, error)
		finish(context.Context, *delivery, string, time.Duration) error
	}
	send func(context.Context, *delivery) error
}

func (w worker) run(ctx context.Context) {
	for ctx.Err() == nil {
		worked, err := w.process(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Error("notification queue temporarily unavailable", "error", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (w worker) process(ctx context.Context) (bool, error) {
	d, err := w.queue.claim(ctx)
	if err != nil || d == nil {
		return false, err
	}
	now := time.Now()
	expires := d.expiresAt()
	if !expires.After(now) {
		return true, w.queue.finish(ctx, d, "expired", 0)
	}
	deadline := now.Add(smtpTimeout)
	if expires.Before(deadline) {
		deadline = expires
	}
	sendCtx, cancel := context.WithDeadline(ctx, deadline)
	err = w.send(sendCtx, d)
	cancel()
	if err == nil {
		return true, w.queue.finish(ctx, d, "sent", 0)
	}
	// An SMTP reply may contain the recipient or other private data.
	slog.Warn("SMTP delivery unconfirmed", "delivery_id", d.ID, "attempt", d.Attempts)
	if !time.Now().Before(expires) {
		return true, w.queue.finish(ctx, d, "expired", 0)
	}
	retry := time.Second << min(d.Attempts-1, 8)
	return true, w.queue.finish(ctx, d, "pending", retry)
}
