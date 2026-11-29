// Package provider is the HTTP client of the SMS and email provider (D-07, D-08, D-11).
// It implements delivery.Sender. The contract:
//
//	POST /v1/sms    {"to","text"}
//	POST /v1/email  {"to","subject","text","html"}
//	Header Idempotency-Key: c{campaign_id}:u{user_id}:{channel}
//	200/202 {"message_id"}                       sent
//	200 + Idempotent-Replayed: true              sent (the message was delivered before)
//	429 + Retry-After (seconds or HTTP date)     the whole channel pauses
//	5xx, timeout, connection error               retry with the same key
//	other 4xx                                    permanent failure
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

const (
	defaultTimeout = 5 * time.Second // D-02
	maxRetryAfter  = 5 * time.Minute // D-08
	maxBody        = 64 << 10
	maxMessageID   = 255 // runes. The id is stored in the database.
)

// Client sends messages to the provider.
type Client struct {
	BaseURL string
	Timeout time.Duration    // zero means 5 s
	Now     func() time.Time // for Retry-After dates. Nil means time.Now.

	once sync.Once
	http *http.Client
}

var _ delivery.Sender = (*Client)(nil)

func (c *Client) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return defaultTimeout
}

func (c *Client) client() *http.Client {
	c.once.Do(func() {
		c.http = &http.Client{
			Timeout: c.timeout(),
			// A redirect is not an answer of the provider. Do not follow it. It is a permanent failure.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	})
	return c.http
}

// Send makes one request. It never returns an error: every failure is an Outcome (see delivery.Sender).
func (c *Client) Send(ctx context.Context, m delivery.Message) delivery.Outcome {
	var path string
	var body map[string]string
	switch m.Channel {
	case delivery.SMS:
		path, body = "/v1/sms", map[string]string{"to": m.To, "text": m.Text}
	case delivery.Email:
		path, body = "/v1/email", map[string]string{"to": m.To, "subject": m.Subject, "text": m.Text, "html": m.HTML}
	default:
		return delivery.Outcome{Kind: delivery.Permanent, Err: fmt.Errorf("%w %q", delivery.ErrUnknownChannel, m.Channel).Error()}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return delivery.Outcome{Kind: delivery.Permanent, Err: "encode request: " + err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+path, bytes.NewReader(b))
	if err != nil {
		return delivery.Outcome{Kind: delivery.Permanent, Err: "build request: " + err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", m.Key)

	resp, err := c.client().Do(req)
	if err != nil {
		// Timeout, refused connection, cancelled context. The message may be delivered: retry with the same key (D-07).
		return delivery.Outcome{Kind: delivery.Retry, Err: "request failed: " + err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	status := resp.StatusCode

	switch {
	case status >= 200 && status < 300:
		var out struct {
			MessageID string `json:"message_id"`
		}
		if err != nil || json.Unmarshal(raw, &out) != nil || out.MessageID == "" {
			// The message may be delivered, but we have no id. Ambiguous: retry. The provider replays by key.
			return delivery.Outcome{Kind: delivery.Retry, Err: fmt.Sprintf("http %d without a message_id", status)}
		}
		return delivery.Outcome{Kind: delivery.Sent, MessageID: cut(out.MessageID, maxMessageID),
			Replayed: resp.Header.Get("Idempotent-Replayed") == "true"}
	case status == http.StatusTooManyRequests:
		return delivery.Outcome{Kind: delivery.RateLimited, Err: "http 429",
			RetryAfter: ParseRetryAfter(resp.Header.Get("Retry-After"), c.now())}
	case status >= 500:
		return delivery.Outcome{Kind: delivery.Retry, Err: "http " + strconv.Itoa(status)}
	default:
		return delivery.Outcome{Kind: delivery.Permanent, Err: "http " + strconv.Itoa(status)}
	}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// ParseRetryAfter reads the Retry-After header: seconds or an HTTP date. The result is capped at 5 minutes (D-08).
// A missing or bad value gives 1 second. A date in the past gives 0.
func ParseRetryAfter(h string, now time.Time) time.Duration {
	h = strings.TrimSpace(h)
	if n, err := strconv.ParseInt(h, 10, 64); err == nil {
		if n < 0 {
			return time.Second
		}
		return time.Duration(min(n, int64(maxRetryAfter/time.Second))) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil {
		return min(max(t.Sub(now), 0), maxRetryAfter)
	}
	return time.Second
}

// cut keeps the first n runes of s.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
