package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

// fakeSnapshots is a SnapshotFunc. It counts the calls per campaign. Campaign 404 does not exist.
type fakeSnapshots struct {
	mu    sync.Mutex
	calls map[int64]int
	sent  atomic.Int32 // grows with every call, so a test sees the newest snapshot
}

func (f *fakeSnapshots) fn(_ context.Context, id int64) (Snapshot, error) {
	if id == 404 {
		return Snapshot{}, fmt.Errorf("fake: %w", campaign.ErrNotFound)
	}
	f.mu.Lock()
	if f.calls == nil {
		f.calls = map[int64]int{}
	}
	f.calls[id]++
	f.mu.Unlock()
	return NewSnapshot(id, "approved", delivery.StatsResult{ByStatus: map[string]int{"sent": int(f.sent.Add(1)), "pending": 2}}, time.Unix(0, 0).UTC()), nil
}

func (f *fakeSnapshots) callsFor(id int64) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[id]
}

func (b *Broadcaster) streams() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.count
}

func liveServer(t *testing.T, b *Broadcaster) *httptest.Server {
	t.Helper()
	d := testDeps()
	d.Live = b
	srv := httptest.NewServer(NewRouter(d))
	t.Cleanup(srv.Close)
	return srv
}

func openStream(t *testing.T, srv *httptest.Server, path, token string) (*http.Response, *bufio.Scanner, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp, bufio.NewScanner(resp.Body), cancel
}

// readEvent returns the next "event:" and "data:" pair. Comment lines are skipped.
func readEvent(t *testing.T, sc *bufio.Scanner) (event, data string) {
	t.Helper()
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		case line == "" && event != "":
			return event, data
		}
	}
	t.Fatalf("stream ended: %v", sc.Err())
	return "", ""
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStreamNeedsToken(t *testing.T) {
	srv := liveServer(t, NewBroadcaster((&fakeSnapshots{}).fn, time.Hour))
	for _, token := range []string{"", "wrong"} {
		resp, _, _ := openStream(t, srv, "/api/campaigns/1/stream", token)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("token %q: status %d, want 401", token, resp.StatusCode)
		}
	}
}

