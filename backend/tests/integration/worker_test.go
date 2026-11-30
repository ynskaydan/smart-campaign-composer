package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/platform"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/provider"
)

// End-to-end tests of the worker. They commit data, so every test truncates the tables at the start and at the end.
// The fake provider records the arrival time before any delay (CLAUDE.md, known traps).

// ---- fake Recorder ----

type recorder struct {
	mu        sync.Mutex
	delivered map[string]int
	requests  map[string]int
	leader    map[string]bool
}

func newRecorder() *recorder {
	return &recorder{delivered: map[string]int{}, requests: map[string]int{}, leader: map[string]bool{}}
}

func (r *recorder) Delivered(ch, result string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.delivered[ch+"/"+result]++
}
func (r *recorder) Request(ch, class string, _ time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests[ch+"/"+class]++
}
func (r *recorder) requestCount(ch, class string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requests[ch+"/"+class]
}
func (r *recorder) Leader(ch string, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.leader[ch] = on
}
func (r *recorder) count(ch, result string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.delivered[ch+"/"+result]
}
func (r *recorder) isLeader(ch string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.leader[ch]
}

// ---- fake provider ----

type provReq struct {
	Key  string
	Path string
	At   time.Time
	Body map[string]any
}

type response struct {
	Status int
	Header map[string]string
	Block  <-chan struct{} // the handler waits for it before it answers
}

type fakeProv struct {
	srv     *httptest.Server
	mu      sync.Mutex
	reqs    []provReq
	perKey  map[string]int
	respond func(n int, r provReq) response
}

func newFakeProv(t *testing.T, respond func(n int, r provReq) response) *fakeProv {
	t.Helper()
	f := &fakeProv{perKey: map[string]int{}, respond: respond}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		at := time.Now() // arrival time, before any delay
		b, _ := io.ReadAll(r.Body)
		req := provReq{Key: r.Header.Get("Idempotency-Key"), Path: r.URL.Path, At: at}
		_ = json.Unmarshal(b, &req.Body)
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		f.perKey[req.Key]++
		n := f.perKey[req.Key]
		f.mu.Unlock()
		resp := response{Status: 200}
		if f.respond != nil {
			resp = f.respond(n, req)
		}
		if resp.Block != nil {
			select {
			case <-resp.Block:
			case <-r.Context().Done():
				return
			}
		}
		for k, v := range resp.Header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(resp.Status)
		if resp.Status/100 == 2 {
			_, _ = fmt.Fprintf(w, `{"message_id":"m-%s-%d"}`, req.Key, n)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeProv) requests() []provReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]provReq(nil), f.reqs...)
}

func (f *fakeProv) keyCount(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.perKey[key]
}

// maxPerSecond is the largest number of arrivals in any closed window of one second.
func maxPerSecond(reqs []provReq) int {
	ts := make([]time.Time, len(reqs))
	for i, r := range reqs {
		ts[i] = r.At
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].Before(ts[j]) })
	best, j := 0, 0
	for i := range ts {
		for ts[i].Sub(ts[j]) > time.Second {
			j++
		}
		best = max(best, i-j+1)
	}
	return best
}

// ---- fixture ----

type fixture struct {
	pool  *pgxpool.Pool
	cid   int64
	users []int64
}

const truncateAll = `TRUNCATE deliveries, approvals, campaigns, events, consents, users RESTART IDENTITY CASCADE`

// testURL returns the test database URL. Some tests run TRUNCATE on it, so the database name
// must end in _test. A URL that points to the app database fails the test before any write.
func testURL(t *testing.T) string {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Fatal("TEST_DATABASE_URL is not set")
	}
	u, err := neturl.Parse(raw)
	if err != nil {
		t.Fatalf("TEST_DATABASE_URL is not a valid URL: %v", err)
	}
	if name := strings.TrimPrefix(u.Path, "/"); !strings.HasSuffix(name, "_test") {
		t.Fatalf("TEST_DATABASE_URL database %q does not end in _test. The tests run TRUNCATE", name)
	}
	return raw
}

