package integration

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

// Every status change of a claimed row is fenced by lease_version. 0 rows changed means the lease is lost (D-02).

type rowState struct {
	Status       string
	LeaseVersion int64
	Attempts     int
	LastError    *string
	MessageID    *string
	HasLease     bool
	Deadline     *time.Time
	NextAttempt  time.Time
	Sent         bool
}

// queryer is a transaction or the pool.
type queryer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func stateOf(t *testing.T, q queryer, id int64) rowState {
	t.Helper()
	var s rowState
	err := q.QueryRow(context.Background(),
		`SELECT status, lease_version, attempts, last_error, provider_message_id, lease_until IS NOT NULL, deadline_at, next_attempt_at, sent_at IS NOT NULL
		 FROM deliveries WHERE id = $1`, id).Scan(&s.Status, &s.LeaseVersion, &s.Attempts, &s.LastError, &s.MessageID, &s.HasLease, &s.Deadline, &s.NextAttempt, &s.Sent)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// claimOne locks sms, makes one approved row and claims it. The row has lease_version 1.
func claimOne(t *testing.T, tx pgx.Tx) (delivery.Lease, int64) {
	t.Helper()
	cid := approvedRows(t, tx, 1)
	lock(t, tx, delivery.SMS)
	r, err := delivery.Claim(context.Background(), tx, delivery.SMS)
	if err != nil {
		t.Fatal(err)
	}
	if r.LeaseVersion != 1 {
		t.Fatalf("lease_version = %d", r.LeaseVersion)
	}
	return delivery.Lease{ID: r.ID, Version: r.LeaseVersion}, cid
}

// A stale owner changes nothing: no status, no counter, no error text.
func TestFencedUpdatesWithStaleLeaseChangeNothing(t *testing.T) {
	ctx := context.Background()
	ops := map[string]func(tx pgx.Tx, l delivery.Lease) (bool, error){
		"MarkSent": func(tx pgx.Tx, l delivery.Lease) (bool, error) { return delivery.MarkSent(ctx, tx, l, "m-stale") },
		"MarkRetry": func(tx pgx.Tx, l delivery.Lease) (bool, error) {
			return delivery.MarkRetry(ctx, tx, l, now.Add(time.Hour), true, "stale")
		},
		"MarkFailed":   func(tx pgx.Tx, l delivery.Lease) (bool, error) { return delivery.MarkFailed(ctx, tx, l, "stale") },
		"MarkSkipped":  func(tx pgx.Tx, l delivery.Lease) (bool, error) { return delivery.MarkSkipped(ctx, tx, l, "stale") },
		"ReleaseLease": func(tx pgx.Tx, l delivery.Lease) (bool, error) { return delivery.ReleaseLease(ctx, tx, l) },
		"Requeue": func(tx pgx.Tx, l delivery.Lease) (bool, error) {
			return delivery.Requeue(ctx, tx, l, now.Add(time.Hour))
		},
	}
	for name, op := range ops {
		for _, stale := range []int64{0, 2, 99} {
			t.Run(name, func(t *testing.T) {
				tx := beginTx(t)
				l, _ := claimOne(t, tx)
				before := stateOf(t, tx, l.ID)
				changed, err := op(tx, delivery.Lease{ID: l.ID, Version: stale})
				if err != nil || changed {
					t.Fatalf("stale lease %d: changed = %v, err = %v", stale, changed, err)
				}
				if after := stateOf(t, tx, l.ID); !reflect.DeepEqual(after, before) {
					t.Fatalf("a stale owner changed the row:\nbefore %+v\nafter  %+v", before, after)
				}
			})
		}
	}
}

func TestMarkSent(t *testing.T) {
	tx := beginTx(t)
	l, _ := claimOne(t, tx)
	changed, err := delivery.MarkSent(context.Background(), tx, l, "m-1")
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	s := stateOf(t, tx, l.ID)
	if s.Status != "sent" || s.MessageID == nil || *s.MessageID != "m-1" || !s.Sent || s.Attempts != 1 || s.HasLease || s.LeaseVersion != 1 {
		t.Fatalf("state = %+v", s)
	}
}

func TestMarkRetryStartsBudgetOnce(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	l, _ := claimOne(t, tx)

	next := time.Now().Add(-time.Second) // due at once, so the test can claim it again
	changed, err := delivery.MarkRetry(ctx, tx, l, next, true, "http 500")
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	s := stateOf(t, tx, l.ID)
	if s.Status != "retry_scheduled" || s.Attempts != 1 || s.HasLease || s.LastError == nil || *s.LastError != "http 500" {
		t.Fatalf("state = %+v", s)
	}
	if s.Deadline == nil {
		t.Fatal("the first 5xx must start the budget")
	}
	var secs float64
	if err := tx.QueryRow(ctx, `SELECT extract(epoch FROM deadline_at - now()) FROM deliveries WHERE id = $1`, l.ID).Scan(&secs); err != nil {
		t.Fatal(err)
	}
	if secs < 14*60+55 || secs > 15*60+5 {
		t.Fatalf("deadline is %.0f s ahead, want 900 (D-08)", secs)
	}

	// Second failure: COALESCE keeps the deadline (set once).
	second, err := delivery.Claim(ctx, tx, delivery.SMS)
	if err != nil || second.LeaseVersion != 2 {
		t.Fatalf("reclaim = %+v, %v", second, err)
	}
	// Inside one transaction now() does not move. Set the stored deadline to a marker value instead.
	marker := time.Now().Add(7 * time.Minute).Truncate(time.Second)
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET deadline_at = $2 WHERE id = $1`, l.ID, marker); err != nil {
		t.Fatal(err)
	}
	if ok, err := delivery.MarkRetry(ctx, tx, delivery.Lease{ID: second.ID, Version: second.LeaseVersion}, next, true, "http 503"); err != nil || !ok {
		t.Fatalf("second retry: %v, %v", ok, err)
	}
	s = stateOf(t, tx, l.ID)
	if s.Deadline == nil || !s.Deadline.Equal(marker) || s.Attempts != 2 {
		t.Fatalf("deadline moved: %v, attempts %d (want %v, 2)", s.Deadline, s.Attempts, marker)
	}
}

// A 429 does not start the budget (D-08).
func TestMarkRetryRateLimitedLeavesDeadlineNull(t *testing.T) {
	tx := beginTx(t)
	l, _ := claimOne(t, tx)
	if ok, err := delivery.MarkRetry(context.Background(), tx, l, time.Now().Add(2*time.Second), false, "http 429"); err != nil || !ok {
		t.Fatalf("%v, %v", ok, err)
	}
	if s := stateOf(t, tx, l.ID); s.Deadline != nil || s.Status != "retry_scheduled" || s.Attempts != 1 {
		t.Fatalf("state = %+v", s)
	}
}

// A cancel can arrive while a row is in flight. A retry must not bring the row back to the queue (D-06).
func TestMarkRetryAfterCancelEndsCancelled(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	l, cid := claimOne(t, tx)
	if _, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'cancelled' WHERE id = $1`, cid); err != nil {
		t.Fatal(err)
	}
	if ok, err := delivery.MarkRetry(ctx, tx, l, time.Now(), true, "http 500"); err != nil || !ok {
		t.Fatalf("%v, %v", ok, err)
	}
	if s := stateOf(t, tx, l.ID); s.Status != "cancelled" {
		t.Fatalf("status = %s, want cancelled", s.Status)
	}
}

