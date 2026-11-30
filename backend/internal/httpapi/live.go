package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

// Live dashboard (D-09, D-11). One aggregation per tick goes to all SSE clients of a campaign.
// Every event is a full snapshot, so a client that reconnects needs no replay.

const (
	defaultLiveTick      = time.Second
	defaultHeartbeat     = 15 * time.Second
	defaultMaxStreams    = 64
	snapshotTimeout      = 5 * time.Second
	streamWriteTimeout   = 10 * time.Second
	errCodeTooManyStream = "too_many_streams"
)

// deliveryStatuses are the statuses of a delivery row (migration 20261127185429). The counts hold all of them.
var deliveryStatuses = []string{"pending", "in_flight", "retry_scheduled", "sent", "failed", "skipped", "cancelled"}

// Snapshot is the delivery state of one campaign at one time. It holds codes and counts only.
type Snapshot struct {
	CampaignID int64          `json:"campaign_id"`
	Status     string         `json:"campaign_status"`
	Counts     map[string]int `json:"counts"` // every status of deliveryStatuses, zero filled
	Total      int            `json:"total"`
	// ByVariant has the counts per variant, each zero filled like Counts. Only variants with rows are in it (D-14).
	ByVariant map[string]map[string]int `json:"by_variant"`
	// ByLang has the counts per language, zero filled the same way (D-15).
	ByLang map[string]map[string]int `json:"by_lang"`
	// ScheduledAt is the time when the rows become due (D-13). Not set for a campaign without approval.
	ScheduledAt *time.Time `json:"scheduled_at,omitempty"`
	At          time.Time  `json:"at"`
}

// NewSnapshot builds a snapshot from the GROUP BY status result (delivery.Stats).
// The total does not change with the variants: it is the sum of Counts.
func NewSnapshot(campaignID int64, campaignStatus string, stats delivery.StatsResult, at time.Time) Snapshot {
	s := Snapshot{CampaignID: campaignID, Status: campaignStatus, Counts: make(map[string]int, len(deliveryStatuses)),
		ByVariant: make(map[string]map[string]int, len(stats.ByVariant)),
		ByLang:    make(map[string]map[string]int, len(stats.ByLang)), At: at}
	for _, st := range deliveryStatuses {
		s.Counts[st] = stats.ByStatus[st]
		s.Total += stats.ByStatus[st]
	}
	zeroFill := func(dst map[string]map[string]int, src map[string]map[string]int) {
		for key, byStatus := range src {
			counts := make(map[string]int, len(deliveryStatuses))
			for _, st := range deliveryStatuses {
				counts[st] = byStatus[st]
			}
			dst[key] = counts
		}
	}
	zeroFill(s.ByVariant, stats.ByVariant)
	zeroFill(s.ByLang, stats.ByLang)
	return s
}

// SnapshotFunc reads the snapshot of a campaign. A missing campaign returns an error that wraps campaign.ErrNotFound.
type SnapshotFunc func(ctx context.Context, campaignID int64) (Snapshot, error)

var (
	errTooManyStreams = errors.New("httpapi: too many live streams")
	errLiveClosed     = errors.New("httpapi: live broadcaster is stopped")
)

// Broadcaster sends a snapshot to the subscribers of a campaign every tick. It is not a handler (D-11).
type Broadcaster struct {
	snapshot  SnapshotFunc
	tick      time.Duration
	heartbeat time.Duration
	maxSubs   int

	mu     sync.Mutex
	subs   map[int64]map[*subscriber]struct{}
	count  int
	closed bool
}

type subscriber struct{ ch chan Snapshot }

// NewBroadcaster returns a broadcaster. Call Run to start it. A zero tick means 1 s.
func NewBroadcaster(snapshot SnapshotFunc, tick time.Duration) *Broadcaster {
	if tick <= 0 {
		tick = defaultLiveTick
	}
	return &Broadcaster{
		snapshot: snapshot, tick: tick, heartbeat: defaultHeartbeat, maxSubs: defaultMaxStreams,
		subs: map[int64]map[*subscriber]struct{}{},
	}
}