// newFixture commits n Konya users, an approved campaign and the delivery rows (sms always, email if withEmail).
func newFixture(t *testing.T, n int, withEmail bool) *fixture {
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

	email := "NULL"
	if withEmail {
		email = "'u' || g || '@example.com'"
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(`INSERT INTO users (first_name, last_name, email, phone, city)
		SELECT 'U' || g, 'T', %s, '0532' || lpad(g::text, 7, '0'), 'konya' FROM generate_series(1, $1) g`, email), n); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, channel, status)
		SELECT id, c, 'opted_in' FROM users, unnest(ARRAY['sms', 'email']) c`); err != nil {
		t.Fatal(err)
	}
	fx := &fixture{pool: pool}
	if err := pool.QueryRow(ctx, `INSERT INTO campaigns (brief, segment_rule, status, version, discount_percent, content_source)
		VALUES ('b', '{}', 'approved', 2, 30, 'human') RETURNING id`).Scan(&fx.cid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO campaign_contents (campaign_id, variant, lang, sms_text, email_subject, email_body)
		VALUES ($1, 'a', 'tr', 'Merhaba {{first_name}} %30', 'Konu {{first_name}}', 'Selam {{first_name}}')`, fx.cid); err != nil {
		t.Fatal(err)
	}
	err = platform.WithTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := delivery.CreateRows(ctx, tx, fx.cid, time.Time{}, false, fragRows(t, konyaRule()))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `SELECT id FROM users ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		fx.users = append(fx.users, id)
	}
	return fx
}

func (f *fixture) key(user int64, ch string) string {
	return fmt.Sprintf("c%d:u%d:%s", f.cid, user, ch)
}

func (f *fixture) stats(t *testing.T) map[string]int {
	t.Helper()
	s, err := delivery.Stats(context.Background(), f.pool, f.cid)
	if err != nil {
		t.Fatal(err)
	}
	return s.ByStatus
}

func (f *fixture) rowID(t *testing.T, user int64, ch string) int64 {
	t.Helper()
	var id int64
	if err := f.pool.QueryRow(context.Background(), `SELECT id FROM deliveries WHERE campaign_id = $1 AND user_id = $2 AND channel = $3`, f.cid, user, ch).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout after %v: %s", timeout, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ---- running a worker ----

type workerOpts struct {
	drain     time.Duration
	pool      int
	rand      func() float64
	dbTimeout time.Duration
	reapLimit int // 0 = default
}

type runningWorker struct {
	cancel context.CancelFunc
	done   chan error
	once   sync.Once
}

func startWorker(t *testing.T, fx *fixture, prov *fakeProv, rec delivery.Recorder, o workerOpts) *runningWorker {
	t.Helper()
	url := testURL(t)
	w := delivery.NewWorker(delivery.WorkerConfig{
		DB:          fx.pool,
		Dial:        func(ctx context.Context) (*pgx.Conn, error) { return platform.ConnectLock(ctx, url) },
		Sender:      &provider.Client{BaseURL: prov.srv.URL},
		Recorder:    rec,
		PoolSize:    o.pool,
		IdleWait:    20 * time.Millisecond,
		LeaderRetry: 100 * time.Millisecond,
		ReapEvery:   100 * time.Millisecond,
		ReapLimit:   o.reapLimit,
		Drain:       o.drain,
		DBTimeout:   o.dbTimeout,
		Rand:        o.rand,
	})
	ctx, cancel := context.WithCancel(context.Background())
	rw := &runningWorker{cancel: cancel, done: make(chan error, 1)}
	go func() { rw.done <- w.Run(ctx) }()
	t.Cleanup(func() { rw.stop(t) })
	return rw
}

func (rw *runningWorker) stop(t *testing.T) {
	t.Helper()
	rw.once.Do(func() {
		rw.cancel()
		select {
		case err := <-rw.done:
			if err != nil {
				t.Errorf("worker stopped with an error: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("the worker did not stop")
		}
	})
}

// ---- tests ----

func TestWorkerSendsEverything(t *testing.T) {
	fx := newFixture(t, 20, true) // 20 sms rows and 20 email rows
	prov := newFakeProv(t, nil)
	rec := newRecorder()
	startWorker(t, fx, prov, rec, workerOpts{})
	waitFor(t, 20*time.Second, "40 rows sent", func() bool { return fx.stats(t)["sent"] == 40 })

	if n := len(prov.requests()); n != 40 {
		t.Fatalf("provider got %d requests, want 40", n)
	}
	for _, u := range fx.users {
		for _, ch := range []string{"sms", "email"} {
			if c := prov.keyCount(fx.key(u, ch)); c != 1 {
				t.Errorf("key %s requested %d times", fx.key(u, ch), c)
			}
		}
	}
	var sms, email *provReq
	for _, r := range prov.requests() {
		r := r
		switch {
		case r.Key == fx.key(fx.users[0], "sms"):
			sms = &r
		case r.Key == fx.key(fx.users[0], "email"):
			email = &r
		}
	}
	if sms == nil || sms.Path != "/v1/sms" || sms.Body["to"] != "+905320000001" || sms.Body["text"] != "Merhaba U1 %30" {
		t.Fatalf("sms request = %+v", sms)
	}
	if email == nil || email.Path != "/v1/email" || email.Body["to"] != "u1@example.com" || email.Body["subject"] != "Konu U1" ||
		email.Body["text"] != "Selam U1" || !strings.Contains(fmt.Sprint(email.Body["html"]), "Selam U1") {
		t.Fatalf("email request = %+v", email)
	}
	if rec.count("sms", "sent") != 20 || rec.count("email", "sent") != 20 {
		t.Fatalf("sent counters: sms %d, email %d", rec.count("sms", "sent"), rec.count("email", "sent"))
	}
	waitFor(t, 5*time.Second, "leaders", func() bool { return rec.isLeader("sms") && rec.isLeader("email") })
	var attempts, withID int
	if err := fx.pool.QueryRow(context.Background(), `SELECT count(*) FILTER (WHERE attempts = 1), count(*) FILTER (WHERE provider_message_id IS NOT NULL) FROM deliveries WHERE campaign_id = $1`, fx.cid).Scan(&attempts, &withID); err != nil || attempts != 40 || withID != 40 {
		t.Fatalf("attempts=1: %d, with message id: %d, err %v", attempts, withID, err)
	}
}

// A 5xx is retried with the same key. The budget starts at the first failure (D-07, D-08).
func TestWorkerRetries5xxWithTheSameKey(t *testing.T) {
	fx := newFixture(t, 3, false)
	prov := newFakeProv(t, func(n int, _ provReq) response {
		if n == 1 {
			return response{Status: 500}
		}
		return response{Status: 200}
	})
	rec := newRecorder()
	startWorker(t, fx, prov, rec, workerOpts{rand: func() float64 { return 0 }}) // jitter 0: delay is the 1 s floor
	waitFor(t, 20*time.Second, "3 rows sent", func() bool { return fx.stats(t)["sent"] == 3 })

	first := map[string]time.Time{}
	for _, r := range prov.requests() {
		if prev, ok := first[r.Key]; ok {
			if gap := r.At.Sub(prev); gap < 900*time.Millisecond {
				t.Errorf("key %s retried after %v, want at least the 1 s floor", r.Key, gap)
			}
		} else {
			first[r.Key] = r.At
		}
	}
	for _, u := range fx.users {
		if c := prov.keyCount(fx.key(u, "sms")); c != 2 {
			t.Errorf("key %s requested %d times, want 2", fx.key(u, "sms"), c)
		}
	}
	var attempts, withDeadline int
	if err := fx.pool.QueryRow(context.Background(), `SELECT min(attempts), count(deadline_at) FROM deliveries WHERE campaign_id = $1`, fx.cid).Scan(&attempts, &withDeadline); err != nil || attempts != 2 || withDeadline != 3 {
		t.Fatalf("min attempts %d, rows with deadline %d, err %v", attempts, withDeadline, err)
	}
	if rec.count("sms", "sent") != 3 || rec.count("sms", "retry") != 3 || rec.count("sms", "failed") != 0 {
		t.Fatalf("counters: sent %d, retry %d, failed %d", rec.count("sms", "sent"), rec.count("sms", "retry"), rec.count("sms", "failed"))
	}
}

// A 429 pauses the whole channel until Retry-After. It does not start the budget (D-08).
func TestWorker429PausesTheChannel(t *testing.T) {
	fx := newFixture(t, 10, false)
	var once sync.Once
	prov := newFakeProv(t, func(int, provReq) response {
		limited := false
		once.Do(func() { limited = true })
		if limited {
			return response{Status: 429, Header: map[string]string{"Retry-After": "2"}}
		}
		return response{Status: 200}
	})
	rec := newRecorder()
	startWorker(t, fx, prov, rec, workerOpts{})
	waitFor(t, 20*time.Second, "10 rows sent", func() bool { return fx.stats(t)["sent"] == 10 })

	reqs := prov.requests()
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].At.Before(reqs[j].At) })
	t0 := reqs[0].At // the request that got the 429
	// Requests that were already on the wire when the 429 came are fine. After a short grace, the channel is quiet.
	for _, r := range reqs[1:] {
		if d := r.At.Sub(t0); d > 300*time.Millisecond && d < 1900*time.Millisecond {
			t.Fatalf("request %s arrived %v after the 429, inside the pause", r.Key, d)
		}
	}
	if len(reqs) < 11 {
		t.Fatalf("%d requests: the 429 row must be sent again", len(reqs))
	}
	var withDeadline int
	if err := fx.pool.QueryRow(context.Background(), `SELECT count(deadline_at) FROM deliveries WHERE campaign_id = $1`, fx.cid).Scan(&withDeadline); err != nil || withDeadline != 0 {
		t.Fatalf("a 429 started the budget: %d rows have a deadline, err %v", withDeadline, err)
	}
}

// Other 4xx: permanent failure. No retry (D-08).
func TestWorkerPermanentFailure(t *testing.T) {
	fx := newFixture(t, 4, false)
	bad := fx.key(fx.users[1], "sms")
	prov := newFakeProv(t, func(_ int, r provReq) response {
		if r.Key == bad {
			return response{Status: 400}
		}
		return response{Status: 200}
	})
	rec := newRecorder()
	startWorker(t, fx, prov, rec, workerOpts{})
	waitFor(t, 20*time.Second, "3 sent, 1 failed", func() bool { s := fx.stats(t); return s["sent"] == 3 && s["failed"] == 1 })

	time.Sleep(300 * time.Millisecond) // a wrong retry would show now
	if c := prov.keyCount(bad); c != 1 {
		t.Fatalf("a permanent failure was requested %d times", c)
	}
	var lastErr string
	var attempts int
	if err := fx.pool.QueryRow(context.Background(), `SELECT last_error, attempts FROM deliveries WHERE id = $1`, fx.rowID(t, fx.users[1], "sms")).Scan(&lastErr, &attempts); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(lastErr, "400") || attempts != 1 {
		t.Fatalf("last_error = %q, attempts = %d", lastErr, attempts)
	}
	if rec.count("sms", "failed") != 1 || rec.count("sms", "sent") != 3 {
		t.Fatalf("counters: failed %d, sent %d", rec.count("sms", "failed"), rec.count("sms", "sent"))
	}
}

// The provider answers 200 with Idempotent-Replayed: the message was delivered before. The row is sent (D-07).
func TestWorkerReplayIsSent(t *testing.T) {
	fx := newFixture(t, 3, false)
	prov := newFakeProv(t, func(int, provReq) response {
		return response{Status: 200, Header: map[string]string{"Idempotent-Replayed": "true"}}
	})
	rec := newRecorder()
	startWorker(t, fx, prov, rec, workerOpts{})
	waitFor(t, 20*time.Second, "3 rows sent", func() bool { return fx.stats(t)["sent"] == 3 })
	if rec.count("sms", "sent") != 3 {
		t.Fatalf("sent counter = %d", rec.count("sms", "sent"))
	}
}

// Consent is checked again at send time (D-03, D-06).
func TestWorkerSkipsUserWhoOptedOutAfterApproval(t *testing.T) {
	fx := newFixture(t, 3, false)
	out := fx.users[1]
	if _, err := fx.pool.Exec(context.Background(), `UPDATE consents SET status = 'opted_out' WHERE user_id = $1 AND channel = 'sms'`, out); err != nil {
		t.Fatal(err)
	}
	prov := newFakeProv(t, nil)
	rec := newRecorder()
	startWorker(t, fx, prov, rec, workerOpts{})
	waitFor(t, 20*time.Second, "2 sent, 1 skipped", func() bool { s := fx.stats(t); return s["sent"] == 2 && s["skipped"] == 1 })
	if c := prov.keyCount(fx.key(out, "sms")); c != 0 {
		t.Fatalf("the provider got %d requests for a user who opted out", c)
	}
	if len(prov.requests()) != 2 || rec.count("sms", "skipped") != 1 {
		t.Fatalf("requests %d, skipped counter %d", len(prov.requests()), rec.count("sms", "skipped"))
	}
}

// D-08: at most 100 requests in any 1 s window, measured at the provider by arrival time.
func TestWorkerRateAtTheProvider(t *testing.T) {
	fx := newFixture(t, 300, false)
	prov := newFakeProv(t, nil)
	startWorker(t, fx, prov, newRecorder(), workerOpts{pool: 32})
	start := time.Now()
	waitFor(t, 30*time.Second, "300 rows sent", func() bool { return fx.stats(t)["sent"] == 300 })
	reqs := prov.requests()
	if len(reqs) != 300 {
		t.Fatalf("%d requests, want 300", len(reqs))
	}
	if got := maxPerSecond(reqs); got > 100 {
		t.Fatalf("%d requests in one second, want at most 100", got)
	}
	if time.Since(start) < 2*time.Second {
		t.Fatalf("300 rows took %v: the limiter did not slow the worker down", time.Since(start))
	}
}

// A worker that lost its lease must not change the row or count anything (D-02).
func TestWorkerLostLeaseChangesNothing(t *testing.T) {
	fx := newFixture(t, 1, false)
	key := fx.key(fx.users[0], "sms")
	release := make(chan struct{})
	prov := newFakeProv(t, func(n int, _ provReq) response {
		if n == 1 {
			return response{Status: 200, Block: release} // the stale worker waits here
		}
		return response{Status: 200, Header: map[string]string{"Idempotent-Replayed": "true"}}
	})
	rec := newRecorder()
	startWorker(t, fx, prov, rec, workerOpts{})
	waitFor(t, 10*time.Second, "first request", func() bool { return prov.keyCount(key) == 1 })

	// Expire the lease. The reaper releases the row, another claim sends it again.
	id := fx.rowID(t, fx.users[0], "sms")
	if _, err := fx.pool.Exec(context.Background(), `UPDATE deliveries SET lease_until = now() - interval '1 second' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "row sent by the second owner", func() bool { return fx.stats(t)["sent"] == 1 })

	close(release) // the stale worker gets its answer now
	time.Sleep(500 * time.Millisecond)

	s := stateOf(t, fx.pool, id)
	if s.Status != "sent" || s.Attempts != 1 || s.LeaseVersion != 3 {
		t.Fatalf("state = %+v, want sent, attempts 1, lease_version 3 (claim, reap, claim)", s)
	}
	if rec.count("sms", "sent") != 1 {
		t.Fatalf("sent counter = %d: the stale result was counted", rec.count("sms", "sent"))
	}
	if c := prov.keyCount(key); c != 2 {
		t.Fatalf("provider requests = %d, want 2", c)
	}
	// D-09: the outcome counter ignores the stale result. The request counter counts both requests,
	// because the stale worker did make its request.
	if got := rec.requestCount("sms", "sent"); got != 2 {
		t.Fatalf("provider_requests sent = %d, want 2 (the stale request was made)", got)
	}
}

