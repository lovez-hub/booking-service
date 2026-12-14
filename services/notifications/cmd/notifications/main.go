package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"room-booking/services/notifications/internal/notifications"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := notifications.Run(ctx); err != nil {
		slog.Error("notification service stopped", "error", err)
		os.Exit(1)
	}
}
