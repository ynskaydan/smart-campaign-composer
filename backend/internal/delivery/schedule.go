package delivery

import "time"

// Retry rules (D-08).
const (
	// Budget is the time budget of one message. It starts at the first 5xx or timeout.
	Budget = 15 * time.Minute
	// BackoffFloor and BackoffCap bound the exponential backoff with full jitter.
	BackoffFloor = time.Second
	BackoffCap   = time.Minute
)

// FailKind is the reason of a failed attempt that is not final.
type FailKind int

const (
	// FailRetryable: 5xx, timeout, connection error. Starts the budget.
	FailRetryable FailKind = iota
	// FailRateLimited: 429. Does not start the budget. Counts toward it once it has started.
	FailRateLimited
)

// Decision is what to do with a row after a failed attempt.
type Decision struct {
	Failed      bool       // the budget is used up: the row fails
	Next        time.Time  // next_attempt_at, when not Failed
	StartBudget bool       // the update sets deadline_at = COALESCE(deadline_at, now() + 15 min)
	Deadline    *time.Time // the effective deadline that this decision used. Nil: no budget started.
}

// NextAttempt decides the next step after a failed attempt (D-08).
//
//   - deadline is the stored deadline_at, nil when the budget has not started.
//   - failures counts the failed attempts of the row, including this one (at least 1).
//   - A retryable failure starts the budget when it has not started. A 429 does not.
//   - The row fails when now is at or after the deadline.
//   - When the next attempt would fall after the deadline, one final attempt runs at the deadline.
//   - rnd gives a number in [0, 1]. Tests set the seed (CLAUDE.md, testing rules).
func NextAttempt(now time.Time, deadline *time.Time, failures int, kind FailKind, retryAfter time.Duration, rnd func() float64) Decision {
	d := Decision{StartBudget: kind == FailRetryable}
	eff := deadline
	if eff == nil && kind == FailRetryable {
		t := now.Add(Budget)
		eff = &t
	}
	d.Deadline = eff
	if eff != nil && !now.Before(*eff) {
		d.Failed = true
		return d
	}
	delay := retryAfter
	if kind == FailRetryable {
		delay = backoff(failures, rnd)
	}
	next := now.Add(delay)
	if eff != nil && next.After(*eff) {
		next = *eff
	}
	d.Next = next
	return d
}

// backoff is full jitter: a random delay in [0, min(cap, floor * 2^(failures-1))], never below the floor.
func backoff(failures int, rnd func() float64) time.Duration {
	exp := min(max(failures-1, 0), 6) // 1 s << 6 = 64 s is above the cap, so a larger shift changes nothing
	ceiling := min(BackoffFloor<<exp, BackoffCap)
	return max(time.Duration(rnd()*float64(ceiling)), BackoffFloor)
}
