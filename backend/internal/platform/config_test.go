package platform

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadConfig(t *testing.T) {
	base := map[string]string{"DATABASE_URL": "postgres://x", "APP_TOKEN": "tok"}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	tests := []struct {
		name      string
		env       map[string]string
		wantErr   string
		wantMock  bool
		wantModel string
	}{
		{"no key: mock", with(), "", true, ""},
		{"key and model", with("ANTHROPIC_API_KEY", "k", "ANTHROPIC_MODEL", " claude-opus-5-5 "), "", false, "claude-opus-5-5"},
		{"blank key is no key", with("ANTHROPIC_API_KEY", "  "), "", true, ""},
		{"missing database url", map[string]string{"APP_TOKEN": "tok"}, "DATABASE_URL", false, ""},
		{"missing app token", map[string]string{"DATABASE_URL": "postgres://x"}, "APP_TOKEN", false, ""},
		{"blank app token", with("APP_TOKEN", "   "), "APP_TOKEN", false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := LoadConfig(env(tc.env))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error with %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			// The model allowlist is checked at startup by the llm package (D-01), not here.
			if cfg.MockLLM() != tc.wantMock || cfg.AnthropicModel != tc.wantModel {
				t.Fatalf("mock=%v model=%q", cfg.MockLLM(), cfg.AnthropicModel)
			}
			if cfg.DatabaseURL != "postgres://x" || cfg.AppToken != "tok" {
				t.Fatalf("cfg = %+v", cfg)
			}
		})
	}
}

func TestConfigWarnings(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want int
	}{
		{"real key with the dev token", Config{AnthropicAPIKey: "k", AppToken: DevToken}, 1},
		{"mock llm with the dev token", Config{AppToken: DevToken}, 0},
		{"real key with another token", Config{AnthropicAPIKey: "k", AppToken: "s3cret"}, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := tc.cfg.Warnings()
			if len(w) != tc.want {
				t.Fatalf("warnings = %v, want %d", w, tc.want)
			}
			if tc.want == 1 && !strings.Contains(w[0], "APP_TOKEN") {
				t.Fatalf("warning does not name APP_TOKEN: %q", w[0])
			}
		})
	}
}

func TestConfigStringHidesSecrets(t *testing.T) {
	cfg := Config{DatabaseURL: "postgres://user:pw@h/db", AnthropicAPIKey: "sk-secret", AppToken: "tok-secret"} //nolint:gosec // Fake values. The test checks that String() hides them.
	s := cfg.String()
	for _, secret := range []string{"pw", "sk-secret", "tok-secret"} {
		if strings.Contains(s, secret) {
			t.Fatalf("String() leaks %q: %s", secret, s)
		}
	}
}