func TestStreamUnknownCampaignIs404BeforeTheStream(t *testing.T) {
	b := NewBroadcaster((&fakeSnapshots{}).fn, time.Hour)
	srv := liveServer(t, b)
	for _, path := range []string{"/api/campaigns/404/stream", "/api/campaigns/abc/stream", "/api/campaigns/0/stream"} {
		resp, _, _ := openStream(t, srv, path, "tok")
		if resp.StatusCode != http.StatusNotFound || strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
			t.Fatalf("%s: status %d, content type %q", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	waitUntil(t, "no subscriber left", func() bool { return b.streams() == 0 })
}

func TestStreamSendsAFullSnapshotAtOnce(t *testing.T) {
	// The tick is an hour: the first event must not wait for it.
	srv := liveServer(t, NewBroadcaster((&fakeSnapshots{}).fn, time.Hour))
	resp, sc, _ := openStream(t, srv, "/api/campaigns/7/stream", "tok")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("status %d, headers %v", resp.StatusCode, resp.Header)
	}
	ev, data := readEvent(t, sc)
	if ev != "stats" {
		t.Fatalf("event %q, want stats", ev)
	}
	var snap Snapshot
	if err := json.Unmarshal([]byte(data), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.CampaignID != 7 || snap.Status != "approved" || snap.Total != 3 || snap.Counts["pending"] != 2 || snap.Counts["sent"] != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
	for _, st := range deliveryStatuses { // zero filled: the client needs no default
		if _, ok := snap.Counts[st]; !ok {
			t.Errorf("counts has no %q", st)
		}
	}
	if len(snap.Counts) != len(deliveryStatuses) {
		t.Errorf("counts has %d keys, want %d", len(snap.Counts), len(deliveryStatuses))
	}
}

func TestStreamGetsAnUpdateEveryTick(t *testing.T) {
	b := NewBroadcaster((&fakeSnapshots{}).fn, 10*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); b.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	srv := liveServer(t, b)
	_, sc, _ := openStream(t, srv, "/api/campaigns/1/stream", "tok")
	last := -1
	for range 4 {
		_, data := readEvent(t, sc)
		var snap Snapshot
		if err := json.Unmarshal([]byte(data), &snap); err != nil {
			t.Fatal(err)
		}
		if snap.Counts["sent"] <= last {
			t.Fatalf("sent %d after %d: the snapshot did not change", snap.Counts["sent"], last)
		}
		last = snap.Counts["sent"]
	}
}

// D-09: one aggregation per tick, whatever the number of clients.
func TestPublishMakesOneSnapshotPerCampaign(t *testing.T) {
	f := &fakeSnapshots{}
	b := NewBroadcaster(f.fn, time.Hour)
	var chans []<-chan Snapshot
	for _, id := range []int64{1, 1, 1, 2} {
		ch, _, err := b.subscribe(id)
		if err != nil {
			t.Fatal(err)
		}
		chans = append(chans, ch)
	}
	b.publish(context.Background())
	if f.callsFor(1) != 1 || f.callsFor(2) != 1 {
		t.Fatalf("snapshot calls: campaign 1 = %d, campaign 2 = %d, want 1 and 1", f.callsFor(1), f.callsFor(2))
	}
	for i, ch := range chans {
		select {
		case <-ch:
		default:
			t.Errorf("subscriber %d got nothing", i)
		}
	}
	// The three clients of campaign 1 got the same snapshot.
	b.publish(context.Background())
	if f.callsFor(1) != 2 {
		t.Fatalf("campaign 1 calls = %d after two ticks, want 2", f.callsFor(1))
	}
}

func TestSlowClientGetsTheNewestSnapshot(t *testing.T) {
	b := NewBroadcaster((&fakeSnapshots{}).fn, time.Hour)
	ch, _, err := b.subscribe(1)
	if err != nil {
		t.Fatal(err)
	}
	for range 5 { // nobody reads: the buffer holds one snapshot
		b.publish(context.Background())
	}
	snap := <-ch
	if snap.Counts["sent"] != 5 {
		t.Fatalf("sent = %d, want the 5th snapshot", snap.Counts["sent"])
	}
	select {
	case s := <-ch:
		t.Fatalf("a second snapshot is waiting: %+v", s)
	default:
	}
}

func TestStreamSendsHeartbeat(t *testing.T) {
	b := NewBroadcaster((&fakeSnapshots{}).fn, time.Hour)
	b.heartbeat = 20 * time.Millisecond
	srv := liveServer(t, b)
	_, sc, _ := openStream(t, srv, "/api/campaigns/1/stream", "tok")
	readEvent(t, sc)
	for sc.Scan() {
		if sc.Text() == ": ping" {
			return
		}
	}
	t.Fatalf("no heartbeat: %v", sc.Err())
}

func TestStreamEndsWhenTheClientLeaves(t *testing.T) {
	b := NewBroadcaster((&fakeSnapshots{}).fn, time.Hour)
	srv := liveServer(t, b)
	_, sc, cancel := openStream(t, srv, "/api/campaigns/1/stream", "tok")
	readEvent(t, sc)
	if b.streams() != 1 {
		t.Fatalf("%d streams, want 1", b.streams())
	}
	cancel()
	waitUntil(t, "subscriber removed", func() bool { return b.streams() == 0 })
}

// Server shutdown: Run ends, every stream ends, and a new stream is refused.
func TestStreamsEndWhenRunStops(t *testing.T) {
	b := NewBroadcaster((&fakeSnapshots{}).fn, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); b.Run(ctx) }()

	srv := liveServer(t, b)
	_, sc, _ := openStream(t, srv, "/api/campaigns/1/stream", "tok")
	readEvent(t, sc)
	cancel()
	<-done
	if sc.Scan() {
		t.Fatalf("the stream sent %q after Run stopped", sc.Text())
	}
	resp, _, _ := openStream(t, srv, "/api/campaigns/1/stream", "tok")
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d after stop, want 503", resp.StatusCode)
	}
}