// The time limit of the database calls does not run during the send. A send that is slower than the limit
// must still be written (D-02). Without this the write fails and the row waits for the reaper.
func TestWorkerSlowSendDoesNotUseUpTheWriteTimeout(t *testing.T) {
	fx := newFixture(t, 1, false)
	key := fx.key(fx.users[0], "sms")
	release := make(chan struct{})
	prov := newFakeProv(t, func(int, provReq) response { return response{Status: 200, Block: release} })
	rec := newRecorder()
	const dbTimeout = 300 * time.Millisecond
	startWorker(t, fx, prov, rec, workerOpts{dbTimeout: dbTimeout})
	waitFor(t, 10*time.Second, "request in flight", func() bool { return prov.keyCount(key) == 1 })

	time.Sleep(2 * dbTimeout) // lower bound: the time limit that the handler had before the send is over
	close(release)
	waitFor(t, 10*time.Second, "row sent", func() bool { return fx.stats(t)["sent"] == 1 })

	s := stateOf(t, fx.pool, fx.rowID(t, fx.users[0], "sms"))
	if s.Status != "sent" || s.LeaseVersion != 1 || s.Attempts != 1 {
		t.Fatalf("state = %+v, want sent, lease_version 1, attempts 1 (one claim, no reaper release)", s)
	}
	if rec.count("sms", "sent") != 1 {
		t.Fatalf("sent counter = %d, want 1", rec.count("sms", "sent"))
	}
}

