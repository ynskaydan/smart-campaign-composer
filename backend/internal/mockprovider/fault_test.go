package mockprovider

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestDecideIsDeterministic(t *testing.T) {
	c := DefaultConfig()
	c.Seed = 7
	for i := range 200 {
		key := fmt.Sprintf("c1:u%d:sms", i)
		for n := 1; n <= 3; n++ {
			if a, b := c.Decide(key, n), c.Decide(key, n); a != b {
				t.Fatalf("%s n=%d: %+v then %+v", key, n, a, b)
			}
		}
	}
}

func TestDecideDependsOnSeedKeyAndAttempt(t *testing.T) {
	a, b := DefaultConfig(), DefaultConfig()
	b.Seed = 2
	var seedDiff, attemptDiff int
	for i := range 500 {
		key := fmt.Sprintf("c1:u%d:sms", i)
		if a.Decide(key, 1) != b.Decide(key, 1) {
			seedDiff++
		}
		if a.Decide(key, 1) != a.Decide(key, 2) {
			attemptDiff++
		}
	}
	// The delay comes from the same hash, so almost every decision differs.
	if seedDiff < 400 || attemptDiff < 400 {
		t.Fatalf("different seed: %d of 500 differ, different attempt: %d of 500 differ", seedDiff, attemptDiff)
	}
}

func TestDecideRatesAndDelayBounds(t *testing.T) {
	tests := []struct {
		name               string
		r5xx, r429, rlost  float64
		wantNone, want5xx  float64
		want429, wantLost  float64
		delayMin, delayMax time.Duration
	}{
		{"defaults", 0.05, 0.002, 0.01, 0.938, 0.05, 0.002, 0.01, 50 * time.Millisecond, 300 * time.Millisecond},
		{"no faults", 0, 0, 0, 1, 0, 0, 0, 0, 0},
		{"heavy", 0.3, 0.2, 0.1, 0.4, 0.3, 0.2, 0.1, time.Second, 2 * time.Second},
		{"only lost", 0, 0, 1, 0, 0, 0, 1, 10 * time.Millisecond, 10 * time.Millisecond},
	}
	const total = 20000
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := Config{Seed: 3, Rate5xx: tc.r5xx, Rate429: tc.r429, RateLost: tc.rlost, DelayMin: tc.delayMin, DelayMax: tc.delayMax}
			got := map[FaultKind]int{}
			for i := range total {
				d := c.Decide(fmt.Sprintf("c9:u%d:email", i), 1)
				got[d.Kind]++
				if d.Kind == Fault429 {
					if d.Delay != 0 {
						t.Fatalf("a 429 has a delay of %v", d.Delay)
					}
					continue
				}
				if d.Delay < tc.delayMin || d.Delay > tc.delayMax {
					t.Fatalf("delay %v outside %v..%v", d.Delay, tc.delayMin, tc.delayMax)
				}
			}
			for kind, want := range map[FaultKind]float64{FaultNone: tc.wantNone, Fault5xx: tc.want5xx, Fault429: tc.want429, FaultLost: tc.wantLost} {
				// 4 standard deviations of a binomial share, and at least 0.5 percentage points.
				tol := math.Max(0.005, 4*math.Sqrt(want*(1-want)/total))
				if share := float64(got[kind]) / total; math.Abs(share-want) > tol {
					t.Errorf("kind %d: share %.4f, want %.4f ± %.4f", kind, share, want, tol)
				}
			}
		})
	}
}

func TestMessageIDIsStablePerKeyAndSeed(t *testing.T) {
	c := DefaultConfig()
	first, again := c.messageID("c1:u1:sms"), c.messageID("c1:u1:sms")
	if first != again {
		t.Fatal("the id of one key changes")
	}
	if c.messageID("c1:u1:sms") == c.messageID("c1:u2:sms") {
		t.Fatal("two keys share an id")
	}
	d := c
	d.Seed = 99
	if c.messageID("c1:u1:sms") == d.messageID("c1:u1:sms") {
		t.Fatal("two seeds share an id")
	}
	if id := c.messageID("c1:u1:sms"); len(id) != len("mock-")+24 {
		t.Fatalf("id %q has an unexpected length", id)
	}
}
