package delivery

import (
	"context"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Default send rate per channel (D-08). The contract is 100/s at the provider. 95/s leaves a margin.
const DefaultRPS = 95

// Limiter is the token bucket of one channel with a pause (D-08).
// Every request takes a token, retries too. A 429 pauses the whole channel until Retry-After.
type Limiter struct {
	mu          sync.Mutex
	lim         *rate.Limiter
	pausedUntil time.Time
	now         func() time.Time
}

// NewLimiter returns a limiter with the given rate and burst size. D-08 uses burst 1.
func NewLimiter(rps float64, burst int) *Limiter {
	return &Limiter{lim: rate.NewLimiter(rate.Limit(rps), burst), now: time.Now}
}

// PauseUntil stops all grants until t. A pause never gets shorter.
func (l *Limiter) PauseUntil(t time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if t.After(l.pausedUntil) {
		l.pausedUntil = t
	}
}

func (l *Limiter) paused(now time.Time) bool {
	_, paused := l.PausedUntil(now)
	return paused
}

// PausedUntil reports whether the channel is paused at now, and until when.
// The worker asks before it starts a request (D-08).
func (l *Limiter) PausedUntil(now time.Time) (time.Time, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pausedUntil, l.pausedUntil.After(now)
}

// reserve takes a token and returns how long the caller must wait from now.
// The wait includes the pause. It takes the clock as a parameter, so tests can simulate time.
func (l *Limiter) reserve(now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	start := now
	if l.pausedUntil.After(start) {
		start = l.pausedUntil
	}
	r := l.lim.ReserveN(start, 1)
	return start.Sub(now) + r.DelayFrom(start)
}

// Wait blocks until the caller may send. It returns the context error when the context ends first.
// A pause can start while Wait sleeps. Then Wait takes a new token after the pause, so no grant falls inside it.
func (l *Limiter) Wait(ctx context.Context) error {
	for {
		if d := l.reserve(l.now()); d > 0 {
			timer := time.NewTimer(d)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !l.paused(l.now()) {
			return nil
		}
	}
}
