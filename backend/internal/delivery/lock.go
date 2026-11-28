package delivery

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/platform"
)

// LockNamespace is the first int of the two-int advisory lock of a dispatcher. LockKey is the second.
// One dispatcher per channel across instances (D-08).
const LockNamespace int32 = 0x5343

// LockKey returns the second int of the advisory lock of a channel. 0 means an unknown channel.
func LockKey(ch Channel) int32 {
	switch ch {
	case SMS:
		return 1
	case Email:
		return 2
	}
	return 0
}

// LockQuerier is a connection or a transaction.
type LockQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TryLock takes the dispatcher lock of a channel on the session of q. Use a dedicated connection.
func TryLock(ctx context.Context, q LockQuerier, ch Channel) (bool, error) {
	key := LockKey(ch)
	if key == 0 {
		return false, fmt.Errorf("delivery: unknown channel %q", ch)
	}
	return platform.TryAdvisoryLock(ctx, q, LockNamespace, key)
}
