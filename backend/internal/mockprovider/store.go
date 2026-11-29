package mockprovider

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The mock has its own database, so its fixed queries are here and not in db/queries (D-07, D-11).
// Every query is a fixed text with $n placeholders.

type store struct{ db *pgxpool.Pool }

// begin records a valid request at its arrival time. It returns the row id and the attempt number
// of the key at the mock (1 for the first request of the key).
func (s store) begin(ctx context.Context, channel, key string, at time.Time) (id int64, n int, err error) {
	if err = s.db.QueryRow(ctx,
		`INSERT INTO requests (channel, idempotency_key, arrived_at) VALUES ($1, $2, $3) RETURNING id`,
		channel, key, at).Scan(&id); err != nil {
		return 0, 0, fmt.Errorf("insert request: %w", err)
	}
	if err = s.db.QueryRow(ctx,
		`SELECT count(*)::int FROM requests WHERE idempotency_key = $1 AND id <= $2`, key, id).Scan(&n); err != nil {
		return 0, 0, fmt.Errorf("count attempts: %w", err)
	}
	return id, n, nil
}

func (s store) finish(ctx context.Context, id int64, result string) error {
	if _, err := s.db.Exec(ctx, `UPDATE requests SET result = $2 WHERE id = $1`, id, result); err != nil {
		return fmt.Errorf("finish request: %w", err)
	}
	return nil
}

type stored struct {
	Channel, Recipient, Subject, Text, HTML string
}

// put stores the message for the key. A key that exists keeps its first message and its id (D-07).
// replayed is true when the key existed.
func (s store) put(ctx context.Context, key, messageID string, m stored) (id string, replayed bool, err error) {
	err = s.db.QueryRow(ctx,
		`INSERT INTO messages (idempotency_key, channel, recipient, subject, text, html, message_id)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 ON CONFLICT (idempotency_key) DO NOTHING
		 RETURNING message_id`,
		key, m.Channel, m.Recipient, m.Subject, m.Text, m.HTML, messageID).Scan(&id)
	if err == nil {
		return id, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, fmt.Errorf("insert message: %w", err)
	}
	if err = s.db.QueryRow(ctx, `SELECT message_id FROM messages WHERE idempotency_key = $1`, key).Scan(&id); err != nil {
		return "", false, fmt.Errorf("read stored message: %w", err)
	}
	return id, true, nil
}

// Stats is the answer of GET /v1/stats. It proves that no key got two messages:
// UniqueKeys counts the stored messages (one per key, by primary key). Replays counts requests answered from the store.
type Stats struct {
	Received   int                       `json:"received"`
	UniqueKeys int                       `json:"unique_keys"`
	Replays    int                       `json:"replays"`
	ByResult   map[string]int            `json:"by_result"`
	ByChannel  map[string]map[string]int `json:"by_channel"`
}

func (s store) stats(ctx context.Context) (Stats, error) {
	out := Stats{ByResult: map[string]int{}, ByChannel: map[string]map[string]int{"sms": {}, "email": {}}}
	rows, err := s.db.Query(ctx, `SELECT channel, result, count(*)::int FROM requests GROUP BY channel, result`)
	if err != nil {
		return out, fmt.Errorf("count requests: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ch, res string
		var c int
		if err := rows.Scan(&ch, &res, &c); err != nil {
			return out, fmt.Errorf("scan requests: %w", err)
		}
		out.Received += c
		out.ByResult[res] += c
		out.ByChannel[ch][res] += c
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("count requests: %w", err)
	}
	out.Replays = out.ByResult["replayed"]
	if err := s.db.QueryRow(ctx, `SELECT count(*)::int FROM messages`).Scan(&out.UniqueKeys); err != nil {
		return out, fmt.Errorf("count messages: %w", err)
	}
	return out, nil
}

// Purge deletes messages and requests older than maxAge (D-07: 24 hours).
func Purge(ctx context.Context, db *pgxpool.Pool, maxAge time.Duration) error {
	secs := maxAge.Seconds()
	if _, err := db.Exec(ctx, `DELETE FROM messages WHERE created_at < now() - make_interval(secs => $1)`, secs); err != nil {
		return fmt.Errorf("mockprovider: purge messages: %w", err)
	}
	if _, err := db.Exec(ctx, `DELETE FROM requests WHERE arrived_at < now() - make_interval(secs => $1)`, secs); err != nil {
		return fmt.Errorf("mockprovider: purge requests: %w", err)
	}
	return nil
}
