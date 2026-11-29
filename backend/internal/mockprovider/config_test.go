package mockprovider

import (
	"strings"
	"testing"
	"time"
)

func TestLoadConfig(t *testing.T) {
	env := func(kv ...string) func(string) string {
		m := map[string]string{"DATABASE_URL": "postgres://x"}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	tests := []struct {
		name    string
		get     func(string) string
		wantErr string // substring. Empty means no error.
		check   func(t *testing.T, c Config)
	}{
		{"defaults", env(), "", func(t *testing.T, c Config) {
			if c != func() Config { d := DefaultConfig(); d.DatabaseURL = "postgres://x"; return d }() {
				t.Fatalf("config = %+v", c)
			}
		}},
		{"explicit", env("MOCK_SEED", "42", "MOCK_RATE_5XX", "0.5", "MOCK_RATE_429", "0", "MOCK_RATE_LOST", "0.25",
			"MOCK_DELAY_MIN", "1s", "MOCK_DELAY_MAX", "2s", "MOCK_RETRY_AFTER", "3s"), "", func(t *testing.T, c Config) {
			if c.Seed != 42 || c.Rate5xx != 0.5 || c.Rate429 != 0 || c.RateLost != 0.25 ||
				c.DelayMin != time.Second || c.DelayMax != 2*time.Second || c.RetryAfter != 3*time.Second {
				t.Fatalf("config = %+v", c)
			}
		}},
		{"no database", func(string) string { return "" }, "DATABASE_URL", nil},
		{"seed not a number", env("MOCK_SEED", "x"), "MOCK_SEED", nil},
		{"seed negative", env("MOCK_SEED", "-1"), "MOCK_SEED", nil},
		{"rate above 1", env("MOCK_RATE_5XX", "1.5"), "MOCK_RATE_5XX", nil},
		{"rate negative", env("MOCK_RATE_429", "-0.1"), "MOCK_RATE_429", nil},
		{"rate NaN", env("MOCK_RATE_LOST", "NaN"), "MOCK_RATE_LOST", nil},
		{"rate not a number", env("MOCK_RATE_LOST", "often"), "MOCK_RATE_LOST", nil},
		{"rates sum above 1", env("MOCK_RATE_5XX", "0.6", "MOCK_RATE_429", "0.3", "MOCK_RATE_LOST", "0.2"), "must not exceed 1", nil},
		{"delay bad", env("MOCK_DELAY_MIN", "fast"), "MOCK_DELAY_MIN", nil},
		{"delay negative", env("MOCK_DELAY_MAX", "-1s"), "MOCK_DELAY_MAX", nil},
		{"delay min above max", env("MOCK_DELAY_MIN", "2s", "MOCK_DELAY_MAX", "1s"), "MOCK_DELAY_MIN must not exceed", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := LoadConfig(tc.get)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, c)
		})
	}
}

func TestConfigStringHidesDatabaseURL(t *testing.T) {
	c := DefaultConfig()
	c.DatabaseURL = "postgres://user:secret@h/db" //nolint:gosec // Fake value. The test checks that String() hides it.
	if s := c.String(); strings.Contains(s, "secret") || strings.Contains(s, "postgres://") {
		t.Fatalf("String() = %q", s)
	}
}
