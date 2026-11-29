package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/mockprovider"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/provider"
)

// Tests of the mock provider and of the worker against it (D-07, D-08, D-09).
// D-11 forbids an import of mockprovider in app packages. These tests are not app code:
// they start the handler in process (httptest) and call it over HTTP like the worker does.

const mockTestDB = "mockprovider_test"

// mockPool opens the mock test database, creates it if it is missing, migrates and empties it.
func mockPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	base := testURL(t)
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + mockTestDB

	// A volume from before the init script has no such database. Create it.
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, mockTestDB).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		if _, err := admin.Exec(ctx, `CREATE DATABASE `+mockTestDB); err != nil { // fixed name, no value
			t.Fatal(err)
		}
	}
	_ = admin.Close(ctx)

	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	if err := mockprovider.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	const clean = `TRUNCATE messages, requests RESTART IDENTITY`
	if _, err := pool.Exec(ctx, clean); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), clean)
		pool.Close()
	})
	return pool
}

// quiet has no random faults and no delay.
func quiet() mockprovider.Config {
	c := mockprovider.DefaultConfig()
	c.Rate5xx, c.Rate429, c.RateLost = 0, 0, 0
	c.DelayMin, c.DelayMax = 0, 0
	return c
}

func startMock(t *testing.T, db *pgxpool.Pool, cfg mockprovider.Config, fault mockprovider.FaultFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer((&mockprovider.Server{DB: db, Config: cfg, Fault: fault}).Handler())
	t.Cleanup(s.Close)
	return s
}

func post(t *testing.T, base, path, key, body string) (*http.Response, string, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	// A new transport per call: no connection reuse, so net/http does not retry by itself.
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := c.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b), nil
}

const smsBody = `{"to":"+905320000001","text":"Merhaba"}`

