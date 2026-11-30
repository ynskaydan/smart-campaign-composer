package integration

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

// Claim runs on the connection that holds the advisory lock. The SQL checks the lock (D-02, D-08, option C).

// oidOf converts a lock number to the oid that pg_locks uses. The values are small positive constants.
func oidOf(v int32) uint32 { return uint32(v) } //nolint:gosec // small positive constants.

// testConn opens a plain connection (no transaction) to the test database.
func testConn(t *testing.T) *pgx.Conn {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is not set")
	}
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

// approvedRows makes n Konya users and an approved campaign with n rows per channel.
func approvedRows(t *testing.T, tx pgx.Tx, n int) int64 {
	t.Helper()
	for i := 0; i < n; i++ {
		newUser(t, tx, "U", "konya")
	}
	cid := newCampaignRowStatus(t, tx, "approved")
	if _, err := delivery.CreateRows(context.Background(), tx, cid, time.Time{}, false, fragRows(t, konyaRule())); err != nil {
		t.Fatal(err)
	}
	return cid
}

func newCampaignRowStatus(t *testing.T, tx pgx.Tx, status string) int64 {
	t.Helper()
	var id int64
	if err := tx.QueryRow(context.Background(),
		`INSERT INTO campaigns (brief, segment_rule, status) VALUES ('b', '{}', $1) RETURNING id`, status).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// lock takes the advisory lock of a channel. The server frees the lock of a closed connection a moment after
// the client closed it, so the helper retries for a short time.
func lock(t *testing.T, q delivery.LockQuerier, ch delivery.Channel) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ok, err := delivery.TryLock(context.Background(), q, ch)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("TryLock(%s): the lock is held by another session", ch)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestTryLockIsExclusiveAndMapsToPgLocks(t *testing.T) {
	ctx := context.Background()
	a, b := testConn(t), testConn(t)
	lock(t, a, delivery.SMS)

	// The guard in the claim SQL reads pg_locks. Check the two-int mapping (classid, objid, objsubid = 2).
	var n int
	if err := a.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory'
		AND classid = $1::oid AND objid = $2::oid AND objsubid = 2 AND pid = pg_backend_pid() AND granted`,
		oidOf(delivery.LockNamespace), oidOf(delivery.LockKey(delivery.SMS))).Scan(&n); err != nil || n != 1 {
		t.Fatalf("pg_locks rows = %d, %v", n, err)
	}

	if ok, err := delivery.TryLock(ctx, b, delivery.SMS); err != nil || ok {
		t.Fatalf("second connection got the lock: %v, %v", ok, err)
	}
	if ok, err := delivery.TryLock(ctx, b, delivery.Email); err != nil || !ok {
		t.Fatalf("the email lock is separate: %v, %v", ok, err)
	}
	// The database frees the lock when the connection ends. That is the failure that option C guards against.
	_ = a.Close(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for {
		ok, err := delivery.TryLock(ctx, b, delivery.SMS)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the lock was not released after the connection closed")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestClaimTakesOldestDueRow(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	cid := approvedRows(t, tx, 3) // 3 sms rows, 3 email rows
	lock(t, tx, delivery.SMS)

	// Oldest first. A future row is not due.
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET next_attempt_at = now() - interval '1 hour'
		WHERE campaign_id = $1 AND channel = 'sms' AND user_id = (SELECT max(user_id) FROM deliveries WHERE campaign_id = $1)`, cid); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET next_attempt_at = now() + interval '1 hour'
		WHERE campaign_id = $1 AND channel = 'sms' AND user_id = (SELECT min(user_id) FROM deliveries WHERE campaign_id = $1)`, cid); err != nil {
		t.Fatal(err)
	}

	first, err := delivery.Claim(ctx, tx, delivery.SMS)
	if err != nil {
		t.Fatal(err)
	}
	var oldest int64
	if err := tx.QueryRow(ctx, `SELECT id FROM deliveries WHERE campaign_id = $1 AND channel = 'sms' ORDER BY next_attempt_at LIMIT 1`, cid).Scan(&oldest); err != nil {
		t.Fatal(err)
	}
	if first.ID != oldest || first.Status != "in_flight" || first.LeaseVersion != 1 || first.Channel != "sms" {
		t.Fatalf("claimed = %+v, want id %d in_flight, lease_version 1", first, oldest)
	}
	var lease float64
	if err := tx.QueryRow(ctx, `SELECT extract(epoch FROM lease_until - now()) FROM deliveries WHERE id = $1`, first.ID).Scan(&lease); err != nil {
		t.Fatal(err)
	}
	if lease < 29 || lease > 31 {
		t.Fatalf("lease_until is %.1f s ahead, want 30 s (D-02)", lease)
	}

	second, err := delivery.Claim(ctx, tx, delivery.SMS)
	if err != nil || second.ID == first.ID || second.LeaseVersion != 1 {
		t.Fatalf("second claim = %+v, %v", second, err)
	}
	// The third SMS row is due in one hour. The queue is idle.
	if _, err := delivery.Claim(ctx, tx, delivery.SMS); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("third claim err = %v, want ErrNoRows", err)
	}
}

// The claim of a channel needs the lock of that channel. Without it, no row comes back.
func TestClaimNeedsTheLockOfItsChannel(t *testing.T) {
	tx := beginTx(t)
	approvedRows(t, tx, 2)
	if _, err := delivery.Claim(context.Background(), tx, delivery.SMS); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("claim without any lock: err = %v, want ErrNoRows", err)
	}
	lock(t, tx, delivery.SMS)
	if _, err := delivery.Claim(context.Background(), tx, delivery.Email); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("email claim with only the sms lock: err = %v, want ErrNoRows", err)
	}
	if r, err := delivery.Claim(context.Background(), tx, delivery.SMS); err != nil || r.Channel != "sms" {
		t.Fatalf("sms claim = %+v, %v", r, err)
	}
	var inFlight int
	if err := tx.QueryRow(context.Background(), `SELECT count(*) FROM deliveries WHERE status = 'in_flight' AND channel = 'email'`).Scan(&inFlight); err != nil || inFlight != 0 {
		t.Fatalf("email rows in flight = %d, %v", inFlight, err)
	}
}

// Only rows of an approved campaign are claimed. A cancelled or draft campaign is never sent (D-06).
func TestClaimOnlyApprovedCampaigns(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	newUser(t, tx, "U", "konya")
	lock(t, tx, delivery.SMS)
	for _, status := range []string{"draft", "needs_review", "cancelled"} {
		cid := newCampaignRowStatus(t, tx, status)
		if _, err := delivery.CreateRows(ctx, tx, cid, time.Time{}, false, fragRows(t, konyaRule())); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := delivery.Claim(ctx, tx, delivery.SMS); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("claimed a row of a campaign that is not approved: %+v, %v", r, err)
	}
}

// pending and retry_scheduled rows are claimed. Rows in other statuses are not.
func TestClaimStatuses(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	cid := approvedRows(t, tx, 6)
	lock(t, tx, delivery.SMS)
	statuses := []string{"pending", "retry_scheduled", "in_flight", "sent", "failed", "skipped"}
	if _, err := tx.Exec(ctx, `WITH r AS (SELECT id, row_number() OVER (ORDER BY id) AS n FROM deliveries WHERE campaign_id = $2 AND channel = 'sms')
		UPDATE deliveries d SET status = ($1::text[])[r.n] FROM r WHERE d.id = r.id`, statuses, cid); err != nil {
		t.Fatal(err)
	}
	got := 0
	for {
		_, err := delivery.Claim(ctx, tx, delivery.SMS)
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got++
	}
	if got != 2 {
		t.Fatalf("claimed %d rows, want 2 (pending, retry_scheduled)", got)
	}
}

// A dropped lock connection must stop the claims with an error. A stale leader cannot go on (option C).
func TestClaimFailsAfterLockConnectionDies(t *testing.T) {
	ctx := context.Background()
	conn, killer := testConn(t), testConn(t)
	lock(t, conn, delivery.SMS)
	if _, err := delivery.Claim(ctx, conn, delivery.SMS); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("idle claim err = %v, want ErrNoRows", err)
	}
	var pid int32
	if err := conn.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := killer.Exec(ctx, `SELECT pg_terminate_backend($1)`, pid); err != nil {
		t.Fatal(err)
	}
	_, err := delivery.Claim(ctx, conn, delivery.SMS)
	if err == nil || errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("claim on a terminated connection: err = %v, want a connection error", err)
	}
}

// Guard against a wrong wiring: the same SQL on a pool connection that does not hold the lock claims nothing,
// even when the lock is held by another session.
func TestClaimOnOtherSessionClaimsNothing(t *testing.T) {
	tx := beginTx(t)
	approvedRows(t, tx, 1)
	holder := testConn(t)
	lock(t, holder, delivery.SMS)
	var ok bool
	if err := tx.QueryRow(context.Background(), `SELECT pg_try_advisory_lock($1, $2)`, delivery.LockNamespace, delivery.LockKey(delivery.SMS)).Scan(&ok); err != nil || ok {
		t.Fatalf("test setup: the lock must be held by the other session: %v, %v", ok, err)
	}
	if _, err := delivery.Claim(context.Background(), tx, delivery.SMS); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("claim = %v, want ErrNoRows", err)
	}
}