func TestStreamCapReturns503(t *testing.T) {
	b := NewBroadcaster((&fakeSnapshots{}).fn, time.Hour)
	b.maxSubs = 1
	srv := liveServer(t, b)
	_, sc, cancel := openStream(t, srv, "/api/campaigns/1/stream", "tok")
	readEvent(t, sc)

	resp, _, _ := openStream(t, srv, "/api/campaigns/1/stream", "tok")
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", resp.StatusCode)
	}
	cancel()
	waitUntil(t, "slot free", func() bool { return b.streams() == 0 })
	resp, _, _ = openStream(t, srv, "/api/campaigns/1/stream", "tok")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d after a slot was free, want 200", resp.StatusCode)
	}
}

func TestNoLiveRouteWithoutBroadcaster(t *testing.T) {
	srv := httptest.NewServer(NewRouter(testDeps()))
	t.Cleanup(srv.Close)
	resp, _, _ := openStream(t, srv, "/api/campaigns/1/stream", "tok")
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

// The snapshot adds counts per variant. The total is the sum of the statuses, not of the variants twice (D-14).
func TestSnapshotByVariant(t *testing.T) {
	stats := delivery.StatsResult{
		ByStatus: map[string]int{"sent": 3, "pending": 2},
		ByVariant: map[string]map[string]int{
			"a": {"sent": 2, "pending": 1},
			"b": {"sent": 1, "pending": 1},
		},
	}
	s := NewSnapshot(7, "approved", stats, time.Unix(0, 0).UTC())
	if s.Total != 5 {
		t.Fatalf("total = %d, want 5", s.Total)
	}
	if len(s.ByVariant) != 2 || s.ByVariant["a"]["sent"] != 2 || s.ByVariant["b"]["pending"] != 1 {
		t.Fatalf("by_variant = %v", s.ByVariant)
	}
	for variant, counts := range s.ByVariant {
		if len(counts) != len(deliveryStatuses) {
			t.Errorf("variant %s: %d statuses, want all %d (zero filled)", variant, len(counts), len(deliveryStatuses))
		}
	}
	b, err := json.Marshal(s)
	if err != nil || !strings.Contains(string(b), `"by_variant":{"a":{`) {
		t.Fatalf("snapshot = %s, %v", b, err)
	}
	// No rows: by_variant is an empty object, not null.
	b, _ = json.Marshal(NewSnapshot(7, "approved", delivery.StatsResult{}, time.Unix(0, 0).UTC()))
	if !strings.Contains(string(b), `"by_variant":{}`) {
		t.Fatalf("empty snapshot = %s", b)
	}
}

// The snapshot adds counts per language, zero filled. Languages with no rows are not in it (D-15).
func TestSnapshotByLang(t *testing.T) {
	stats := delivery.StatsResult{
		ByStatus:  map[string]int{"sent": 4, "pending": 1},
		ByVariant: map[string]map[string]int{"a": {"sent": 4, "pending": 1}},
		ByLang:    map[string]map[string]int{"tr": {"sent": 3}, "en": {"sent": 1, "pending": 1}},
	}
	s := NewSnapshot(7, "approved", stats, time.Unix(0, 0).UTC())
	if s.Total != 5 || s.ByLang["tr"]["sent"] != 3 || s.ByLang["en"]["pending"] != 1 {
		t.Fatalf("snapshot = %+v", s)
	}
	for lang, counts := range s.ByLang {
		if len(counts) != len(deliveryStatuses) {
			t.Errorf("language %s: %d statuses, want %d", lang, len(counts), len(deliveryStatuses))
		}
	}
	b, _ := json.Marshal(NewSnapshot(7, "approved", delivery.StatsResult{}, time.Unix(0, 0).UTC()))
	if !strings.Contains(string(b), `"by_lang":{}`) {
		t.Fatalf("empty snapshot = %s", b)
	}
}