func messageID(t *testing.T, body string) string {
	t.Helper()
	var out struct {
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || out.MessageID == "" {
		t.Fatalf("body %q has no message_id (%v)", body, err)
	}
	return out.MessageID
}

func mockStats(t *testing.T, base string) mockprovider.Stats {
	t.Helper()
	resp, err := http.Get(base + "/v1/stats") //nolint:gosec,noctx // Test server URL.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var s mockprovider.Stats
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMockNewKeyThenReplay(t *testing.T) {
	db := mockPool(t)
	srv := startMock(t, db, quiet(), nil)

	r1, b1, err := post(t, srv.URL, "/v1/sms", "c1:u1:sms", smsBody)
	if err != nil {
		t.Fatal(err)
	}
	if r1.StatusCode != http.StatusAccepted || r1.Header.Get("Idempotent-Replayed") != "" {
		t.Fatalf("first request: %d, replay header %q", r1.StatusCode, r1.Header.Get("Idempotent-Replayed"))
	}
	r2, b2, err := post(t, srv.URL, "/v1/sms", "c1:u1:sms", `{"to":"+905320000009","text":"Other text"}`)
	if err != nil {
		t.Fatal(err)
	}
	if r2.StatusCode != http.StatusOK || r2.Header.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("second request: %d, replay header %q", r2.StatusCode, r2.Header.Get("Idempotent-Replayed"))
	}
	if messageID(t, b1) != messageID(t, b2) {
		t.Fatalf("replay gave %s, first gave %s", b2, b1)
	}
	// The first message stays. The replay does not overwrite it.
	var to string
	if err := db.QueryRow(context.Background(), `SELECT recipient FROM messages WHERE idempotency_key = 'c1:u1:sms'`).Scan(&to); err != nil || to != "+905320000001" {
		t.Fatalf("stored recipient %q, err %v", to, err)
	}
	st := mockStats(t, srv.URL)
	if st.Received != 2 || st.UniqueKeys != 1 || st.Replays != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestMockFaults(t *testing.T) {
	tests := []struct {
		name       string
		retryAfter time.Duration
		kind       mockprovider.FaultKind
		wantStatus int  // 0: the client gets a connection error
		wantStored bool // the message is in the store
		wantResult string
		wantHeader string
	}{
		{"429 gives Retry-After", 3 * time.Second, mockprovider.Fault429, 429, false, "rate_limited", "3"},
		{"Retry-After rounds up", 1500 * time.Millisecond, mockprovider.Fault429, 429, false, "rate_limited", "2"},
		{"5xx stores nothing", time.Second, mockprovider.Fault5xx, 503, false, "server_error", ""},
		{"lost response stores the message", time.Second, mockprovider.FaultLost, 0, true, "lost", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := mockPool(t)
			cfg := quiet()
			cfg.RetryAfter = tc.retryAfter
			srv := startMock(t, db, cfg, func(string, int) mockprovider.Decision { return mockprovider.Decision{Kind: tc.kind} })

			resp, _, err := post(t, srv.URL, "/v1/sms", "c1:u1:sms", smsBody)
			if tc.wantStatus == 0 {
				if err == nil {
					t.Fatalf("got status %d, want a connection error", resp.StatusCode)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if resp.StatusCode != tc.wantStatus || resp.Header.Get("Retry-After") != tc.wantHeader {
					t.Fatalf("status %d, Retry-After %q, want %d and %q", resp.StatusCode, resp.Header.Get("Retry-After"), tc.wantStatus, tc.wantHeader)
				}
			}
			var stored int
			if err := db.QueryRow(context.Background(), `SELECT count(*) FROM messages`).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if (stored == 1) != tc.wantStored || stored > 1 {
				t.Fatalf("%d stored messages, want stored=%v", stored, tc.wantStored)
			}
			st := mockStats(t, srv.URL)
			if st.ByResult[tc.wantResult] != 1 || st.Received != 1 {
				t.Fatalf("stats = %+v, want one %s", st, tc.wantResult)
			}
		})
	}
}

func TestMockBadRequests(t *testing.T) {
	long := strings.Repeat("k", 256)
	tests := []struct {
		name, path, key, body string
	}{
		{"no key", "/v1/sms", "", smsBody},
		{"key too long", "/v1/sms", long, smsBody},
		{"not json", "/v1/sms", "k", `{"to":`},
		{"sms without to", "/v1/sms", "k", `{"text":"x"}`},
		{"sms without text", "/v1/sms", "k", `{"to":"+90"}`},
		{"email without subject", "/v1/email", "k", `{"to":"a@b.c","text":"x","html":"<p>x</p>"}`},
		{"email without html", "/v1/email", "k", `{"to":"a@b.c","subject":"s","text":"x"}`},
		{"NUL character", "/v1/sms", "k", `{"to":"+90","text":"a\u0000b"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := startMock(t, mockPool(t), quiet(), nil)
			resp, _, err := post(t, srv.URL, tc.path, tc.key, tc.body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status %d, want 400", resp.StatusCode)
			}
			if st := mockStats(t, srv.URL); st.Received != 0 || st.UniqueKeys != 0 {
				t.Fatalf("a bad request was counted: %+v", st)
			}
		})
	}
}

func TestMockAttemptNumberCountsPerKey(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := startMock(t, mockPool(t), quiet(), func(key string, n int) mockprovider.Decision {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, fmt.Sprintf("%s#%d", key, n))
		return mockprovider.Decision{}
	})
	for _, key := range []string{"a", "a", "b", "a"} {
		if _, _, err := post(t, srv.URL, "/v1/sms", key, smsBody); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if got, want := strings.Join(seen, " "), "a#1 a#2 b#1 a#3"; got != want {
		t.Fatalf("attempts = %q, want %q", got, want)
	}
}

// A client that gives up before the delay ends leaves no message (D-07: only a finished request stores).
func TestMockAbandonedRequestStoresNothing(t *testing.T) {
	db := mockPool(t)
	srv := startMock(t, db, quiet(), func(string, int) mockprovider.Decision {
		return mockprovider.Decision{Delay: 5 * time.Second}
	})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/sms", strings.NewReader(smsBody))
	req.Header.Set("Idempotency-Key", "k")
	c := &http.Client{Timeout: 200 * time.Millisecond, Transport: &http.Transport{DisableKeepAlives: true}}
	if _, err := c.Do(req); err == nil { //nolint:bodyclose // The request must fail.
		t.Fatal("the request did not time out")
	}
	waitFor(t, 5*time.Second, "result abandoned", func() bool { return mockStats(t, srv.URL).ByResult["abandoned"] == 1 })
	if st := mockStats(t, srv.URL); st.UniqueKeys != 0 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestMockStatsByChannel(t *testing.T) {
	srv := startMock(t, mockPool(t), quiet(), nil)
	for _, c := range []struct{ path, key, body string }{
		{"/v1/sms", "c1:u1:sms", smsBody},
		{"/v1/sms", "c1:u2:sms", smsBody},
		{"/v1/email", "c1:u1:email", `{"to":"a@b.c","subject":"s","text":"x","html":"<p>x</p>"}`},
		{"/v1/email", "c1:u1:email", `{"to":"a@b.c","subject":"s","text":"x","html":"<p>x</p>"}`},
	} {
		if _, _, err := post(t, srv.URL, c.path, c.key, c.body); err != nil {
			t.Fatal(err)
		}
	}
	st := mockStats(t, srv.URL)
	if st.Received != 4 || st.UniqueKeys != 3 || st.Replays != 1 ||
		st.ByChannel["sms"]["accepted"] != 2 || st.ByChannel["email"]["accepted"] != 1 || st.ByChannel["email"]["replayed"] != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestMockMigrateTwiceAndPurge(t *testing.T) {
	ctx := context.Background()
	db := mockPool(t)
	if err := mockprovider.Migrate(ctx, db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	var applied int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&applied); err != nil || applied != 1 {
		t.Fatalf("%d applied migrations, err %v", applied, err)
	}

	srv := startMock(t, db, quiet(), nil)
	if _, _, err := post(t, srv.URL, "/v1/sms", "fresh", smsBody); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO messages (idempotency_key, channel, recipient, text, message_id, created_at)
		VALUES ('old', 'sms', '+90', 'x', 'mock-old', now() - interval '25 hours')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO requests (channel, idempotency_key, arrived_at, result)
		VALUES ('sms', 'old', now() - interval '25 hours', 'accepted')`); err != nil {
		t.Fatal(err)
	}
	if err := mockprovider.Purge(ctx, db, mockprovider.Retention); err != nil {
		t.Fatal(err)
	}
	if st := mockStats(t, srv.URL); st.Received != 1 || st.UniqueKeys != 1 {
		t.Fatalf("after purge: %+v", st)
	}
	// The key of an old message is free again after the retention.
	if resp, _, err := post(t, srv.URL, "/v1/sms", "old", smsBody); err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("a purged key was not accepted: %v", err)
	}
}

// The worker side of the contract: provider.Client maps every mock answer to the right Outcome (D-07, D-08).
func TestMockContractWithProviderClient(t *testing.T) {
	msg := delivery.Message{Channel: delivery.SMS, To: "+905320000001", Text: "Merhaba", Key: "c1:u1:sms"}
	tests := []struct {
		name  string
		fault mockprovider.Decision
		msg   delivery.Message
		first bool // send once before, so the key exists
		check func(o delivery.Outcome) bool
	}{
		{"new key is sent", mockprovider.Decision{}, msg, false,
			func(o delivery.Outcome) bool { return o.Kind == delivery.Sent && !o.Replayed && o.MessageID != "" }},
		{"known key is a replay", mockprovider.Decision{}, msg, true,
			func(o delivery.Outcome) bool { return o.Kind == delivery.Sent && o.Replayed && o.MessageID != "" }},
		{"429 pauses the channel", mockprovider.Decision{Kind: mockprovider.Fault429}, msg, false,
			func(o delivery.Outcome) bool { return o.Kind == delivery.RateLimited && o.RetryAfter == 2*time.Second }},
		{"503 is retried", mockprovider.Decision{Kind: mockprovider.Fault5xx}, msg, false,
			func(o delivery.Outcome) bool { return o.Kind == delivery.Retry }},
		// net/http may retry a request with an Idempotency-Key on its own. Then the client already holds the replay.
		{"lost response is retried or replayed", mockprovider.Decision{Kind: mockprovider.FaultLost}, msg, false,
			func(o delivery.Outcome) bool {
				return o.Kind == delivery.Retry || (o.Kind == delivery.Sent && o.Replayed)
			}},
		{"bad request is permanent", mockprovider.Decision{}, delivery.Message{Channel: delivery.SMS, To: "+90", Key: "c1:u9:sms"}, false,
			func(o delivery.Outcome) bool { return o.Kind == delivery.Permanent }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := quiet()
			cfg.RetryAfter = 2 * time.Second
			var calls atomic.Int32
			srv := startMock(t, mockPool(t), cfg, func(string, int) mockprovider.Decision {
				if tc.first && calls.Add(1) == 1 {
					return mockprovider.Decision{}
				}
				return tc.fault
			})
			c := &provider.Client{BaseURL: srv.URL, Timeout: 5 * time.Second}
			if tc.first {
				if o := c.Send(context.Background(), tc.msg); o.Kind != delivery.Sent {
					t.Fatalf("first send: %+v", o)
				}
				// The second call uses the fault of the case, which is none. The key is known.
			}
			if o := c.Send(context.Background(), tc.msg); !tc.check(o) {
				t.Fatalf("outcome = %+v", o)
			}
		})
	}
}

// B6: the provider stores the message, the response is lost, the retry gets a replay (D-07).
// Proof of no double send: the mock holds one message per key, and every row has the id of that message.
func TestWorkerLostResponseGetsReplay(t *testing.T) {
	const n = 20
	fx := newFixture(t, n, false)
	db := mockPool(t)
	srv := startMock(t, db, quiet(), func(_ string, attempt int) mockprovider.Decision {
		if attempt == 1 {
			return mockprovider.Decision{Kind: mockprovider.FaultLost}
		}
		return mockprovider.Decision{}
	})
	startWorker(t, fx, &fakeProv{srv: srv}, newRecorder(), workerOpts{rand: func() float64 { return 0 }})
	waitFor(t, 30*time.Second, "all rows sent", func() bool { return fx.stats(t)["sent"] == n })

	// Every key got two requests: the first was lost, the second was a replay.
	// A second request comes from the worker, or from net/http before the worker sees the error. Both are safe.
	st := mockStats(t, srv.URL)
	if st.Received != 2*n || st.UniqueKeys != n || st.Replays != n || st.ByResult["lost"] != n {
		t.Fatalf("stats = %+v, want received %d, unique keys %d, replays %d, lost %d", st, 2*n, n, n, n)
	}

	rows, err := fx.pool.Query(context.Background(), `SELECT idempotency_key, provider_message_id FROM deliveries WHERE campaign_id = $1`, fx.cid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var checked int
	for rows.Next() {
		var key, got string
		if err := rows.Scan(&key, &got); err != nil {
			t.Fatal(err)
		}
		var want string
		if err := db.QueryRow(context.Background(), `SELECT message_id FROM messages WHERE idempotency_key = $1`, key).Scan(&want); err != nil {
			t.Fatalf("key %s has no stored message: %v", key, err)
		}
		if got != want {
			t.Errorf("key %s: row has message id %q, the provider stored %q", key, got, want)
		}
		checked++
	}
	if checked != n {
		t.Fatalf("checked %d rows, want %d", checked, n)
	}
}

// Seeded faults (D-09): 5xx, 429, lost responses and delays. Every row ends sent, and no key gets two messages.
func TestWorkerWithSeededFaults(t *testing.T) {
	const n = 150
	fx := newFixture(t, n, false)
	db := mockPool(t)
	cfg := mockprovider.DefaultConfig()
	cfg.Seed = 11
	cfg.Rate5xx, cfg.Rate429, cfg.RateLost = 0.10, 0.01, 0.05
	cfg.DelayMin, cfg.DelayMax = 5*time.Millisecond, 50*time.Millisecond
	cfg.RetryAfter = time.Second
	srv := startMock(t, db, cfg, nil)
	startWorker(t, fx, &fakeProv{srv: srv}, newRecorder(), workerOpts{pool: 16, rand: func() float64 { return 0 }})
	waitFor(t, 90*time.Second, "all rows sent", func() bool { return fx.stats(t)["sent"] == n })

	st := mockStats(t, srv.URL)
	if st.UniqueKeys != n {
		t.Fatalf("%d stored messages for %d rows", st.UniqueKeys, n)
	}
	if faults := st.ByResult["server_error"] + st.ByResult["lost"] + st.ByResult["rate_limited"]; faults == 0 {
		t.Fatalf("the seed injected no fault: %+v", st)
	}

	// D-08: at most 100 requests in any 1 s window, by arrival time at the provider.
	rows, err := db.Query(context.Background(), `SELECT arrived_at FROM requests`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var reqs []provReq
	for rows.Next() {
		var at time.Time
		if err := rows.Scan(&at); err != nil {
			t.Fatal(err)
		}
		reqs = append(reqs, provReq{At: at})
	}
	if got := maxPerSecond(reqs); got > 100 {
		t.Fatalf("%d requests in one second, want at most 100", got)
	}
}
