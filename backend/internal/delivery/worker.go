package delivery

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/store"
)

const (
	defaultPoolSize    = 32
	defaultDrain       = 10 * time.Second // D-09. The worker service has stop_grace_period 15 s.
	defaultReapEvery   = 5 * time.Second
	defaultReapLimit   = 5
	defaultLeaderRetry = 2 * time.Second
	claimTimeout       = 5 * time.Second
	dbTimeout          = 10 * time.Second // default of WorkerConfig.DBTimeout
	maxErrorRunes      = 500
)

// WorkerConfig configures the worker. Zero values use the defaults.
type WorkerConfig struct {
	// DB runs the fenced updates, the consent check and the reaper. It is the pool.
	DB store.DBTX
	// Dial opens a dedicated connection for the dispatcher lock (platform.ConnectLock). Not a pool connection.
	Dial     func(ctx context.Context) (*pgx.Conn, error)
	Sender   Sender
	Recorder Recorder

	PoolSize    int           // sender goroutines per channel. Default 32.
	RPS         float64       // tokens per second per channel. Default 95 (D-08).
	IdleWait    time.Duration // wait after an idle claim. Default 500 ms.
	Drain       time.Duration // time for in-flight sends at shutdown. Default 10 s (D-09).
	ReapEvery   time.Duration // reaper interval. Default 5 s.
	ReapLimit   int           // reaper releases per row before it fails the row. Default 5 (D-02).
	DBTimeout   time.Duration // limit of one group of database calls in a handler. Default 10 s.
	LeaderRetry time.Duration // wait before the next try to become leader. Default 2 s.
	Now         func() time.Time
	Rand        func() float64 // jitter source in [0, 1). Tests set a seed.
}

// Worker runs one dispatcher per channel (advisory lock), a pool of senders and the reaper (D-02, D-08).
type Worker struct {
	cfg      WorkerConfig
	limiters map[Channel]*Limiter
	held     heldLeases
	cache    sync.Map // campaign id -> content.Bundle. Content cannot change after approval (D-06).
}

