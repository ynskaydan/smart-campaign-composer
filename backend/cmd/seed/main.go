// Command seed writes fake users into the app database. It runs once and exits.
// If the users table has rows, it does nothing.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/platform"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/store"
)

func main() {
	if err := run(context.Background()); err != nil {
		slog.Error("seed: failed", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }() // The seed result is already committed or rolled back.

	var ds Dataset
	err = platform.WithTx(ctx, conn, func(tx pgx.Tx) error {
		// Block a second seed run until this transaction ends.
		if _, err := tx.Exec(ctx, "LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		n, err := store.New(tx).CountUsers(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			slog.Info("seed: already seeded", "users", n)
			return nil
		}

		now := time.Now().UTC().Truncate(time.Hour)
		ds = generate(rand.New(rand.NewPCG(42, 1)), now) //nolint:gosec // Seed data must be deterministic. Not a security use.

		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"users"},
			[]string{"id", "first_name", "last_name", "email", "phone", "city", "language"},
			pgx.CopyFromSlice(len(ds.Users), func(i int) ([]any, error) {
				u := ds.Users[i]
				return []any{u.ID, u.FirstName, u.LastName, u.Email, u.Phone, u.City, u.Language}, nil
			})); err != nil {
			return fmt.Errorf("copy users: %w", err)
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"consents"},
			[]string{"user_id", "channel", "status"},
			pgx.CopyFromSlice(len(ds.Consents), func(i int) ([]any, error) {
				c := ds.Consents[i]
				return []any{c.UserID, c.Channel, c.Status}, nil
			})); err != nil {
			return fmt.Errorf("copy consents: %w", err)
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"events"},
			[]string{"user_id", "type", "occurred_at"},
			pgx.CopyFromSlice(len(ds.Events), func(i int) ([]any, error) {
				e := ds.Events[i]
				return []any{e.UserID, e.Type, e.OccurredAt}, nil
			})); err != nil {
			return fmt.Errorf("copy events: %w", err)
		}
		// Users have explicit ids. Move the identity sequence past them.
		if _, err := tx.Exec(ctx,
			"SELECT setval(pg_get_serial_sequence('users', 'id'), (SELECT max(id) FROM users))"); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if ds.Users == nil {
		return nil // already seeded
	}
	slog.Info("seed: done", "users", len(ds.Users), "consents", len(ds.Consents), "events", len(ds.Events))
	return nil
}