// Graceful shutdown: drain, then release the leases with lease_version + 1 (D-09).
func TestWorkerShutdownReleasesLeases(t *testing.T) {
	fx := newFixture(t, 1, false)
	key := fx.key(fx.users[0], "sms")
	release := make(chan struct{})
	prov := newFakeProv(t, func(int, provReq) response { return response{Status: 200, Block: release} })
	t.Cleanup(func() { close(release) })
	rec := newRecorder()
	rw := startWorker(t, fx, prov, rec, workerOpts{drain: 300 * time.Millisecond})
	waitFor(t, 10*time.Second, "request in flight", func() bool { return prov.keyCount(key) == 1 })

	start := time.Now()
	rw.stop(t)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("shutdown took %v", d)
	}
	id := fx.rowID(t, fx.users[0], "sms")
	s := stateOf(t, fx.pool, id)
	if s.Status != "retry_scheduled" || s.LeaseVersion != 2 || s.HasLease || s.Attempts != 0 {
		t.Fatalf("state after shutdown = %+v, want retry_scheduled, lease_version 2, no lease, attempts 0", s)
	}
	if rec.count("sms", "sent")+rec.count("sms", "retry")+rec.count("sms", "failed") != 0 {
		t.Fatal("the aborted request was counted")
	}
}