// NewWorker returns a worker with defaults filled in.
func NewWorker(cfg WorkerConfig) *Worker {
	if cfg.PoolSize <= 0 {
		cfg.PoolSize = defaultPoolSize
	}
	if cfg.RPS <= 0 {
		cfg.RPS = DefaultRPS
	}
	if cfg.IdleWait <= 0 {
		cfg.IdleWait = IdleWait
	}
	if cfg.Drain <= 0 {
		cfg.Drain = defaultDrain
	}
	if cfg.ReapEvery <= 0 {
		cfg.ReapEvery = defaultReapEvery
	}
	if cfg.ReapLimit <= 0 {
		cfg.ReapLimit = defaultReapLimit
	}
	if cfg.LeaderRetry <= 0 {
		cfg.LeaderRetry = defaultLeaderRetry
	}
	if cfg.DBTimeout <= 0 {
		cfg.DBTimeout = dbTimeout
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Rand == nil {
		cfg.Rand = rand.Float64
	}
	if cfg.Recorder == nil {
		cfg.Recorder = NopRecorder{}
	}
	w := &Worker{cfg: cfg, limiters: map[Channel]*Limiter{}, held: heldLeases{m: map[Lease]bool{}}}
	for _, ch := range channels {
		w.limiters[ch] = NewLimiter(cfg.RPS, 1) // burst 1 (D-08)
	}
	return w
}

// Run blocks until ctx ends and the shutdown is done.
// Shutdown (D-09): stop claiming, let the in-flight sends finish for Drain, then abort them and release
// every lease that this process still holds, with lease_version + 1.
func (w *Worker) Run(ctx context.Context) error {
	// The sends use their own context. It ends only when the drain time is over.
	sendCtx, abortSends := context.WithCancel(context.WithoutCancel(ctx))
	defer abortSends()

	var dispatchers, senders, reaper sync.WaitGroup
	for _, ch := range channels {
		jobs := make(chan store.Delivery)
		for i := 0; i < w.cfg.PoolSize; i++ {
			senders.Add(1)
			go func() {
				defer senders.Done()
				for row := range jobs {
					w.handle(sendCtx, row)
				}
			}()
		}
		dispatchers.Add(1)
		go func() {
			defer dispatchers.Done()
			defer close(jobs)
			w.dispatch(ctx, ch, jobs)
		}()
	}
	reaper.Add(1)
	go func() {
		defer reaper.Done()
		w.reap(ctx)
	}()

	<-ctx.Done()
	dispatchers.Wait()
	reaper.Wait()

	drained := make(chan struct{})
	go func() { senders.Wait(); close(drained) }()
	select {
	case <-drained:
	case <-time.After(w.cfg.Drain):
		slog.Warn("worker: drain time is over, aborting the sends in flight")
		abortSends()
		select {
		case <-drained:
		case <-time.After(5 * time.Second):
			slog.Error("worker: senders did not stop")
		}
	}
	w.releaseHeld()
	return nil
}

// dispatch is the leader election of one channel. It holds the advisory lock on a dedicated connection and
// claims on that same connection. When the connection drops, PostgreSQL frees the lock, the next claim fails
// and this goroutine stops claiming, so two leaders never send at the same time (D-08, option C).
func (w *Worker) dispatch(ctx context.Context, ch Channel, jobs chan<- store.Delivery) {
	for ctx.Err() == nil {
		conn, err := w.cfg.Dial(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("worker: connect for the dispatcher lock", "channel", ch, "err", err)
			}
			_ = sleepCtx(ctx, w.cfg.LeaderRetry)
			continue
		}
		ok, err := TryLock(ctx, conn, ch)
		if err != nil || !ok {
			closeConn(conn)
			_ = sleepCtx(ctx, w.cfg.LeaderRetry) // another instance is leader
			continue
		}
		slog.Info("worker: dispatcher is leader", "channel", ch)
		w.cfg.Recorder.Leader(string(ch), true)
		err = w.lead(ctx, conn, ch, jobs)
		w.cfg.Recorder.Leader(string(ch), false)
		closeConn(conn)
		if ctx.Err() == nil {
			slog.Warn("worker: dispatcher stopped, will try to become leader again", "channel", ch, "err", err)
			_ = sleepCtx(ctx, w.cfg.LeaderRetry)
		}
	}
}

func closeConn(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = conn.Close(ctx)
}

// lead runs the claim loop on the lock connection.
func (w *Worker) lead(ctx context.Context, conn *pgx.Conn, ch Channel, jobs chan<- store.Delivery) error {
	return claimLoop(ctx, loopParams{
		Wait: w.limiters[ch].Wait,
		Claim: func(ctx context.Context) (store.Delivery, error) {
			ctx, cancel := context.WithTimeout(ctx, claimTimeout)
			defer cancel()
			return Claim(ctx, conn, ch)
		},
		Out: func(ctx context.Context, row store.Delivery) error {
			w.held.add(Lease{ID: row.ID, Version: row.LeaseVersion})
			select {
			case jobs <- row:
				return nil
			case <-ctx.Done():
				return ctx.Err() // the lease stays in held. The shutdown releases it.
			}
		},
		Sleep: sleepCtx,
		Idle:  w.cfg.IdleWait,
	})
}

// reap releases expired leases (D-02). Every worker instance runs it. The update is atomic, so a double run is safe.
func (w *Worker) reap(ctx context.Context) {
	t := time.NewTicker(w.cfg.ReapEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r, err := ReapExpired(ctx, w.cfg.DB, w.cfg.ReapLimit)
			switch {
			case err != nil && ctx.Err() == nil:
				slog.Error("worker: reaper", "err", err)
			case r.Released > 0:
				slog.Warn("worker: reaper released expired leases", "rows", r.Released)
			}
			// The reaper is the only writer of these outcomes, so it counts them here (D-02, D-09).
			for ch, n := range r.Failed {
				slog.Error("worker: reap limit reached, rows failed", "channel", ch, "rows", n)
				for i := int64(0); i < n; i++ {
					w.cfg.Recorder.Delivered(ch, ResultFailed)
				}
			}
		}
	}
}

