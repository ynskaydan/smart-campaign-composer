package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

var fixedNow = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

// captured is the last request that the fake provider received.
type captured struct {
	method, path, key, ctype string
	body                     map[string]any
}

// fake answers every request with the given status, headers and body. It records the request.
func fake(t *testing.T, status int, hdr map[string]string, body string) (*Client, *captured) {
	t.Helper()
	got := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method, got.path, got.key, got.ctype = r.Method, r.URL.Path, r.Header.Get("Idempotency-Key"), r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got.body)
		for k, v := range hdr {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, Now: func() time.Time { return fixedNow }}, got
}

var sms = delivery.Message{Channel: delivery.SMS, To: "+905321234567", Text: "Merhaba Ayşe", Key: "c42:u1001:sms"}

func TestSendRequestShape(t *testing.T) {
	c, got := fake(t, 200, nil, `{"message_id":"m1"}`)
	if out := c.Send(context.Background(), sms); out.Kind != delivery.Sent {
		t.Fatalf("outcome = %+v", out)
	}
	if got.method != "POST" || got.path != "/v1/sms" || got.key != "c42:u1001:sms" || got.ctype != "application/json" {
		t.Fatalf("request = %+v", got)
	}
	if got.body["to"] != "+905321234567" || got.body["text"] != "Merhaba Ayşe" || len(got.body) != 2 {
		t.Fatalf("sms body = %v", got.body)
	}

	c, got = fake(t, 200, nil, `{"message_id":"m2"}`)
	em := delivery.Message{Channel: delivery.Email, To: "a@example.com", Subject: "Konu", Text: "düz", HTML: "<p>düz</p>", Key: "c42:u1001:email"}
	if out := c.Send(context.Background(), em); out.Kind != delivery.Sent {
		t.Fatalf("outcome = %+v", out)
	}
	if got.path != "/v1/email" || got.key != "c42:u1001:email" {
		t.Fatalf("request = %+v", got)
	}
	// The email carries both parts (owner decision).
	want := map[string]any{"to": "a@example.com", "subject": "Konu", "text": "düz", "html": "<p>düz</p>"}
	if len(got.body) != len(want) {
		t.Fatalf("email body = %v", got.body)
	}
	for k, v := range want {
		if got.body[k] != v {
			t.Fatalf("email body[%s] = %v, want %v", k, got.body[k], v)
		}
	}
}

func TestSendStatusClasses(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		hdr        map[string]string
		body       string
		want       delivery.OutcomeKind
		wantID     string
		wantReplay bool
		wantAfter  time.Duration
	}{
		{"200 sent", 200, nil, `{"message_id":"m1"}`, delivery.Sent, "m1", false, 0},
		{"202 sent", 202, nil, `{"message_id":"m1"}`, delivery.Sent, "m1", false, 0},
		{"replay is sent", 200, map[string]string{"Idempotent-Replayed": "true"}, `{"message_id":"m0"}`, delivery.Sent, "m0", true, 0},
		{"200 without message_id is ambiguous", 200, nil, `{}`, delivery.Retry, "", false, 0},
		{"200 with broken body is ambiguous", 200, nil, `not json`, delivery.Retry, "", false, 0},
		{"500 retry", 500, nil, ``, delivery.Retry, "", false, 0},
		{"503 retry", 503, nil, ``, delivery.Retry, "", false, 0},
		{"429 with seconds", 429, map[string]string{"Retry-After": "3"}, ``, delivery.RateLimited, "", false, 3 * time.Second},
		{"429 without header", 429, nil, ``, delivery.RateLimited, "", false, time.Second},
		{"400 permanent", 400, nil, ``, delivery.Permanent, "", false, 0},
		{"404 permanent", 404, nil, ``, delivery.Permanent, "", false, 0},
		{"409 permanent", 409, nil, ``, delivery.Permanent, "", false, 0},
		{"422 permanent", 422, nil, ``, delivery.Permanent, "", false, 0},
		{"redirect is permanent", 302, map[string]string{"Location": "http://elsewhere.invalid/"}, ``, delivery.Permanent, "", false, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := fake(t, tc.status, tc.hdr, tc.body)
			out := c.Send(context.Background(), sms)
			if out.Kind != tc.want || out.MessageID != tc.wantID || out.Replayed != tc.wantReplay || out.RetryAfter != tc.wantAfter {
				t.Fatalf("outcome = %+v, want kind %v id %q replay %v after %v", out, tc.want, tc.wantID, tc.wantReplay, tc.wantAfter)
			}
			if tc.want != delivery.Sent && out.Err == "" {
				t.Fatal("a failed outcome needs an error text for last_error")
			}
		})
	}
}

