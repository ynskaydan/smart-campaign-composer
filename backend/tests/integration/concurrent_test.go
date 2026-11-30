package integration

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

// Concurrent approve and edit of one campaign (D-06). Earlier tests run the calls one after the other
// in one transaction. These tests use committed data and one pool connection per goroutine.
// One call wins. Every other call gets a conflict, which the API maps to 409.
// The tests make no assertion on time. A hang ends with the go test timeout.

const concurrentUsers = 20

// concurrentEnv commits Konya users with both consents and returns a service on the pool.
func concurrentEnv(t *testing.T) (*pgxpool.Pool, *campaign.Service) {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, truncateAll); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), truncateAll)
		pool.Close()
	})
	if _, err := pool.Exec(ctx, `INSERT INTO users (first_name, last_name, email, phone, city)
		SELECT 'U' || g, 'T', 'u' || g || '@example.com', '0532' || lpad(g::text, 7, '0'), 'konya'
		FROM generate_series(1, $1) g`, concurrentUsers); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, channel, status)
		SELECT id, c, 'opted_in' FROM users, unnest(ARRAY['sms', 'email']) c`); err != nil {
		t.Fatal(err)
	}
	return pool, &campaign.Service{DB: pool, Tx: pool, LLM: &scripted{}, Now: func() time.Time { return now }}
}

// concurrentDraft makes a draft with valid human content. The expected counts come from the same pool.
func concurrentDraft(t *testing.T, pool *pgxpool.Pool, s *campaign.Service) (campaign.View, delivery.Counts) {
	t.Helper()
	v := editGood(t, s, create(t, s))
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	exp := counts(t, tx, konyaRule())
	if exp.SMS != concurrentUsers || exp.Email != concurrentUsers {
		t.Fatalf("expected counts = %+v, want %d on both channels", exp, concurrentUsers)
	}
	return v, exp
}

func poolCount(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// race starts all calls at the same moment and returns their errors, in call order.
func race(calls []func() error) []error {
	errs := make([]error, len(calls))
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(len(calls))
	done.Add(len(calls))
	for i, call := range calls {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			errs[i] = call()
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
	return errs
}

// isConflict is true for the errors that the API maps to 409: version_conflict and not_editable.
func isConflict(err error) bool {
	return errors.Is(err, campaign.ErrConflict) || errors.Is(err, campaign.ErrNotEditable)
}

func TestConcurrentApprove(t *testing.T) {
	pool, s := concurrentEnv(t)
	v, exp := concurrentDraft(t, pool, s)

	const n = 8
	calls := make([]func() error, n)
	for i := range calls {
		calls[i] = func() error {
			_, err := s.Approve(context.Background(), v.ID, v.Version, exp, "")
			return err
		}
	}
	wins := 0
	for _, err := range race(calls) {
		switch {
		case err == nil:
			wins++
		case !errors.Is(err, campaign.ErrConflict):
			t.Fatalf("loser err = %v, want ErrConflict", err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d approvals won, want 1", wins)
	}
	assertApproved(t, pool, v, exp)
}

// One approver set and one editor set use the same version. The row lock decides the winner.
// The test does not assert who wins. It asserts one winner and a state that matches the winner.
func TestConcurrentApproveAndEdit(t *testing.T) {
	const rounds, each = 10, 4
	pool, s := concurrentEnv(t)
	approveWins, editWins := 0, 0

	for round := 0; round < rounds; round++ {
		v, exp := concurrentDraft(t, pool, s)
		g := goodContent()
		edited := oneSetEdit(g.SMSText+"!", g.EmailSubject, g.EmailBody, 30)

		var calls []func() error
		isApprove := make([]bool, 0, 2*each)
		for i := 0; i < each; i++ {
			calls = append(calls,
				func() error { _, err := s.Approve(context.Background(), v.ID, v.Version, exp, ""); return err },
				func() error { _, err := s.EditContent(context.Background(), v.ID, v.Version, edited); return err })
			isApprove = append(isApprove, true, false)
		}
		winner := -1
		for i, err := range race(calls) {
			switch {
			case err == nil && winner >= 0:
				t.Fatalf("round %d: two winners (calls %d and %d)", round, winner, i)
			case err == nil:
				winner = i
			case !isConflict(err):
				t.Fatalf("round %d: call %d err = %v, want a conflict (409)", round, i, err)
			}
		}
		if winner < 0 {
			t.Fatalf("round %d: no winner", round)
		}

		if isApprove[winner] {
			approveWins++
			assertApproved(t, pool, v, exp)
			if got := poolString(t, pool, `SELECT sms_text FROM campaign_contents WHERE campaign_id = $1 AND variant = 'a' AND lang = 'tr'`, v.ID); got != g.SMSText {
				t.Fatalf("round %d: approve won, sms_text = %q, want the approved text", round, got)
			}
			continue
		}
		editWins++
		if got := poolString(t, pool, `SELECT status FROM campaigns WHERE id = $1`, v.ID); got != campaign.StatusDraft {
			t.Fatalf("round %d: edit won, status = %q", round, got)
		}
		if got := poolString(t, pool, `SELECT sms_text FROM campaign_contents WHERE campaign_id = $1 AND variant = 'a' AND lang = 'tr'`, v.ID); got != edited.Sets[0].SMSText {
			t.Fatalf("round %d: edit won, sms_text = %q", round, got)
		}
		if got := poolVersion(t, pool, v.ID); got != v.Version+1 {
			t.Fatalf("round %d: version = %d, want %d", round, got, v.Version+1)
		}
		if n := poolCount(t, pool, `SELECT count(*) FROM approvals WHERE campaign_id = $1`, v.ID); n != 0 {
			t.Fatalf("round %d: edit won, %d approval rows", round, n)
		}
		if n := poolCount(t, pool, `SELECT count(*) FROM deliveries WHERE campaign_id = $1`, v.ID); n != 0 {
			t.Fatalf("round %d: edit won, %d delivery rows", round, n)
		}
	}
	t.Logf("approve won %d rounds, edit won %d rounds", approveWins, editWins)
}

func poolVersion(t *testing.T, pool *pgxpool.Pool, id int64) int32 {
	t.Helper()
	var n int32
	if err := pool.QueryRow(context.Background(), `SELECT version FROM campaigns WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func poolString(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// assertApproved checks the state after one approval: status, version, one approval row, all delivery rows.
func assertApproved(t *testing.T, pool *pgxpool.Pool, v campaign.View, exp delivery.Counts) {
	t.Helper()
	if got := poolString(t, pool, `SELECT status FROM campaigns WHERE id = $1`, v.ID); got != campaign.StatusApproved {
		t.Fatalf("status = %q, want approved", got)
	}
	if got := poolVersion(t, pool, v.ID); got != v.Version+1 {
		t.Fatalf("version = %d, want %d", got, v.Version+1)
	}
	if n := poolCount(t, pool, `SELECT count(*) FROM approvals WHERE campaign_id = $1`, v.ID); n != 1 {
		t.Fatalf("approvals = %d, want 1", n)
	}
	for ch, want := range map[string]int{"sms": exp.SMS, "email": exp.Email} {
		if n := poolCount(t, pool, `SELECT count(*) FROM deliveries WHERE campaign_id = $1 AND channel = $2`, v.ID, ch); n != want {
			t.Fatalf("%s rows = %d, want %d", ch, n, want)
		}
	}
}
