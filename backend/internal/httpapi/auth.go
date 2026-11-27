package httpapi

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// bearerAuth guards a handler with one static token. An empty token rejects everything.
// The compare takes the same time for every wrong token of the same length.
func bearerAuth(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, got, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		valid := ok && strings.EqualFold(scheme, "Bearer") && token != "" &&
			subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
		if !valid {
			w.Header().Set("WWW-Authenticate", `Bearer`)
			writeError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		next.ServeHTTP(w, r)
	})
}