func TestParseRetryAfter(t *testing.T) {
	date := func(d time.Duration) string { return fixedNow.Add(d).UTC().Format(http.TimeFormat) }
	tests := []struct {
		name string
		h    string
		want time.Duration
	}{
		{"seconds", "7", 7 * time.Second},
		{"zero seconds", "0", 0},
		{"spaces", " 5 ", 5 * time.Second},
		{"http date", date(10 * time.Second), 10 * time.Second},
		{"http date in the past", date(-time.Minute), 0},
		{"cap for seconds", "9999", 5 * time.Minute},
		{"cap for a date", date(time.Hour), 5 * time.Minute},
		{"missing", "", time.Second},
		{"garbage", "soon", time.Second},
		{"negative seconds", "-5", time.Second},
		{"float", "1.5", time.Second},
		{"overflow", "99999999999999999999", time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseRetryAfter(tc.h, fixedNow); got != tc.want {
				t.Fatalf("ParseRetryAfter(%q) = %v, want %v", tc.h, got, tc.want)
			}
		})
	}
}

// A timeout is ambiguous: the message may be delivered. The worker retries with the same key (D-07).
func TestSendTimeoutAndConnectionErrorRetry(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(func() { close(release); srv.Close() })
	c := &Client{BaseURL: srv.URL, Timeout: 50 * time.Millisecond}
	start := time.Now()
	out := c.Send(context.Background(), sms)
	if out.Kind != delivery.Retry || out.Err == "" || time.Since(start) > 2*time.Second {
		t.Fatalf("timeout: %+v after %v", out, time.Since(start))
	}

	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close() // nothing listens now
	if out := (&Client{BaseURL: url}).Send(context.Background(), sms); out.Kind != delivery.Retry {
		t.Fatalf("connection refused: %+v", out)
	}
}

// The default timeout is 5 s (D-02). A cancelled context is also a retry. The worker does not record it.
func TestSendDefaultsAndCancel(t *testing.T) {
	if (&Client{}).timeout() != 5*time.Second {
		t.Fatalf("default timeout = %v", (&Client{}).timeout())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, _ := fake(t, 200, nil, `{"message_id":"m"}`)
	if out := c.Send(ctx, sms); out.Kind != delivery.Retry {
		t.Fatalf("cancelled context: %+v", out)
	}
}

func TestSendUnknownChannelIsPermanent(t *testing.T) {
	c, got := fake(t, 200, nil, `{"message_id":"m"}`)
	out := c.Send(context.Background(), delivery.Message{Channel: "push", To: "x", Key: "k"})
	if out.Kind != delivery.Permanent || got.path != "" {
		t.Fatalf("outcome = %+v, request path %q", out, got.path)
	}
}

// Note g of the review: the provider id is stored in the database. A very long id is cut. The message is sent.
func TestSendCutsLongMessageID(t *testing.T) {
	long := strings.Repeat("a", 10_000)
	c, _ := fake(t, 200, nil, `{"message_id":"`+long+`"}`)
	out := c.Send(context.Background(), sms)
	if out.Kind != delivery.Sent || len(out.MessageID) != 255 {
		t.Fatalf("kind %v, id length %d, want Sent and 255", out.Kind, len(out.MessageID))
	}
	// A multi-byte id is cut on a character border.
	c, _ = fake(t, 200, nil, `{"message_id":"`+strings.Repeat("ş", 300)+`"}`)
	out = c.Send(context.Background(), sms)
	if !utf8.ValidString(out.MessageID) || utf8.RuneCountInString(out.MessageID) != 255 {
		t.Fatalf("id = %d runes, valid %v", utf8.RuneCountInString(out.MessageID), utf8.ValidString(out.MessageID))
	}
}
