// Command api runs the HTTP API.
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

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/httpapi"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/llm"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/metrics"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/platform"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

// Both concrete LLM types must fit the interface of the consumer (D-11).
var (
	_ segment.Completer = llm.Mock{}
	_ segment.Completer = (*llm.Anthropic)(nil)
	_ content.Streamer  = llm.Mock{}
	_ content.Streamer  = (*llm.Anthropic)(nil)
)

// mockChunkDelay lets the UI show the mock stream (D-09).
const mockChunkDelay = 40 * time.Millisecond

func main() {
	if err := run(); err != nil {
		slog.Error("api: failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, err := platform.LoadConfig(os.Getenv)
	if err != nil {
		return err
	}
	model, err := llm.CheckModel(cfg.AnthropicModel)
	if err != nil {
		return fmt.Errorf("ANTHROPIC_MODEL: %w", err)
	}
	cfg.AnthropicModel = model
	slog.Info("api: config", "config", cfg.String())
	for _, w := range cfg.Warnings() {
		slog.Warn("api: " + w)
	}

	pool, err := platform.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	var completer segment.Completer = llm.Mock{}
	var streamer content.Streamer = llm.Mock{ChunkDelay: mockChunkDelay}
	if cfg.MockLLM() {
		slog.Warn("api: MOCK LLM active. ANTHROPIC_API_KEY is empty (D-01, D-09)")
	} else {
		a := llm.NewAnthropic(cfg.AnthropicAPIKey, cfg.AnthropicModel, "")
		completer, streamer = a, a
	}
	campaigns := &campaign.Service{DB: pool, Tx: pool, LLM: streamer, Now: time.Now}

	// One snapshot per campaign per tick goes to all SSE clients (D-09).
	live := httpapi.NewBroadcaster(func(ctx context.Context, id int64) (httpapi.Snapshot, error) {
		v, err := campaigns.Get(ctx, id)
		if err != nil {
			return httpapi.Snapshot{}, err
		}
		counts, err := delivery.Stats(ctx, pool, id)
		if err != nil {
			return httpapi.Snapshot{}, err
		}
		snap := httpapi.NewSnapshot(id, v.Status, counts, time.Now())
		snap.ScheduledAt = v.ScheduledAt
		return snap, nil
	}, time.Second)
	liveCtx, stopLive := context.WithCancel(ctx)
	defer stopLive()
	liveDone := make(chan struct{})
	go func() { defer close(liveDone); live.Run(liveCtx) }()

	router := httpapi.NewRouter(httpapi.Deps{
		Token:   cfg.AppToken,
		MockLLM: cfg.MockLLM(),
		Generate: func(ctx context.Context, brief string) (segment.Result, error) {
			return segment.Generate(ctx, completer, brief)
		},
		CountAudience: func(ctx context.Context, f segment.Fragment) (delivery.Counts, error) {
			return delivery.CountAudience(ctx, pool, f)
		},
		Ping:      pool.Ping,
		Campaigns: campaigns,
		Live:      live,
		Metrics:   metrics.New().Handler(),
	})

	// No WriteTimeout: the SSE route needs long-lived responses (D-09).
	srv := &http.Server{
		Addr:              ":8080",
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		slog.Info("api: listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	slog.Info("api: shutting down")
	// Stop the live broadcaster first. It closes the SSE streams, so Shutdown does not wait for them.
	stopLive()
	<-liveDone

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	slog.Info("api: stopped")
	return nil
}
