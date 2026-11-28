package delivery

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/store"
)

// loop is a claimLoop with fakes. Calls records the order of the calls.
type loop struct {
	calls  []string
	sleeps []time.Duration
	out    []int64
	claims []claimResult
	cancel context.CancelFunc
	p      loopParams
}

type claimResult struct {
	row store.Delivery
	err error
}

func newLoop(claims ...claimResult) *loop {
	l := &loop{claims: claims}
	l.p = loopParams{
		Wait: func(context.Context) error { l.calls = append(l.calls, "wait"); return nil },
		Claim: func(context.Context) (store.Delivery, error) {
			l.calls = append(l.calls, "claim")
			if len(l.claims) == 0 {
				l.cancel() // the script is over: stop the loop
				return store.Delivery{}, pgx.ErrNoRows
			}
			c := l.claims[0]
			l.claims = l.claims[1:]
			return c.row, c.err
		},
		Out: func(_ context.Context, r store.Delivery) error { l.out = append(l.out, r.ID); return nil },
		Sleep: func(ctx context.Context, d time.Duration) error {
			l.sleeps = append(l.sleeps, d)
			return ctx.Err()
		},
	}
	return l
}

func (l *loop) run(t *testing.T) error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	defer cancel()
	return claimLoop(ctx, l.p)
}

func row(id int64) claimResult { return claimResult{row: store.Delivery{ID: id}} }

// An idle queue must not run a claim query per token. After 0 rows the loop waits 500 ms (owner decision).
func TestClaimLoopIdleWaits(t *testing.T) {
	idle := claimResult{err: pgx.ErrNoRows}
	l := newLoop(idle, idle, idle)
	if err := l.run(t); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if IdleWait != 500*time.Millisecond {
		t.Fatalf("IdleWait = %v", IdleWait)
	}
	want := []time.Duration{IdleWait, IdleWait, IdleWait, IdleWait}
	if !reflect.DeepEqual(l.sleeps, want) {
		t.Fatalf("sleeps = %v, want %v", l.sleeps, want)
	}
	if len(l.out) != 0 {
		t.Fatalf("rows out = %v", l.out)
	}
}

// A found row means no idle wait. The token comes before the claim.
func TestClaimLoopClaimsInOrderWithoutSleeping(t *testing.T) {
	l := newLoop(row(1), row(2), row(3))
	_ = l.run(t)
	if !reflect.DeepEqual(l.out, []int64{1, 2, 3}) {
		t.Fatalf("rows out = %v", l.out)
	}
	if want := []string{"wait", "claim", "wait", "claim", "wait", "claim", "wait", "claim"}; !reflect.DeepEqual(l.calls, want) {
		t.Fatalf("calls = %v", l.calls)
	}
	// The only sleep is the idle wait after the script ended.
	if len(l.sleeps) != 1 {
		t.Fatalf("sleeps = %v", l.sleeps)
	}
}

// A claim error that is not "no rows" means the lock connection is broken. The loop stops (lock loss, option C).
func TestClaimLoopStopsOnConnectionError(t *testing.T) {
	boom := errors.New("conn closed")
	l := newLoop(row(1), claimResult{err: boom}, row(3))
	err := l.run(t)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the claim error", err)
	}
	if !reflect.DeepEqual(l.out, []int64{1}) {
		t.Fatalf("rows out = %v: nothing may be claimed after the error", l.out)
	}
	if len(l.claims) != 1 {
		t.Fatal("the loop claimed again after an error")
	}
}

func TestClaimLoopStopsWhenWaitFails(t *testing.T) {
	l := newLoop(row(1))
	l.p.Wait = func(context.Context) error { return context.Canceled }
	if err := l.run(t); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(l.out) != 0 || len(l.claims) != 1 {
		t.Fatal("a claim ran without a token")
	}
}

func TestClaimLoopStopsWhenOutFails(t *testing.T) {
	boom := errors.New("closed")
	l := newLoop(row(1), row(2))
	l.p.Out = func(context.Context, store.Delivery) error { return boom }
	if err := l.run(t); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if len(l.claims) != 1 {
		t.Fatal("the loop went on after Out failed")
	}
}
