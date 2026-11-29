//go:build measure

package integration

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"
)

// Throughput of one channel against the mock provider with a fixed delay (D-08).
// `make measure` runs it. It only logs. It has no speed assertion: speed depends on the machine.

func TestMeasureThroughput(t *testing.T) {
	for _, c := range []struct{ pool, rows int }{{32, 600}, {128, 1200}} {
		t.Run(fmt.Sprintf("pool_%d", c.pool), func(t *testing.T) { measureOnce(t, c.pool, c.rows) })
	}
}

func measureOnce(t *testing.T, pool, rows int) {
	const delay = time.Second
	fx := newFixture(t, rows, false) // SMS only
	db := mockPool(t)
	cfg := quiet()
	cfg.DelayMin, cfg.DelayMax = delay, delay
	srv := startMock(t, db, cfg, nil)
	startWorker(t, fx, &fakeProv{srv: srv}, newRecorder(), workerOpts{pool: pool})

	begin := time.Now()
	waitFor(t, 180*time.Second, "all rows sent", func() bool { return fx.stats(t)["sent"] == rows })
	total := time.Since(begin)

	dbRows, err := db.Query(context.Background(), `SELECT arrived_at FROM requests ORDER BY arrived_at`)
	if err != nil {
		t.Fatal(err)
	}
	defer dbRows.Close()
	var reqs []provReq
	for dbRows.Next() {
		var at time.Time
		if err := dbRows.Scan(&at); err != nil {
			t.Fatal(err)
		}
		reqs = append(reqs, provReq{At: at})
	}
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].At.Before(reqs[j].At) })

	// Steady state: the arrivals between 20 % and 80 % of the run. The ramp-up and the tail are left out.
	lo, hi := len(reqs)/5, len(reqs)*4/5
	steady := float64(hi-lo) / reqs[hi].At.Sub(reqs[lo].At).Seconds()
	t.Logf("pool=%d delay=%s rows=%d: steady %.1f req/s at the provider, overall %.1f sends/s (%.1f s), max in any 1 s window %d, requests %d",
		pool, delay, rows, steady, float64(rows)/total.Seconds(), total.Seconds(), maxPerSecond(reqs), len(reqs))
}
