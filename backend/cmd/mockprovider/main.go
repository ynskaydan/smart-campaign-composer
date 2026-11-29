// Command mockprovider runs the mock SMS and email provider (D-07, D-09).
// It has its own database. It applies its embedded migrations at startup (D-11).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/mockprovider"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/platform"
)

func main() {
	if err := run(); err != nil {
		slog.Error("mockprovider: failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, err := mockprovider.LoadConfig(os.Getenv)
	if err != nil {
		return err
	}
	slog.Info("mockprovider: config", "config", cfg.String())

	pool, err := platform.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := mockprovider.Migrate(ctx, pool); err != nil {
		return err
	}
	if err := mockprovider.Purge(ctx, pool, mockprovider.Retention); err != nil {
		return err
	}
	go purgeLoop(ctx, pool)

	s := &mockprovider.Server{DB: pool, Config: cfg}
	srv := &http.Server{Addr: ":8081", Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}

	serveErr := make(chan error, 1)
	go func() {
		slog.Info("mockprovider: listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	slog.Info("mockprovider: stopped")
	return nil
}

// purgeLoop deletes data older than the retention (D-07) every hour.
func purgeLoop(ctx context.Context, pool *pgxpool.Pool) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := mockprovider.Purge(ctx, pool, mockprovider.Retention); err != nil {
				slog.Error("mockprovider: purge", "err", err)
			}
		}
	}
}
