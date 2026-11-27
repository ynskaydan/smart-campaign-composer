// Package platform holds config, the pgx pool and other shared plumbing (D-11).
package platform

import (
	"errors"
	"fmt"
	"strings"
)

// DevToken is the token that compose uses when APP_TOKEN is not set (D-12). It is public.
const DevToken = "dev-token"

// Config is the api configuration. It comes from the environment.
type Config struct {
	DatabaseURL     string
	AnthropicAPIKey string // empty: the app uses the mock LLM (D-01)
	AnthropicModel  string // raw value. main checks it against the allowlist at startup (D-01)
	AppToken        string // bearer token of the single user
}

// LoadConfig reads the configuration with getenv. A bad value is an error, so the app fails at startup.
func LoadConfig(getenv func(string) string) (Config, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	var cfg Config
	var errs []error

	if cfg.DatabaseURL = get("DATABASE_URL"); cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if cfg.AppToken = get("APP_TOKEN"); cfg.AppToken == "" {
		errs = append(errs, errors.New("APP_TOKEN is required"))
	}
	cfg.AnthropicAPIKey = get("ANTHROPIC_API_KEY")
	cfg.AnthropicModel = get("ANTHROPIC_MODEL")
	return cfg, errors.Join(errs...)
}

// MockLLM reports whether the app runs with the mock LLM (D-09).
func (c Config) MockLLM() bool { return c.AnthropicAPIKey == "" }

// Warnings lists unsafe settings that are allowed but should be seen (D-12).
func (c Config) Warnings() []string {
	var w []string
	if !c.MockLLM() && c.AppToken == DevToken {
		w = append(w, "a real ANTHROPIC_API_KEY is set and APP_TOKEN is the public dev-token: anyone who reaches the API can spend the key. Set APP_TOKEN")
	}
	return w
}

// String hides all secrets. Use it for logs.
func (c Config) String() string {
	return fmt.Sprintf("Config{model=%s mock_llm=%t}", c.AnthropicModel, c.MockLLM())
}
