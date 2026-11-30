// Command worker runs the delivery workers: one dispatcher per channel, the sender pool and the reaper
// (D-02, D-08, D-09). It serves /metrics and /healthz on WORKER_METRICS_ADDR.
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

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/metrics"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/platform"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/provider"
)

var (
	_ delivery.Sender   = (*provider.Client)(nil)
	_ delivery.Recorder = (*metrics.Metrics)(nil)
)

func main() {
	if err := run(); err != nil {
		slog.Error("worker: failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, err := platform.LoadWorkerConfig(os.Getenv)
	if err != nil {
		return err
	}
	slog.Info("worker: config", "config", cfg.String())

	pool, err := platform.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	m := metrics.New()
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", m.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	srv := &http.Server{Addr: cfg.MetricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	serveErr := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	w := delivery.NewWorker(delivery.WorkerConfig{
		DB:        pool,
		Dial:      func(ctx context.Context) (*pgx.Conn, error) { return platform.ConnectLock(ctx, cfg.DatabaseURL) },
		Sender:    &provider.Client{BaseURL: cfg.ProviderURL},
		Recorder:  m,
		PoolSize:  cfg.PoolSize,
		ReapLimit: cfg.ReapLimit,
	})
	slog.Info("worker: started", "metrics", cfg.MetricsAddr)

	runErr := make(chan error, 1)
	go func() { runErr <- w.Run(ctx) }()

	select {
	case err := <-serveErr:
		stop() // the worker drains and releases its leases
		if err := <-runErr; err != nil {
			slog.Error("worker: shutdown", "err", err)
		}
		return fmt.Errorf("metrics server: %w", err)
	case err := <-runErr:
		shutdown(srv)
		slog.Info("worker: stopped")
		return err
	}
}

func shutdown(srv *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
