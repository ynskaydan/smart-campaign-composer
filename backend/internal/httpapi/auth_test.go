package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthTable(t *testing.T) {
	h := NewRouter(testDeps())
	tests := []struct {
		name       string
		method     string
		path       string
		header     string
		wantStatus int  // checked when the request must not pass
		passes     bool // the request reaches the handler: any status except 401, no 5xx
	}{
		{name: "no header", method: "POST", path: "/api/segments/preview", wantStatus: http.StatusUnauthorized},
		{name: "wrong scheme", method: "POST", path: "/api/segments/preview", header: "Basic tok", wantStatus: http.StatusUnauthorized},
		{name: "wrong token", method: "POST", path: "/api/segments/preview", header: "Bearer nope", wantStatus: http.StatusUnauthorized},
		{name: "prefix of token", method: "POST", path: "/api/segments/preview", header: "Bearer to", wantStatus: http.StatusUnauthorized},
		{name: "token with suffix", method: "POST", path: "/api/segments/preview", header: "Bearer tok2", wantStatus: http.StatusUnauthorized},
		{name: "generate needs a token too", method: "POST", path: "/api/segments/generate", wantStatus: http.StatusUnauthorized},
		{name: "list needs a token", method: "GET", path: "/api/campaigns", wantStatus: http.StatusUnauthorized},
		{name: "unknown api path without token", method: "GET", path: "/api/nothing", wantStatus: http.StatusUnauthorized},
		{name: "right token", method: "POST", path: "/api/segments/preview", header: "Bearer tok", passes: true},
		{name: "scheme is case-insensitive", method: "POST", path: "/api/segments/preview", header: "bearer tok", passes: true},
		{name: "healthz is open", method: "GET", path: "/healthz", wantStatus: http.StatusOK},
		{name: "readyz is open", method: "GET", path: "/readyz", wantStatus: http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			h.ServeHTTP(rec, req)
			if tc.passes {
				// The empty body gives a 4xx from the handler. It is not a 401 and not a 5xx.
				if rec.Code == http.StatusUnauthorized || rec.Code >= 500 {
					t.Fatalf("status = %d, want an answer from the handler", rec.Code)
				}
				return
			}
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
		})
	}
}

func TestEmptyTokenConfigFailsClosed(t *testing.T) {
	d := testDeps()
	d.Token = ""
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/segments/preview", nil)
	req.Header.Set("Authorization", "Bearer ")
	NewRouter(d).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