// Two workers, one dies as leader. The other takes over. No key is sent twice and the rate holds (option C).
func TestWorkerFailover(t *testing.T) {
	fx := newFixture(t, 200, false)
	prov := newFakeProv(t, nil)
	recA, recB := newRecorder(), newRecorder()
	startWorker(t, fx, prov, recA, workerOpts{})
	startWorker(t, fx, prov, recB, workerOpts{})
	waitFor(t, 10*time.Second, "30 rows sent", func() bool { return fx.stats(t)["sent"] >= 30 })

	holder := func() (int32, bool) {
		var pid int32
		err := fx.pool.QueryRow(context.Background(), `SELECT pid FROM pg_locks WHERE locktype = 'advisory'
			AND classid = $1::oid AND objid = $2::oid AND objsubid = 2 AND granted`,
			oidOf(delivery.LockNamespace), oidOf(delivery.LockKey(delivery.SMS))).Scan(&pid)
		return pid, err == nil
	}
	killed, ok := holder()
	if !ok {
		t.Fatal("nobody holds the sms lock")
	}
	if _, err := fx.pool.Exec(context.Background(), `SELECT pg_terminate_backend($1)`, killed); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "a new leader", func() bool { pid, ok := holder(); return ok && pid != killed })
	waitFor(t, 30*time.Second, "200 rows sent", func() bool { return fx.stats(t)["sent"] == 200 })

	for _, u := range fx.users {
		if c := prov.keyCount(fx.key(u, "sms")); c != 1 {
			t.Fatalf("key %s was sent %d times", fx.key(u, "sms"), c)
		}
	}
	if got := maxPerSecond(prov.requests()); got > 100 {
		t.Fatalf("%d requests in one second across the failover, want at most 100", got)
	}
	if !recA.isLeader("sms") && !recB.isLeader("sms") {
		t.Fatal("no worker reports itself as leader")
	}
}