func TestMarkFailedAndSkipped(t *testing.T) {
	ctx := context.Background()
	t.Run("failed", func(t *testing.T) {
		tx := beginTx(t)
		l, _ := claimOne(t, tx)
		if ok, err := delivery.MarkFailed(ctx, tx, l, "http 400"); err != nil || !ok {
			t.Fatalf("%v, %v", ok, err)
		}
		s := stateOf(t, tx, l.ID)
		if s.Status != "failed" || s.Attempts != 1 || s.HasLease || s.LastError == nil || *s.LastError != "http 400" {
			t.Fatalf("state = %+v", s)
		}
	})
	t.Run("skipped", func(t *testing.T) {
		tx := beginTx(t)
		l, _ := claimOne(t, tx)
		if ok, err := delivery.MarkSkipped(ctx, tx, l, "consent"); err != nil || !ok {
			t.Fatalf("%v, %v", ok, err)
		}
		s := stateOf(t, tx, l.ID)
		// No request went out, so no attempt.
		if s.Status != "skipped" || s.Attempts != 0 || s.HasLease || s.LastError == nil || *s.LastError != "consent" {
			t.Fatalf("state = %+v", s)
		}
	})
}

// The reaper changes the owner, so it bumps lease_version. The old owner is fenced out (D-02).
func TestReaperReleasesExpiredLeases(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	cid := approvedRows(t, tx, 3)
	lock(t, tx, delivery.SMS)
	var claimed []delivery.Lease
	for i := 0; i < 3; i++ {
		r, err := delivery.Claim(ctx, tx, delivery.SMS)
		if err != nil {
			t.Fatal(err)
		}
		claimed = append(claimed, delivery.Lease{ID: r.ID, Version: r.LeaseVersion})
	}
	expired, live, cancelled := claimed[0], claimed[1], claimed[2]
	marker := time.Now().Add(9 * time.Minute).Truncate(time.Second)
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET lease_until = now() - interval '1 second', deadline_at = $2 WHERE id = $1`, expired.ID, marker); err != nil {
		t.Fatal(err)
	}
	// A reaped row of a cancelled campaign must not go back to the queue.
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET lease_until = now() - interval '1 second' WHERE id = $1`, cancelled.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'cancelled' WHERE id = $1`, cid); err != nil {
		t.Fatal(err)
	}
	// The cancel above hit every row of cid. Move the first expired row to a second, approved campaign.
	other := newCampaignRowStatus(t, tx, "approved")
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET campaign_id = $2 WHERE id = $1`, expired.ID, other); err != nil {
		t.Fatal(err)
	}

	r, err := delivery.ReapExpired(ctx, tx, 5)
	if err != nil || r.Released != 2 || len(r.Failed) != 0 {
		t.Fatalf("reaped %+v, err %v, want 2 released, none failed", r, err)
	}
	e := stateOf(t, tx, expired.ID)
	if e.Status != "retry_scheduled" || e.LeaseVersion != 2 || e.HasLease || e.Deadline == nil || !e.Deadline.Equal(marker) || e.Attempts != 0 {
		t.Fatalf("reaped row = %+v (deadline_at and attempts must not change)", e)
	}
	if l := stateOf(t, tx, live.ID); l.Status != "in_flight" || l.LeaseVersion != 1 {
		t.Fatalf("a live lease was reaped: %+v", l)
	}
	if c := stateOf(t, tx, cancelled.ID); c.Status != "cancelled" || c.LeaseVersion != 2 {
		t.Fatalf("reaped row of a cancelled campaign = %+v", c)
	}

	// The old owner is fenced out. It changes nothing.
	for name, ok := range map[string]func() (bool, error){
		"MarkSent":  func() (bool, error) { return delivery.MarkSent(ctx, tx, expired, "late") },
		"MarkRetry": func() (bool, error) { return delivery.MarkRetry(ctx, tx, expired, time.Now(), true, "late") },
	} {
		if changed, err := ok(); err != nil || changed {
			t.Fatalf("%s by the old owner: changed = %v, err = %v", name, changed, err)
		}
	}
	if e2 := stateOf(t, tx, expired.ID); !reflect.DeepEqual(e2, e) {
		t.Fatalf("the old owner changed the row: %+v -> %+v", e, e2)
	}
}

