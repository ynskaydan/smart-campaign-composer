package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// /metrics is open like /healthz (D-09, D-12). It carries no campaign data.
func TestMetricsRouteIsOpen(t *testing.T) {
	d := testDeps()
	d.Metrics = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("up 1\n")) })
	rec := httptest.NewRecorder()
	NewRouter(d).ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil)) // no token
	if rec.Code != 200 || rec.Body.String() != "up 1\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
}

func TestMetricsRouteAbsentWithoutHandler(t *testing.T) {
	rec := httptest.NewRecorder()
	NewRouter(testDeps()).ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != 404 {
		t.Fatalf("code %d, want 404", rec.Code)
	}
}
