package metrics

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func scrape(t *testing.T, m *Metrics) string {
	t.Helper()
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != 200 {
		t.Fatalf("code %d", rec.Code)
	}
	return rec.Body.String()
}

func TestDeliveredCounter(t *testing.T) {
	m := New()
	m.Delivered("sms", "sent")
	m.Delivered("sms", "sent")
	m.Delivered("email", "failed")
	out := scrape(t, m)
	for _, want := range []string{
		`deliveries_total{channel="sms",result="sent"} 2`,
		`deliveries_total{channel="email",result="failed"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// D-09: a campaign_id label gives unbounded cardinality.
func TestNoCampaignIDLabel(t *testing.T) {
	m := New()
	m.Delivered("sms", "sent")
	m.Request("sms", "sent", 10*time.Millisecond)
	m.Leader("sms", true)
	if out := scrape(t, m); strings.Contains(out, "campaign_id") {
		t.Fatalf("a metric has a campaign_id label:\n%s", out)
	}
}

func TestLeaderGaugeAndRequestHistogram(t *testing.T) {
	m := New()
	m.Leader("sms", true)
	m.Leader("email", true)
	m.Leader("email", false)
	m.Request("sms", "sent", 20*time.Millisecond)
	out := scrape(t, m)
	for _, want := range []string{
		`dispatcher_leader{channel="sms"} 1`,
		`dispatcher_leader{channel="email"} 0`,
		`provider_request_duration_seconds_count{channel="sms"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// Two instances of Metrics do not share state. A test never sees the counters of another test.
func TestMetricsAreIsolated(t *testing.T) {
	a, b := New(), New()
	a.Delivered("sms", "sent")
	if strings.Contains(scrape(t, b), `result="sent"`) {
		t.Fatal("registries share state")
	}
}

// D-09: provider_requests_total counts HTTP requests by class. deliveries_total counts outcomes.
// A request is counted when it was made, also when the result is dropped because the lease was lost.
func TestProviderRequestsCounter(t *testing.T) {
	m := New()
	m.Request("sms", "sent", time.Millisecond)
	m.Request("sms", "sent", time.Millisecond)
	m.Request("sms", "rate_limited", time.Millisecond)
	m.Request("email", "retry", time.Millisecond)
	out := scrape(t, m)
	for _, want := range []string{
		`provider_requests_total{channel="sms",class="sent"} 2`,
		`provider_requests_total{channel="sms",class="rate_limited"} 1`,
		`provider_requests_total{channel="email",class="retry"} 1`,
		`provider_request_duration_seconds_count{channel="sms"} 3`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "deliveries_total{") {
		t.Fatal("a request changed the delivery outcome counter")
	}
}