// dbContext returns a context for one group of database calls. It ignores the cancel of the sends,
// so a write does not stop because a shutdown started: the row would stay in flight until the lease expires.
func (w *Worker) dbContext(sendCtx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(sendCtx), w.cfg.DBTimeout)
}

// handle sends one claimed row and writes the result with the fenced update.
func (w *Worker) handle(sendCtx context.Context, row store.Delivery) {
	ch := Channel(row.Channel)
	lease := Lease{ID: row.ID, Version: row.LeaseVersion}
	defer w.held.remove(lease)

	// The checks before the send have their own time limit. The write after the send gets a new one,
	// so a slow send cannot use up the time of the write.
	preCtx, cancelPre := w.dbContext(sendCtx)
	defer cancelPre()

	bundle, err := w.campaign(preCtx, row.CampaignID)
	if err != nil {
		slog.Error("worker: load campaign, the lease will expire", "delivery", row.ID, "err", err)
		return
	}
	ok, err := ConsentOK(preCtx, w.cfg.DB, ch, row.UserID, row.Recipient)
	if err != nil {
		slog.Error("worker: consent check, the lease will expire", "delivery", row.ID, "err", err)
		return
	}
	if !ok {
		changed, err := MarkSkipped(preCtx, w.cfg.DB, lease, "consent withdrawn")
		w.settle(ch, ResultSkipped, lease, changed, err)
		return
	}
	// The set of the row: its variant and the language of the kept user (D-14, D-15).
	texts, found := bundle.Find(content.Set{Variant: row.Variant, Lang: row.Lang})
	if !found {
		// Approval checks every required set, so this does not happen. A permanent failure is the safe end.
		changed, err := MarkFailed(preCtx, w.cfg.DB, lease, errNoContentSet)
		w.settle(ch, ResultFailed, lease, changed, err)
		return
	}
	msg, err := BuildMessage(ch, texts.Content(bundle.DiscountPercent), row.Recipient, row.FirstName, row.IdempotencyKey.String)
	if err != nil {
		changed, err := MarkFailed(preCtx, w.cfg.DB, lease, truncate(err.Error()))
		w.settle(ch, ResultFailed, lease, changed, err)
		return
	}

	// D-08: after a 429 is known, no new request starts on the channel until the pause ends.
	// The check is right before the request. A request that is already on the wire completes.
	if until, paused := w.limiters[ch].PausedUntil(w.cfg.Now()); paused {
		switch changed, err := Requeue(preCtx, w.cfg.DB, lease, until); {
		case err != nil:
			slog.Error("worker: requeue during a pause, the lease will expire", "delivery", row.ID, "err", err)
		case !changed:
			slog.Warn("worker: lease lost, requeue dropped", "delivery", row.ID, "lease_version", lease.Version)
		}
		return
	}

	start := time.Now()
	out := w.cfg.Sender.Send(sendCtx, msg)
	// The request was made. Count it whatever happens to the row later (D-09).
	w.cfg.Recorder.Request(string(ch), out.Kind.String(), time.Since(start))
	if sendCtx.Err() != nil {
		// The drain time is over and the send was aborted. Do not write. The shutdown releases the lease.
		w.held.keep(lease)
		return
	}

	dbCtx, cancelDB := w.dbContext(sendCtx)
	defer cancelDB()
	now := w.cfg.Now()
	failures := int(row.Attempts) + 1
	var deadline *time.Time
	if row.DeadlineAt.Valid {
		deadline = &row.DeadlineAt.Time
	}
	switch out.Kind {
	case Sent:
		if out.Replayed {
			slog.Info("worker: provider replayed the message, it was delivered before", "delivery", row.ID, "key", row.IdempotencyKey.String)
		}
		changed, err := MarkSent(dbCtx, w.cfg.DB, lease, out.MessageID)
		w.settle(ch, ResultSent, lease, changed, err)
	case Permanent:
		changed, err := MarkFailed(dbCtx, w.cfg.DB, lease, truncate(out.Err))
		w.settle(ch, ResultFailed, lease, changed, err)
	case RateLimited:
		// The whole channel pauses, not only this row (D-08).
		w.limiters[ch].PauseUntil(now.Add(out.RetryAfter))
		w.retry(dbCtx, ch, lease, NextAttempt(now, deadline, failures, FailRateLimited, out.RetryAfter, w.cfg.Rand), out)
	default: // Retry
		w.retry(dbCtx, ch, lease, NextAttempt(now, deadline, failures, FailRetryable, 0, w.cfg.Rand), out)
	}
}

