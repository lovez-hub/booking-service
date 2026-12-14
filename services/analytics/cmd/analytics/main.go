package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"room-booking/services/analytics/internal/analytics"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := analytics.LoadConfig()
	if err == nil {
		err = analytics.Run(ctx, cfg)
	}
	if err != nil {
		slog.Error("analytics stopped", "error", err)
		os.Exit(1)
	}
}
