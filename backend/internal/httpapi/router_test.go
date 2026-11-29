package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// /health is an alias of /healthz. case.md names /health. Both are open (D-12).
func TestHealthz(t *testing.T) {
	for _, path := range []string{"/healthz", "/health"} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, path, nil) // no Authorization header

			NewRouter(testDeps()).ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if got := rec.Body.String(); got != "ok" {
				t.Fatalf("body = %q, want %q", got, "ok")
			}
		})
	}
}
