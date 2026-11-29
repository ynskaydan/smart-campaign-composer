package delivery

import (
	"context"
	"time"
)

// Message is one request to the provider. The consumer (delivery) defines it. provider.Client implements Sender (D-11).
type Message struct {
	Channel Channel
	To      string // phone_e164 for SMS, email_norm for email
	Subject string // email only
	Text    string // SMS text, or the plain-text part of an email
	HTML    string // email only
	Key     string // idempotency key c{campaign_id}:u{user_id}:{channel}. It never changes between retries (D-07).
}

// OutcomeKind is the class of a provider answer (D-07, D-08).
type OutcomeKind int

const (
	// Sent: 2xx with a message id. An idempotent replay is also Sent.
	Sent OutcomeKind = iota + 1
	// Retry: 5xx, timeout, connection error, or an ambiguous 2xx. The retry uses the same key.
	Retry
	// RateLimited: 429. The whole channel pauses until RetryAfter.
	RateLimited
	// Permanent: any other 4xx. No retry.
	Permanent
)

func (k OutcomeKind) String() string {
	switch k {
	case Sent:
		return "sent"
	case Retry:
		return "retry"
	case RateLimited:
		return "rate_limited"
	case Permanent:
		return "permanent"
	}
	return "unknown"
}

// Outcome is the result of one send.
type Outcome struct {
	Kind       OutcomeKind
	MessageID  string
	Replayed   bool          // Idempotent-Replayed: true
	RetryAfter time.Duration // RateLimited only
	Err        string        // short text for last_error. Empty when Kind is Sent.
}

// Sender sends one message. It never returns an error: every failure is an Outcome.
// A cancelled context gives Kind Retry. The worker does not record that result.
type Sender interface {
	Send(ctx context.Context, m Message) Outcome
}

// Delivery results. They are the "result" label of deliveries_total (D-09).
const (
	ResultSent    = "sent"
	ResultRetry   = "retry"
	ResultFailed  = "failed"
	ResultSkipped = "skipped"
)

// Recorder receives the observations of the worker. It is implemented by internal/metrics (D-09).
//
//   - Delivered counts the outcome of a row. The worker calls it only when a fenced update changed 1 row (D-02).
//   - Request counts an HTTP request to the provider. The worker calls it right after the request, whatever
//     happens to the row later: a stale worker did make its request. class is the Outcome kind:
//     sent, retry, rate_limited, permanent.
type Recorder interface {
	Delivered(channel, result string) // result: one of the Result constants
	Request(channel, class string, d time.Duration)
	Leader(channel string, on bool)
}

// NopRecorder ignores everything.
type NopRecorder struct{}

func (NopRecorder) Delivered(string, string)              {}
func (NopRecorder) Request(string, string, time.Duration) {}
func (NopRecorder) Leader(string, bool)                   {}