// Shutdown release: the version bumps, so the late result of this process cannot match (D-02, D-09).
func TestReleaseLease(t *testing.T) {
	ctx := context.Background()
	t.Run("released owner is fenced out", func(t *testing.T) {
		tx := beginTx(t)
		l, _ := claimOne(t, tx)
		if ok, err := delivery.ReleaseLease(ctx, tx, l); err != nil || !ok {
			t.Fatalf("%v, %v", ok, err)
		}
		s := stateOf(t, tx, l.ID)
		if s.Status != "retry_scheduled" || s.LeaseVersion != 2 || s.HasLease || s.Attempts != 0 || s.NextAttempt.After(time.Now().Add(time.Second)) {
			t.Fatalf("state = %+v", s)
		}
		if ok, err := delivery.MarkSent(ctx, tx, l, "late"); err != nil || ok {
			t.Fatalf("the released owner marked the row: %v, %v", ok, err)
		}
	})
	// A row that is already finished is not released. Release must not undo a sent row.
	t.Run("finished row stays finished", func(t *testing.T) {
		tx := beginTx(t)
		l, _ := claimOne(t, tx)
		if ok, err := delivery.MarkSent(ctx, tx, l, "m"); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if ok, err := delivery.ReleaseLease(ctx, tx, l); err != nil || ok {
			t.Fatalf("release of a sent row: %v, %v", ok, err)
		}
		if s := stateOf(t, tx, l.ID); s.Status != "sent" || s.LeaseVersion != 1 {
			t.Fatalf("state = %+v", s)
		}
	})
}