// D-08: after a 429 is known, no new request starts on the channel until the pause ends.
// Requests already on the wire complete. One sender and a 429 that arrives late make the case exact:
// the second row is claimed and waits for the sender while the first request is on the wire.
func TestWorkerNoNewRequestAfter429UntilPauseEnds(t *testing.T) {
	fx := newFixture(t, 3, false)
	release := make(chan struct{})
	var count atomic.Int32
	prov := newFakeProv(t, func(int, provReq) response {
		if count.Add(1) == 1 {
			return response{Status: 429, Header: map[string]string{"Retry-After": "2"}, Block: release}
		}
		return response{Status: 200}
	})
	rec := newRecorder()
	startWorker(t, fx, prov, rec, workerOpts{pool: 1})
	waitFor(t, 10*time.Second, "first request on the wire", func() bool { return len(prov.requests()) == 1 })
	secondRow := fx.rowID(t, fx.users[1], "sms")
	waitFor(t, 10*time.Second, "second row claimed", func() bool { return stateOf(t, fx.pool, secondRow).Status == "in_flight" })

	released := time.Now()
	close(release) // the 429 reaches the worker now
	waitFor(t, 5*time.Second, "second row requeued", func() bool { return stateOf(t, fx.pool, secondRow).Status == "retry_scheduled" })

	s := stateOf(t, fx.pool, secondRow)
	if s.Attempts != 0 || s.LastError != nil || s.LeaseVersion != 2 || len(prov.requests()) != 1 {
		t.Fatalf("requeued row = %+v, requests %d: want no attempt, no error text, lease_version 2, still 1 request", s, len(prov.requests()))
	}
	if d := s.NextAttempt.Sub(released); d < time.Second {
		t.Fatalf("next_attempt_at is %v after the 429, want at least about the 2 s pause", d)
	}

	waitFor(t, 20*time.Second, "all rows sent", func() bool { return fx.stats(t)["sent"] == 3 })
	reqs := prov.requests()
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].At.Before(reqs[j].At) })
	if gap := reqs[1].At.Sub(released); gap < 1900*time.Millisecond {
		t.Fatalf("a request started %v after the 429 became known, inside the 2 s pause", gap)
	}
	if got := rec.requestCount("sms", "rate_limited"); got != 1 {
		t.Fatalf("rate_limited requests = %d, want 1", got)
	}
	if got := rec.requestCount("sms", "sent"); got != 3 {
		t.Fatalf("sent requests = %d, want 3", got)
	}
}

