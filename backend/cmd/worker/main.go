// Command worker runs the delivery workers.
// Skeleton: it waits for a stop signal. Drain and lease release come later (D-09).
package main

import (
	"context"
	"log/slog"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	slog.Info("worker: started")
	<-ctx.Done()
	slog.Info("worker: stopped")
}
