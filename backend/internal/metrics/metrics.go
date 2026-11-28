// Package metrics holds the Prometheus metrics (D-09). There is no campaign_id label: it has unbounded
// cardinality. Per-campaign data goes through SSE.
package metrics

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics owns its own registry, so tests and processes do not share state.
// It implements delivery.Recorder.
type Metrics struct {
	reg        *prometheus.Registry
	deliveries *prometheus.CounterVec
	requests   *prometheus.CounterVec
	latency    *prometheus.HistogramVec
	leader     *prometheus.GaugeVec
}

// New returns a registry with the Go and process collectors and the delivery metrics.
func New() *Metrics {
	m := &Metrics{
		reg: prometheus.NewRegistry(),
		deliveries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "deliveries_total",
			Help: "Delivery results. Counted only when the fenced update changed one row (D-02). result: sent, retry, failed, skipped.",
		}, []string{"channel", "result"}),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "provider_requests_total",
			Help: "HTTP requests to the provider, counted when the request was made. A stale worker's request counts too. class: sent, retry, rate_limited, permanent.",
		}, []string{"channel", "class"}),
		latency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "provider_request_duration_seconds",
			Help:    "Duration of requests to the provider.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
		}, []string{"channel"}),
		leader: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "dispatcher_leader",
			Help: "1 when this process holds the dispatcher lock of the channel (D-08).",
		}, []string{"channel"}),
	}
	m.reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.deliveries, m.requests, m.latency, m.leader)
	return m
}

// Handler serves the exposition format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{})
}

// Delivered counts one delivery result.
func (m *Metrics) Delivered(channel, result string) {
	m.deliveries.WithLabelValues(channel, result).Inc()
}

// Request records one provider request: the class counter and the duration.
// It is not tied to the fenced update of the row (D-09).
func (m *Metrics) Request(channel, class string, d time.Duration) {
	m.requests.WithLabelValues(channel, class).Inc()
	m.latency.WithLabelValues(channel).Observe(d.Seconds())
}

// Leader sets the leader gauge of a channel.
func (m *Metrics) Leader(channel string, on bool) {
	v := 0.0
	if on {
		v = 1
	}
	m.leader.WithLabelValues(channel).Set(v)
}
