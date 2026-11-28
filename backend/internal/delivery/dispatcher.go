package delivery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/store"
)

// IdleWait is the wait after a claim that found no row. Without it an idle channel runs about 95 claim
// queries per second for nothing (every token would be a query).
const IdleWait = 500 * time.Millisecond

// loopParams are the steps of the claim loop. Tests replace them with fakes.
type loopParams struct {
	// Wait blocks until the limiter gives a token.
	Wait func(ctx context.Context) error
	// Claim takes one row on the lock connection. pgx.ErrNoRows means idle.
	Claim func(ctx context.Context) (store.Delivery, error)
	// Out hands a claimed row to the sender pool.
	Out func(ctx context.Context, row store.Delivery) error
	// Sleep waits for d or until the context ends.
	Sleep func(ctx context.Context, d time.Duration) error
	// Idle is the wait after an idle claim. Zero means IdleWait.
	Idle time.Duration
}

// claimLoop runs token, claim, hand-over until the context ends or a step fails.
// A claim error that is not "no rows" means the lock connection is broken. The loop stops at once,
// so a leader that lost its lock cannot claim or send any more (D-08, option C).
func claimLoop(ctx context.Context, p loopParams) error {
	idle := p.Idle
	if idle == 0 {
		idle = IdleWait
	}
	for {
		if err := p.Wait(ctx); err != nil {
			return err
		}
		row, err := p.Claim(ctx)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if err := p.Sleep(ctx, idle); err != nil {
				return err
			}
			continue
		case err != nil:
			return fmt.Errorf("delivery: claim: %w", err)
		}
		if err := p.Out(ctx, row); err != nil {
			return err
		}
	}
}

// sleepCtx waits for d or until the context ends.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