// Consent is checked again at send time with the group rule of D-07.
func TestConsentOK(t *testing.T) {
	ctx := context.Background()
	str := func(s string) *string { return &s }
	tx := beginTx(t)
	a := newUser(t, tx, "A", "konya")
	b := newUser(t, tx, "B", "konya") // same phone and email as a
	setContact(t, tx, a, str("a@example.com"), str("0532 111 11 11"))
	setContact(t, tx, b, str("A@Example.com"), str("+90 532 111 11 11"))
	const phone, email = "+905321111111", "a@example.com"

	check := func(ch delivery.Channel, uid int64, recipient string, want bool, why string) {
		t.Helper()
		got, err := delivery.ConsentOK(ctx, tx, ch, uid, recipient)
		if err != nil || got != want {
			t.Fatalf("%s: ConsentOK(%s, user %d) = %v, %v, want %v", why, ch, uid, got, err, want)
		}
	}
	check(delivery.SMS, a, phone, true, "opted in")
	check(delivery.Email, a, email, true, "opted in")

	setConsent(t, tx, b, "sms", "opted_out")
	check(delivery.SMS, a, phone, false, "one opt-out in the group blocks the send (D-07)")
	check(delivery.Email, a, email, true, "the opt-out is on sms only")
	setConsent(t, tx, b, "sms", "opted_in")
	check(delivery.SMS, a, phone, true, "opted in again")

	setConsent(t, tx, a, "sms", "opted_out")
	check(delivery.SMS, a, phone, false, "the kept user opted out")
	setConsent(t, tx, a, "sms", "")
	check(delivery.SMS, a, phone, false, "no consent record is no consent")
}