func (w *Worker) retry(ctx context.Context, ch Channel, l Lease, d Decision, out Outcome) {
	if d.Failed {
		changed, err := MarkFailed(ctx, w.cfg.DB, l, truncate("retry budget used up: "+out.Err))
		w.settle(ch, ResultFailed, l, changed, err)
		return
	}
	changed, err := MarkRetry(ctx, w.cfg.DB, l, d.Next, d.StartBudget, truncate(out.Err))
	w.settle(ch, ResultRetry, l, changed, err)
}

// settle takes the result of a fenced update. The counter changes only when exactly one row changed.
// 0 rows: the lease is lost. Log it, drop the result, change nothing (D-02).
func (w *Worker) settle(ch Channel, result string, l Lease, changed bool, err error) {
	switch {
	case err != nil:
		slog.Error("worker: write result, the lease will expire", "delivery", l.ID, "result", result, "err", err)
	case !changed:
		slog.Warn("worker: lease lost, result dropped", "delivery", l.ID, "lease_version", l.Version, "result", result)
	default:
		w.cfg.Recorder.Delivered(string(ch), result)
	}
}

// errNoContentSet is the last_error of a row whose set has no stored content (D-14).
const errNoContentSet = "no content set"

// campaign returns the stored content of a campaign: all its sets. It is cached: content cannot change after approval (D-06).
func (w *Worker) campaign(ctx context.Context, id int64) (content.Bundle, error) {
	if v, ok := w.cache.Load(id); ok {
		return v.(content.Bundle), nil //nolint:forcetypeassert // only this function stores into the cache.
	}
	q := store.New(w.cfg.DB)
	row, err := q.GetCampaign(ctx, id)
	if err != nil {
		return content.Bundle{}, err
	}
	rows, err := q.ListCampaignContents(ctx, id)
	if err != nil {
		return content.Bundle{}, err
	}
	if !row.ContentSource.Valid || len(rows) == 0 {
		return content.Bundle{}, errors.New("campaign has no content")
	}
	b := content.Bundle{}
	if row.DiscountPercent.Valid {
		d := int(row.DiscountPercent.Int32)
		b.DiscountPercent = &d
	}
	for _, r := range rows {
		b.Sets = append(b.Sets, content.SetTexts{Variant: r.Variant, Lang: r.Lang,
			SMSText: r.SmsText, EmailSubject: r.EmailSubject, EmailBody: r.EmailBody})
	}
	w.cache.Store(id, b)
	return b, nil
}

// releaseHeld gives back the leases that this process still holds (D-09).
func (w *Worker) releaseHeld() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, l := range w.held.snapshot() {
		changed, err := ReleaseLease(ctx, w.cfg.DB, l)
		if err != nil {
			slog.Error("worker: release lease", "delivery", l.ID, "err", err)
		} else if changed {
			slog.Info("worker: released lease at shutdown", "delivery", l.ID)
		}
	}
}

func truncate(s string) string {
	if utf8.RuneCountInString(s) <= maxErrorRunes {
		return s
	}
	return string([]rune(s)[:maxErrorRunes])
}

// heldLeases tracks the leases that this process claimed and has not finished.
// The key is the lease (id and version), so a late handler cannot remove the entry of a newer owner of the same row.
// The value is true when the shutdown release must take the lease (the send was aborted).
type heldLeases struct {
	mu sync.Mutex
	m  map[Lease]bool
}

func (h *heldLeases) add(l Lease) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.m[l] = false
}

// remove forgets a lease, unless keep marked it for the shutdown release.
func (h *heldLeases) remove(l Lease) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.m[l] {
		delete(h.m, l)
	}
}

func (h *heldLeases) keep(l Lease) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.m[l] = true
}

func (h *heldLeases) snapshot() []Lease {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Lease, 0, len(h.m))
	for l := range h.m {
		out = append(out, l)
	}
	return out
}
