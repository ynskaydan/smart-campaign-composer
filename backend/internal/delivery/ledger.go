package delivery

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/store"
)

// Lease identifies the ownership of a claimed row. Every status change uses both values (D-02).
type Lease struct {
	ID      int64
	Version int64
}

// Claim takes the oldest due row of a channel and moves it to in_flight with lease_version + 1.
// q must be the connection that holds the dispatcher lock of the channel. The SQL checks the lock.
// pgx.ErrNoRows: no due row, or q does not hold the lock.
func Claim(ctx context.Context, q store.DBTX, ch Channel) (store.Delivery, error) {
	key := LockKey(ch)
	if key == 0 {
		return store.Delivery{}, unknownChannel(ch)
	}
	return store.New(q).ClaimOne(ctx, store.ClaimOneParams{
		Channel: string(ch),
		LockNs:  pgtype.Uint32{Uint32: uint32(LockNamespace), Valid: true}, //nolint:gosec // constants, positive.
		LockKey: pgtype.Uint32{Uint32: uint32(key), Valid: true},           //nolint:gosec // 1 or 2.
	})
}

// The fenced updates return true when exactly one row changed. False means the lease is lost.
// The caller logs it, drops the result and changes no counter (D-02).

// MarkSent: the provider accepted the message (or replayed it).
func MarkSent(ctx context.Context, q store.DBTX, l Lease, providerMessageID string) (bool, error) {
	n, err := store.New(q).MarkSent(ctx, store.MarkSentParams{ID: l.ID, LeaseVersion: l.Version, ProviderMessageID: providerMessageID})
	return changed(n, err, "mark sent")
}

// MarkRetry schedules the next attempt. startBudget sets deadline_at once (D-08). A cancelled campaign
// ends the row as cancelled (D-06).
func MarkRetry(ctx context.Context, q store.DBTX, l Lease, next time.Time, startBudget bool, lastErr string) (bool, error) {
	n, err := store.New(q).MarkRetry(ctx, store.MarkRetryParams{
		ID: l.ID, LeaseVersion: l.Version,
		NextAttemptAt: pgtype.Timestamptz{Time: next, Valid: true},
		StartBudget:   startBudget, LastError: lastErr,
	})
	return changed(n, err, "mark retry")
}

// MarkFailed: a permanent failure, or the budget is used up.
func MarkFailed(ctx context.Context, q store.DBTX, l Lease, lastErr string) (bool, error) {
	n, err := store.New(q).MarkFailed(ctx, store.MarkFailedParams{ID: l.ID, LeaseVersion: l.Version, LastError: lastErr})
	return changed(n, err, "mark failed")
}

// MarkSkipped: no request went out (consent withdrawn after approval).
func MarkSkipped(ctx context.Context, q store.DBTX, l Lease, reason string) (bool, error) {
	n, err := store.New(q).MarkSkipped(ctx, store.MarkSkippedParams{ID: l.ID, LeaseVersion: l.Version, LastError: reason})
	return changed(n, err, "mark skipped")
}

// ReleaseLease is the graceful-shutdown release. It increments lease_version (D-02, D-09).
func ReleaseLease(ctx context.Context, q store.DBTX, l Lease) (bool, error) {
	n, err := store.New(q).ReleaseLease(ctx, store.ReleaseLeaseParams{ID: l.ID, LeaseVersion: l.Version})
	return changed(n, err, "release lease")
}

// Requeue puts a claimed row back without a request, to run at next. The worker uses it when the channel is
// paused after a 429 (D-08). It increments lease_version (D-02).
func Requeue(ctx context.Context, q store.DBTX, l Lease, next time.Time) (bool, error) {
	n, err := store.New(q).RequeueLease(ctx, store.RequeueLeaseParams{
		ID: l.ID, LeaseVersion: l.Version, NextAttemptAt: pgtype.Timestamptz{Time: next, Valid: true},
	})
	return changed(n, err, "requeue")
}

// Reaped is the result of one reaper run.
type Reaped struct {
	Released int64            // rows released, whatever the new status
	Failed   map[string]int64 // channel -> rows that the reaper set to failed (reap limit)
}

// ReapExpired releases every in_flight row whose lease ended. It increments lease_version and reap_count (D-02).
// A row of a cancelled campaign ends as cancelled. At reap_count + 1 >= limit a row ends as failed.
// limit must be at least 1.
func ReapExpired(ctx context.Context, q store.DBTX, limit int) (Reaped, error) {
	if limit < 1 {
		return Reaped{}, fmt.Errorf("delivery: reap: limit %d is below 1", limit)
	}
	rows, err := store.New(q).ReapExpired(ctx, int32(limit)) //nolint:gosec // limit is checked above and capped by config.
	if err != nil {
		return Reaped{}, fmt.Errorf("delivery: reap: %w", err)
	}
	r := Reaped{Released: int64(len(rows)), Failed: map[string]int64{}}
	for _, row := range rows {
		if row.Status == "failed" {
			r.Failed[row.Channel]++
		}
	}
	return r, nil
}

func changed(n int64, err error, what string) (bool, error) {
	if err != nil {
		return false, fmt.Errorf("delivery: %s: %w", what, err)
	}
	return n == 1, nil
}

// ConsentOK checks consent at send time (D-03, D-06). The user of the row must be opted in on the channel.
// One opt-out among the users with the same recipient key blocks the send (D-07).
func ConsentOK(ctx context.Context, q store.DBTX, ch Channel, userID int64, recipient string) (bool, error) {
	var ok bool
	var err error
	switch ch {
	case SMS:
		ok, err = store.New(q).ConsentOKSMS(ctx, store.ConsentOKSMSParams{UserID: userID, Recipient: recipient})
	case Email:
		ok, err = store.New(q).ConsentOKEmail(ctx, store.ConsentOKEmailParams{UserID: userID, Recipient: recipient})
	default:
		return false, unknownChannel(ch)
	}
	if err != nil {
		return false, fmt.Errorf("delivery: consent: %w", err)
	}
	return ok, nil
}