// Requeue: the channel is paused, so the row goes back without a request (D-08). It is an ownership change,
// so lease_version increments (D-02). No attempt, no error text.
func TestRequeue(t *testing.T) {
	ctx := context.Background()
	t.Run("requeued", func(t *testing.T) {
		tx := beginTx(t)
		l, _ := claimOne(t, tx)
		until := time.Now().Add(42 * time.Second).Truncate(time.Millisecond)
		if ok, err := delivery.Requeue(ctx, tx, l, until); err != nil || !ok {
			t.Fatalf("%v, %v", ok, err)
		}
		s := stateOf(t, tx, l.ID)
		if s.Status != "retry_scheduled" || s.LeaseVersion != 2 || s.HasLease || s.Attempts != 0 || s.LastError != nil || s.Deadline != nil {
			t.Fatalf("state = %+v", s)
		}
		if !s.NextAttempt.Equal(until) {
			t.Fatalf("next_attempt_at = %v, want %v", s.NextAttempt, until)
		}
		if ok, err := delivery.MarkSent(ctx, tx, l, "late"); err != nil || ok {
			t.Fatalf("the old owner changed the row: %v, %v", ok, err)
		}
	})
	t.Run("cancelled campaign", func(t *testing.T) {
		tx := beginTx(t)
		l, cid := claimOne(t, tx)
		if _, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'cancelled' WHERE id = $1`, cid); err != nil {
			t.Fatal(err)
		}
		if ok, err := delivery.Requeue(ctx, tx, l, time.Now().Add(time.Minute)); err != nil || !ok {
			t.Fatalf("%v, %v", ok, err)
		}
		if s := stateOf(t, tx, l.ID); s.Status != "cancelled" {
			t.Fatalf("status = %s, want cancelled", s.Status)
		}
	})
	t.Run("finished row stays finished", func(t *testing.T) {
		tx := beginTx(t)
		l, _ := claimOne(t, tx)
		if ok, err := delivery.MarkSent(ctx, tx, l, "m"); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if ok, err := delivery.Requeue(ctx, tx, l, time.Now().Add(time.Minute)); err != nil || ok {
			t.Fatalf("requeue of a sent row: %v, %v", ok, err)
		}
		if s := stateOf(t, tx, l.ID); s.Status != "sent" {
			t.Fatalf("status = %s", s.Status)
		}
	})
}

// expireLease makes the lease of a claimed row end.
func expireLease(t *testing.T, tx pgx.Tx, id int64) {
	t.Helper()
	if _, err := tx.Exec(context.Background(), `UPDATE deliveries SET lease_until = now() - interval '1 second' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
}

func reapCountOf(t *testing.T, tx pgx.Tx, id int64) int {
	t.Helper()
	var n int
	if err := tx.QueryRow(context.Background(), `SELECT reap_count FROM deliveries WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Below the limit the row goes back to the queue. reap_count grows. attempts and deadline_at stay (D-02).
func TestReapBelowLimitRetries(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	l, _ := claimOne(t, tx)
	expireLease(t, tx, l.ID)
	r, err := delivery.ReapExpired(ctx, tx, 3)
	if err != nil || r.Released != 1 || len(r.Failed) != 0 {
		t.Fatalf("reaped %+v, err %v", r, err)
	}
	s := stateOf(t, tx, l.ID)
	if s.Status != "retry_scheduled" || s.LeaseVersion != 2 || s.HasLease || s.LastError != nil || s.Attempts != 0 || s.Deadline != nil {
		t.Fatalf("state = %+v", s)
	}
	if n := reapCountOf(t, tx, l.ID); n != 1 {
		t.Fatalf("reap_count = %d, want 1", n)
	}
}

// The reap that reaches the limit fails the row. The reaper reports it per channel for the counter.
func TestReapAtLimitFailsRow(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	l, _ := claimOne(t, tx)
	const limit = 2
	// First reap: 1 < 2, retry. Claim again. Second reap: 2 >= 2, failed.
	expireLease(t, tx, l.ID)
	if r, err := delivery.ReapExpired(ctx, tx, limit); err != nil || r.Released != 1 || len(r.Failed) != 0 {
		t.Fatalf("first reap %+v, err %v", r, err)
	}
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET next_attempt_at = now() - interval '1 second' WHERE id = $1`, l.ID); err != nil {
		t.Fatal(err)
	}
	c, err := delivery.Claim(ctx, tx, delivery.SMS)
	if err != nil || c.ID != l.ID || c.LeaseVersion != 3 {
		t.Fatalf("claim = %+v, err %v", c, err)
	}
	expireLease(t, tx, l.ID)
	r, err := delivery.ReapExpired(ctx, tx, limit)
	if err != nil || r.Released != 1 || r.Failed["sms"] != 1 || len(r.Failed) != 1 {
		t.Fatalf("second reap %+v, err %v", r, err)
	}
	s := stateOf(t, tx, l.ID)
	if s.Status != "failed" || s.LeaseVersion != 4 || s.HasLease || s.LastError == nil || *s.LastError != "reap_limit" || s.Attempts != 0 || s.Deadline != nil {
		t.Fatalf("state = %+v", s)
	}
	if n := reapCountOf(t, tx, l.ID); n != 2 {
		t.Fatalf("reap_count = %d, want 2", n)
	}
	// A failed row is not claimed again and not reaped again.
	if _, err := delivery.Claim(ctx, tx, delivery.SMS); err != pgx.ErrNoRows {
		t.Fatalf("claim of a failed row: err = %v, want no rows", err)
	}
	if r, err := delivery.ReapExpired(ctx, tx, limit); err != nil || r.Released != 0 {
		t.Fatalf("third reap %+v, err %v", r, err)
	}
}

// A cancelled campaign wins over the limit: the row is cancelled, not failed, and not counted as failed.
func TestReapAtLimitCancelledCampaign(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	l, cid := claimOne(t, tx)
	if _, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'cancelled' WHERE id = $1`, cid); err != nil {
		t.Fatal(err)
	}
	expireLease(t, tx, l.ID)
	r, err := delivery.ReapExpired(ctx, tx, 1) // limit 1: the first reap reaches it
	if err != nil || r.Released != 1 || len(r.Failed) != 0 {
		t.Fatalf("reaped %+v, err %v", r, err)
	}
	s := stateOf(t, tx, l.ID)
	if s.Status != "cancelled" || s.LeaseVersion != 2 || s.LastError != nil {
		t.Fatalf("state = %+v", s)
	}
}

// After the limit the stale worker cannot write. No status, no counter, no error text (D-02).
func TestStaleWorkerAfterReapLimitChangesNothing(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	l, _ := claimOne(t, tx)
	expireLease(t, tx, l.ID)
	if r, err := delivery.ReapExpired(ctx, tx, 1); err != nil || r.Failed["sms"] != 1 {
		t.Fatalf("reaped %+v, err %v", r, err)
	}
	before := stateOf(t, tx, l.ID)
	ops := map[string]func() (bool, error){
		"MarkSent":    func() (bool, error) { return delivery.MarkSent(ctx, tx, l, "late") },
		"MarkRetry":   func() (bool, error) { return delivery.MarkRetry(ctx, tx, l, time.Now(), true, "late") },
		"MarkFailed":  func() (bool, error) { return delivery.MarkFailed(ctx, tx, l, "late") },
		"MarkSkipped": func() (bool, error) { return delivery.MarkSkipped(ctx, tx, l, "late") },
	}
	for name, op := range ops {
		if changed, err := op(); err != nil || changed {
			t.Fatalf("%s by the stale worker: changed = %v, err = %v", name, changed, err)
		}
	}
	if after := stateOf(t, tx, l.ID); !reflect.DeepEqual(before, after) {
		t.Fatalf("stale write changed the row:\nbefore %+v\nafter  %+v", before, after)
	}
	if n := reapCountOf(t, tx, l.ID); n != 1 {
		t.Fatalf("reap_count = %d, want 1", n)
	}
}

func TestReapRejectsBadLimit(t *testing.T) {
	tx := beginTx(t)
	if _, err := delivery.ReapExpired(context.Background(), tx, 0); err == nil {
		t.Fatal("limit 0 must be an error")
	}
}
