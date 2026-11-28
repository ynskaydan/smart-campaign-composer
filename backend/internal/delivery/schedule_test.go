package delivery

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func at(d time.Duration) *time.Time { t := t0.Add(d); return &t }

func fixedRand(v float64) func() float64 { return func() float64 { return v } }

// D-08: full jitter with floor 1 s and cap 60 s. The 15-minute budget starts at the first 5xx or timeout.
func TestNextAttemptBackoff(t *testing.T) {
	tests := []struct {
		name     string
		failures int
		rnd      float64
		want     time.Duration
	}{
		{"first failure, any jitter: floor", 1, 0.9, time.Second},
		{"second failure, high jitter", 2, 1, 2 * time.Second},
		{"third failure, no jitter: floor", 3, 0, time.Second},
		{"third failure, middle jitter", 3, 0.5, 2 * time.Second},
		{"third failure, max jitter", 3, 1, 4 * time.Second},
		{"cap at 60 s", 20, 1, time.Minute},
		{"no overflow with a huge count", 10_000, 1, time.Minute},
		{"cap, middle jitter", 20, 0.5, 30 * time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := NextAttempt(t0, nil, tc.failures, FailRetryable, 0, fixedRand(tc.rnd))
			if d.Failed || !d.StartBudget || !d.Next.Equal(t0.Add(tc.want)) {
				t.Fatalf("decision = %+v, want next in %v", d, tc.want)
			}
		})
	}
}

func TestNextAttemptBudget(t *testing.T) {
	tests := []struct {
		name       string
		now        time.Time
		deadline   *time.Time
		failures   int
		kind       FailKind
		retryAfter time.Duration
		rnd        float64
		wantFailed bool
		wantNext   time.Time
		wantBudget bool
		wantDL     *time.Time
	}{
		{
			name: "first 5xx starts the budget: deadline is now + 15 min", now: t0, failures: 1, kind: FailRetryable, rnd: 0,
			wantNext: t0.Add(time.Second), wantBudget: true, wantDL: at(15 * time.Minute),
		},
		{
			name: "a later failure keeps the deadline (set once)", now: t0.Add(5 * time.Minute), deadline: at(15 * time.Minute), failures: 4, kind: FailRetryable, rnd: 1,
			wantNext: t0.Add(5*time.Minute + 8*time.Second), wantBudget: true, wantDL: at(15 * time.Minute),
		},
		{
			name: "backoff ends after the deadline: one final attempt at the deadline", now: t0.Add(14*time.Minute + 50*time.Second), deadline: at(15 * time.Minute), failures: 20, kind: FailRetryable, rnd: 1,
			wantNext: t0.Add(15 * time.Minute), wantBudget: true, wantDL: at(15 * time.Minute),
		},
		{
			name: "the final attempt failed: now is at the deadline, the row fails", now: t0.Add(15 * time.Minute), deadline: at(15 * time.Minute), failures: 21, kind: FailRetryable, rnd: 1,
			wantFailed: true, wantBudget: true, wantDL: at(15 * time.Minute),
		},
		{
			name: "after the deadline the row fails", now: t0.Add(16 * time.Minute), deadline: at(15 * time.Minute), failures: 5, kind: FailRetryable, rnd: 0,
			wantFailed: true, wantBudget: true, wantDL: at(15 * time.Minute),
		},
		{
			name: "429 does not start the budget", now: t0, failures: 1, kind: FailRateLimited, retryAfter: 3 * time.Second,
			wantNext: t0.Add(3 * time.Second), wantBudget: false, wantDL: nil,
		},
		{
			name: "429 never fails a row without a deadline", now: t0.Add(24 * time.Hour), failures: 500, kind: FailRateLimited, retryAfter: 5 * time.Minute,
			wantNext: t0.Add(24*time.Hour + 5*time.Minute), wantBudget: false, wantDL: nil,
		},
		{
			name: "429 after the budget started counts toward it: final attempt at the deadline", now: t0.Add(14 * time.Minute), deadline: at(15 * time.Minute), failures: 9, kind: FailRateLimited, retryAfter: 5 * time.Minute,
			wantNext: t0.Add(15 * time.Minute), wantBudget: false, wantDL: at(15 * time.Minute),
		},
		{
			name: "429 after the deadline fails the row", now: t0.Add(15 * time.Minute), deadline: at(15 * time.Minute), failures: 9, kind: FailRateLimited, retryAfter: time.Second,
			wantFailed: true, wantBudget: false, wantDL: at(15 * time.Minute),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := NextAttempt(tc.now, tc.deadline, tc.failures, tc.kind, tc.retryAfter, fixedRand(tc.rnd))
			if d.Failed != tc.wantFailed || d.StartBudget != tc.wantBudget {
				t.Fatalf("decision = %+v", d)
			}
			if !tc.wantFailed && !d.Next.Equal(tc.wantNext) {
				t.Fatalf("next = %v, want %v", d.Next, tc.wantNext)
			}
			if (d.Deadline == nil) != (tc.wantDL == nil) || (d.Deadline != nil && !d.Deadline.Equal(*tc.wantDL)) {
				t.Fatalf("deadline = %v, want %v", d.Deadline, tc.wantDL)
			}
		})
	}
}

// Jitter must stay inside [floor, ceiling] for every random value (seeded sweep).
func TestNextAttemptJitterBounds(t *testing.T) {
	for failures := 1; failures <= 12; failures++ {
		ceiling := time.Duration(1<<min(failures-1, 6)) * time.Second
		ceiling = min(ceiling, time.Minute)
		for r := 0.0; r <= 1.0; r += 0.05 {
			d := NextAttempt(t0, nil, failures, FailRetryable, 0, fixedRand(r))
			got := d.Next.Sub(t0)
			if got < time.Second || got > ceiling {
				t.Fatalf("failures %d rnd %.2f: delay %v outside [1s, %v]", failures, r, got, ceiling)
			}
		}
	}
}
