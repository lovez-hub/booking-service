package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"room-booking/services/booking/internal/app"
	"room-booking/services/booking/internal/config"
)

func main() {
	if len(os.Args) > 2 || (len(os.Args) == 2 && os.Args[1] != "create-admin") {
		fmt.Fprintln(os.Stderr, "usage: room-booking [create-admin]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load()
	if err == nil && len(os.Args) == 2 {
		var input adminInput
		input, err = readAdmin(os.Stdin)
		if err == nil {
			err = app.CreateAdmin(ctx, cfg, input.Email, input.Password)
		}
	} else if err == nil {
		err = app.Run(ctx, cfg)
	}
	if err != nil {
		slog.Error("booking command failed", "error", err)
		os.Exit(1)
	}
}