// The reaper counts deliveries_total{result="failed"} once for a row it fails at the reap limit.
// The stale worker's later result changes nothing and counts nothing (D-02, D-09).
func TestWorkerReapLimitCountsFailedOnce(t *testing.T) {
	fx := newFixture(t, 1, false)
	key := fx.key(fx.users[0], "sms")
	release := make(chan struct{})
	prov := newFakeProv(t, func(int, provReq) response {
		return response{Status: 200, Block: release} // the stale worker waits here
	})
	rec := newRecorder()
	startWorker(t, fx, prov, rec, workerOpts{reapLimit: 1})
	waitFor(t, 10*time.Second, "first request", func() bool { return prov.keyCount(key) == 1 })

	id := fx.rowID(t, fx.users[0], "sms")
	if _, err := fx.pool.Exec(context.Background(), `UPDATE deliveries SET lease_until = now() - interval '1 second' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "row failed by the reaper", func() bool { return fx.stats(t)["failed"] == 1 })
	waitFor(t, 5*time.Second, "failed counter", func() bool { return rec.count("sms", "failed") == 1 })

	close(release) // the stale worker gets its answer now
	time.Sleep(500 * time.Millisecond)

	s := stateOf(t, fx.pool, id)
	if s.Status != "failed" || s.LastError == nil || *s.LastError != "reap_limit" || s.LeaseVersion != 2 || s.Attempts != 0 {
		t.Fatalf("state = %+v, want failed, reap_limit, lease_version 2 (claim, reap), attempts 0 (reaper and stale worker do not change it)", s)
	}
	if rec.count("sms", "failed") != 1 || rec.count("sms", "sent") != 0 {
		t.Fatalf("counters: failed %d, sent %d, want 1 and 0", rec.count("sms", "failed"), rec.count("sms", "sent"))
	}
}
