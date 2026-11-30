// Package httpapi holds all HTTP handlers of the api service (D-11).
package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

const (
	defaultGenerateTimeout = 60 * time.Second // segment generate (D-12)
	defaultContentTimeout  = 90 * time.Second // content generate with repairs (D-12)
)

// Deps are the collaborators of the handlers. The consumer defines them as plain functions.
type Deps struct {
	Token   string           // bearer token for /api/*. An empty token rejects every request.
	MockLLM bool             // shown in /readyz (D-09)
	Now     func() time.Time // clock for "last N days" (D-06). Nil means time.Now.

	// GenerateTimeout limits one /generate request, with its repair calls. Zero means 60 s.
	GenerateTimeout time.Duration
	// ContentTimeout limits one content generation, with its repair calls. Zero means 90 s.
	ContentTimeout time.Duration

	Generate      func(ctx context.Context, brief string) (segment.Result, error)
	CountAudience func(ctx context.Context, f segment.Fragment) (delivery.Counts, error)
	Ping          func(ctx context.Context) error
	Campaigns     Campaigns
	// Live feeds GET /api/campaigns/{id}/stream (D-09). Nil: no route.
	Live *Broadcaster
	// Metrics serves /metrics. It is open, like /healthz (D-09). Nil: no route.
	Metrics http.Handler
}

// NewRouter returns the api handler with all routes.
func NewRouter(d Deps) http.Handler {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.GenerateTimeout == 0 {
		d.GenerateTimeout = defaultGenerateTimeout
	}
	if d.ContentTimeout == 0 {
		d.ContentTimeout = defaultContentTimeout
	}
	s := &server{d}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /health", healthz) // alias: case.md names /health
	mux.HandleFunc("GET /readyz", s.readyz)
	if d.Metrics != nil {
		mux.Handle("GET /metrics", d.Metrics)
	}
	api := http.NewServeMux()
	api.HandleFunc("POST /api/segments/generate", s.generateSegment)
	api.HandleFunc("POST /api/segments/preview", s.previewSegment)
	api.HandleFunc("POST /api/campaigns", s.createCampaign)
	api.HandleFunc("GET /api/campaigns", s.listCampaigns)
	api.HandleFunc("GET /api/campaigns/{id}", s.getCampaign)
	api.HandleFunc("POST /api/campaigns/{id}/content/generate", s.generateContent)
	api.HandleFunc("PUT /api/campaigns/{id}/content", s.editContent)
	api.HandleFunc("PUT /api/campaigns/{id}/settings", s.saveSettings)
	api.HandleFunc("POST /api/campaigns/{id}/approve", s.approveCampaign)
	api.HandleFunc("POST /api/campaigns/{id}/cancel", s.cancelCampaign)
	if d.Live != nil {
		api.HandleFunc("GET /api/campaigns/{id}/stream", s.streamCampaign)
	}
	mux.Handle("/api/", bearerAuth(d.Token, api))
	return mux
}

type server struct{ Deps }

// healthz is the liveness check (D-09). It does not touch the database.
func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// readyz checks the database and shows the mock LLM flag (D-09).
func (s *server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	status, code := "ok", http.StatusOK
	if err := s.Ping(ctx); err != nil {
		status, code = "database_unavailable", http.StatusServiceUnavailable
	}
	writeJSON(w, code, map[string]any{"status": status, "mock_llm": s.MockLLM})
}
