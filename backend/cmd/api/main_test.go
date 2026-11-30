package main

import (
	"strings"
	"testing"
)

// A model outside the allowlist stops the api at startup (D-01). main exits with status 1 when run returns an error.
// The database address cannot be reached. The check must fail before any connection is tried.
func TestRunFailsOnModelOutsideAllowlist(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x:x@127.0.0.1:1/none?sslmode=disable")
	t.Setenv("APP_TOKEN", "t")
	t.Setenv("ANTHROPIC_API_KEY", "")
	for _, model := range []string{"claude-3-opus", "gpt-4", "claude-sonnet-5", "CLAUDE-SONNET-5-5"} {
		t.Setenv("ANTHROPIC_MODEL", model)
		err := run()
		if err == nil {
			t.Fatalf("model %q: run returned nil", model)
		}
		if !strings.Contains(err.Error(), "ANTHROPIC_MODEL") || !strings.Contains(err.Error(), "not allowed") {
			t.Fatalf("model %q: err = %v, want the allowlist error", model, err)
		}
	}
}
