package delivery

import (
	"context"
	"testing"
	"time"
)

// grants simulates n grants on a clock that only the limiter moves.
func grants(l *Limiter, start time.Time, n int) []time.Time {
	out := make([]time.Time, 0, n)
	now := start
	for i := 0; i < n; i++ {
		now = now.Add(l.reserve(now))
		out = append(out, now)
	}
	return out
}

// maxInWindow is the largest number of grants in any closed window of one second.
func maxInWindow(g []time.Time) int {
	best, j := 0, 0
	for i := range g {
		for g[i].Sub(g[j]) > time.Second {
			j++
		}
		best = max(best, i-j+1)
	}
	return best
}

// D-08: token bucket 95/s, burst 1. In any 1 s window at most rate + 1 grants.
func TestLimiterRate(t *testing.T) {
	l := NewLimiter(95, 1)
	g := grants(l, t0, 2000)
	if got := maxInWindow(g); got > 96 {
		t.Fatalf("%d grants in one second, want at most 96", got)
	}
	span := g[len(g)-1].Sub(g[0])
	if rate := float64(len(g)-1) / span.Seconds(); rate < 94 || rate > 95.5 {
		t.Fatalf("mean rate = %.2f/s, want about 95", rate)
	}
	if !g[0].Equal(t0) {
		t.Fatal("the first grant must be immediate (burst 1)")
	}
}

// Retries use the same limiter, so a pause and a burst of retries cannot exceed the rate.
func TestLimiterPause(t *testing.T) {
	l := NewLimiter(95, 1)
	g := grants(l, t0, 10)
	now := g[len(g)-1]

	// A shorter pause never shortens an active one.
	l.PauseUntil(now.Add(3 * time.Second))
	l.PauseUntil(now.Add(time.Second))
	d := l.reserve(now)
	if d < 3*time.Second || d > 3*time.Second+20*time.Millisecond {
		t.Fatalf("delay during a pause = %v, want about 3 s", d)
	}
	// After the pause the rate limit applies again: the next grant is one interval later.
	if d := l.reserve(now.Add(d)); d > 20*time.Millisecond || d == 0 {
		t.Fatalf("after the pause the next grant waits %v, want one interval", d)
	}

	// No grant before the pause ends, and the rate holds after it.
	l2 := NewLimiter(95, 1)
	g2 := grants(l2, t0, 5)
	pauseEnd := g2[4].Add(10 * time.Second)
	l2.PauseUntil(pauseEnd)
	after := grants(l2, g2[4], 500)
	if after[0].Before(pauseEnd) {
		t.Fatalf("first grant %v is before the pause end %v", after[0], pauseEnd)
	}
	if got := maxInWindow(after); got > 96 {
		t.Fatalf("%d grants in one second after a pause", got)
	}
}

func TestLimiterWaitHonorsPauseAndContext(t *testing.T) {
	l := NewLimiter(1000, 1)
	if err := l.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	l.PauseUntil(time.Now().Add(80 * time.Millisecond))
	start := time.Now()
	if err := l.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 70*time.Millisecond {
		t.Fatalf("Wait returned after %v during a pause", time.Since(start))
	}

	l.PauseUntil(time.Now().Add(time.Hour))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start = time.Now()
	if err := l.Wait(ctx); err == nil || time.Since(start) > time.Second {
		t.Fatalf("Wait with a cancelled context: err = %v after %v", err, time.Since(start))
	}
}

// The worker asks the limiter before it starts a request: "is the channel paused, and until when?"
func TestLimiterPausedUntil(t *testing.T) {
	l := NewLimiter(95, 1)
	if _, paused := l.PausedUntil(t0); paused {
		t.Fatal("a new limiter is not paused")
	}
	l.PauseUntil(t0.Add(3 * time.Second))
	until, paused := l.PausedUntil(t0.Add(time.Second))
	if !paused || !until.Equal(t0.Add(3*time.Second)) {
		t.Fatalf("PausedUntil = %v, %v", until, paused)
	}
	l.PauseUntil(t0.Add(time.Second)) // never shorter
	if until, _ := l.PausedUntil(t0); !until.Equal(t0.Add(3 * time.Second)) {
		t.Fatalf("a shorter pause changed it to %v", until)
	}
	if _, paused := l.PausedUntil(t0.Add(3 * time.Second)); paused {
		t.Fatal("the pause is over at its end time")
	}
}
