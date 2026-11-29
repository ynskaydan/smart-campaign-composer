package mockprovider

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Retention is how long the mock keeps a key (D-07). It is longer than the retry budget of 15 minutes (D-08).
const Retention = 24 * time.Hour

const maxBody = 64 << 10

// Server is the mock provider HTTP service.
type Server struct {
	DB     *pgxpool.Pool
	Config Config
	// Fault decides the failure of each request. Nil means Config.Decide (seeded, D-09).
	// A test in process may set it.
	Fault FaultFunc
}

// Handler returns the routes:
//
//	POST /v1/sms, POST /v1/email   the provider contract (D-07)
//	GET  /v1/stats                 counters that prove no double send
//	GET  /healthz                  liveness and database check
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/sms", s.send("sms"))
	mux.HandleFunc("POST /v1/email", s.send("email"))
	mux.HandleFunc("GET /v1/stats", s.stats)
	mux.HandleFunc("GET /healthz", s.healthz)
	return mux
}

func (s *Server) fault(key string, n int) Decision {
	if s.Fault != nil {
		return s.Fault(key, n)
	}
	return s.Config.Decide(key, n)
}

type sendRequest struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
	HTML    string `json:"html"`
}

// valid checks the required fields of the channel. A NUL character is rejected: PostgreSQL text cannot store it.
func (r sendRequest) valid(channel string) bool {
	if r.To == "" || r.Text == "" {
		return false
	}
	if channel == "email" && (r.Subject == "" || r.HTML == "") {
		return false
	}
	for _, f := range []string{r.To, r.Subject, r.Text, r.HTML} {
		if strings.ContainsRune(f, 0) {
			return false
		}
	}
	return true
}

func (s *Server) send(channel string) http.HandlerFunc {
	st := store{s.DB}
	return func(w http.ResponseWriter, r *http.Request) {
		at := time.Now() // arrival time, before any injected delay (D-08)

		key := r.Header.Get("Idempotency-Key")
		var req sendRequest
		if key == "" || len(key) > 255 || json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&req) != nil || !req.valid(channel) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
			return
		}

		ctx := r.Context()
		id, n, err := st.begin(ctx, channel, key, at)
		if err != nil {
			s.fail(w, err)
			return
		}
		// The result is written even when the client has gone.
		finish := func(result string) {
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			if err := st.finish(c, id, result); err != nil {
				slog.Error("mockprovider: finish", "err", err)
			}
		}

		d := s.fault(key, n)
		if d.Kind == Fault429 {
			finish("rate_limited")
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int((s.Config.RetryAfter+time.Second-1)/time.Second))))
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited"})
			return
		}

		select {
		case <-time.After(d.Delay):
		case <-ctx.Done():
			finish("abandoned") // the client timed out. Nothing is stored.
			return
		}

		if d.Kind == Fault5xx {
			finish("server_error")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "server_error"})
			return
		}

		mid, replayed, err := st.put(ctx, key, s.Config.messageID(key), stored{
			Channel: channel, Recipient: req.To, Subject: req.Subject, Text: req.Text, HTML: req.HTML,
		})
		if err != nil {
			s.fail(w, err)
			return
		}
		result := "accepted"
		if replayed {
			result = "replayed"
		}
		if d.Kind == FaultLost {
			// The message is stored. The response is lost: the server drops the connection (D-07).
			finish("lost")
			panic(http.ErrAbortHandler)
		}
		finish(result)
		if replayed {
			w.Header().Set("Idempotent-Replayed", "true")
			writeJSON(w, http.StatusOK, map[string]string{"message_id": mid})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"message_id": mid})
	}
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	out, err := store{s.DB}.stats(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.DB.Ping(ctx); err != nil {
		http.Error(w, "database_unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}

// fail answers 500. The detail goes to the log. The client retries with the same key (D-07).
func (s *Server) fail(w http.ResponseWriter, err error) {
	slog.Error("mockprovider: request failed", "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
