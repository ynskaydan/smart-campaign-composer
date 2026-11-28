package platform

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/jackc/pgx/v5"
)

// advisoryQuerier is a connection or a transaction.
type advisoryQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TryAdvisoryLock takes the session-level advisory lock (ns, key) without waiting.
// The lock belongs to the database session of q. PostgreSQL frees it when that session ends.
// Hold it on a dedicated connection, not on a pool connection (D-08).
func TryAdvisoryLock(ctx context.Context, q advisoryQuerier, ns, key int32) (bool, error) {
	var ok bool
	if err := q.QueryRow(ctx, `SELECT pg_try_advisory_lock($1, $2)`, ns, key).Scan(&ok); err != nil {
		return false, fmt.Errorf("platform: advisory lock: %w", err)
	}
	return ok, nil
}

// ConnectLock opens a dedicated connection for an advisory lock. It is not a pool connection, so there is no
// silent reconnect: when the connection drops, the lock is gone and the next query fails (D-08, option C).
// TCP keepalive finds a dead peer early.
func ConnectLock(ctx context.Context, url string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("platform: parse database url: %w", err)
	}
	cfg.DialFunc = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 5 * time.Second}).DialContext
	cfg.RuntimeParams["application_name"] = "dispatcher"
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("platform: connect: %w", err)
	}
	return conn, nil
}