// Run ticks until ctx ends. Then it closes every subscriber, so the stream handlers return before server shutdown.
func (b *Broadcaster) Run(ctx context.Context) {
	t := time.NewTicker(b.tick)
	defer t.Stop()
	defer b.close()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			b.publish(ctx)
		}
	}
}

// publish makes one snapshot per campaign that has a subscriber.
func (b *Broadcaster) publish(ctx context.Context) {
	b.mu.Lock()
	ids := make([]int64, 0, len(b.subs))
	for id := range b.subs {
		ids = append(ids, id)
	}
	b.mu.Unlock()

	for _, id := range ids {
		c, cancel := context.WithTimeout(ctx, snapshotTimeout)
		snap, err := b.snapshot(c, id)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("httpapi: live snapshot", "campaign", id, "err", err)
			}
			continue
		}
		b.mu.Lock()
		for s := range b.subs[id] {
			// Only this goroutine sends. A slow client loses the old snapshot, never the new one.
			select {
			case s.ch <- snap:
			default:
				select {
				case <-s.ch:
				default:
				}
				select {
				case s.ch <- snap:
				default:
				}
			}
		}
		b.mu.Unlock()
	}
}

func (b *Broadcaster) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for _, set := range b.subs {
		for s := range set {
			close(s.ch)
		}
	}
	b.subs = map[int64]map[*subscriber]struct{}{}
	b.count = 0
}

// subscribe adds a client. The channel closes when the broadcaster stops. unsubscribe is safe to call after that.
func (b *Broadcaster) subscribe(id int64) (<-chan Snapshot, func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, nil, errLiveClosed
	}
	if b.count >= b.maxSubs {
		return nil, nil, errTooManyStreams
	}
	s := &subscriber{ch: make(chan Snapshot, 1)}
	if b.subs[id] == nil {
		b.subs[id] = map[*subscriber]struct{}{}
	}
	b.subs[id][s] = struct{}{}
	b.count++
	return s.ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if set, ok := b.subs[id]; ok {
			if _, ok := set[s]; ok {
				delete(set, s)
				b.count--
				if len(set) == 0 {
					delete(b.subs, id)
				}
			}
		}
	}, nil
}

// GET /api/campaigns/{id}/stream. Server-sent events. The client reads it with fetch (D-09, D-12).
// Event "stats" carries a full Snapshot. It comes at once, then every tick. A comment line keeps idle connections open.
func (s *server) streamCampaign(w http.ResponseWriter, r *http.Request) {
	id, ok := campaignID(w, r)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		internalError(w, "stream campaign", errors.New("response writer cannot flush"))
		return
	}
	live := s.Live
	updates, unsubscribe, err := live.subscribe(id)
	switch {
	case errors.Is(err, errTooManyStreams):
		writeError(w, http.StatusServiceUnavailable, errCodeTooManyStream, "")
		return
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "unavailable", "")
		return
	}
	defer unsubscribe()

	ctx, cancel := context.WithTimeout(r.Context(), snapshotTimeout)
	first, err := live.snapshot(ctx, id)
	cancel()
	if err != nil {
		campaignError(w, "stream campaign", err) // 404 for an unknown campaign, before the stream starts
		return
	}

	startEventStream(w, flusher)

	rc := http.NewResponseController(w)
	write := func(s string) bool {
		// A stalled client must not hold the handler for ever. The route has no server write timeout (D-09).
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout)) // not supported by every writer. Ignore.
		if _, err := w.Write([]byte(s)); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	sendStats := func(snap Snapshot) bool {
		b, err := json.Marshal(snap)
		if err != nil {
			slog.Error("httpapi: encode snapshot", "err", err)
			return true
		}
		return write("event: stats\ndata: " + string(b) + "\n\n") // JSON has no raw newline
	}

	if !sendStats(first) {
		return
	}
	hb := time.NewTicker(live.heartbeat)
	defer hb.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case snap, open := <-updates:
			if !open {
				return // the broadcaster stopped: server shutdown
			}
			if !sendStats(snap) {
				return
			}
		case <-hb.C:
			if !write(": ping\n\n") {
				return
			}
		}
	}
}
