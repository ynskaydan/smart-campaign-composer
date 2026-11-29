// Package mockprovider is the mock SMS and email provider (D-07, D-09, D-11).
// It has its own database. It follows the provider contract in package provider.
// No app package imports it. The app calls it over HTTP. Tests may start it in process.
package mockprovider

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Config is the mock provider configuration. It comes from the environment.
type Config struct {
	DatabaseURL string
	Seed        uint64        // fault injection seed (D-09)
	Rate5xx     float64       // share of requests that get 503
	Rate429     float64       // share of requests that get 429
	RateLost    float64       // share of requests where the message is stored and the response is lost
	DelayMin    time.Duration // injected delay, lower bound
	DelayMax    time.Duration // injected delay, upper bound
	RetryAfter  time.Duration // Retry-After of a 429
}

// DefaultConfig has visible but rare faults. A 429 pauses the whole channel (D-08), so its rate is low.
func DefaultConfig() Config {
	return Config{
		Seed:       1,
		Rate5xx:    0.05,
		Rate429:    0.002,
		RateLost:   0.01,
		DelayMin:   50 * time.Millisecond,
		DelayMax:   300 * time.Millisecond,
		RetryAfter: time.Second,
	}
}

// LoadConfig reads the configuration with getenv. A bad value is an error, so the service fails at startup.
func LoadConfig(getenv func(string) string) (Config, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	cfg := DefaultConfig()
	var errs []error

	if cfg.DatabaseURL = get("DATABASE_URL"); cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if v := get("MOCK_SEED"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			errs = append(errs, errors.New("MOCK_SEED must be a non-negative integer"))
		} else {
			cfg.Seed = n
		}
	}
	rate := func(name string, dst *float64) {
		v := get(name)
		if v == "" {
			return
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || !(f >= 0 && f <= 1) { // the negated form also rejects NaN
			errs = append(errs, fmt.Errorf("%s must be a number from 0 to 1", name))
			return
		}
		*dst = f
	}
	rate("MOCK_RATE_5XX", &cfg.Rate5xx)
	rate("MOCK_RATE_429", &cfg.Rate429)
	rate("MOCK_RATE_LOST", &cfg.RateLost)
	dur := func(name string, dst *time.Duration) {
		v := get(name)
		if v == "" {
			return
		}
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			errs = append(errs, fmt.Errorf("%s must be a duration of 0 or more, for example 250ms", name))
			return
		}
		*dst = d
	}
	dur("MOCK_DELAY_MIN", &cfg.DelayMin)
	dur("MOCK_DELAY_MAX", &cfg.DelayMax)
	dur("MOCK_RETRY_AFTER", &cfg.RetryAfter)

	if cfg.Rate5xx+cfg.Rate429+cfg.RateLost > 1 {
		errs = append(errs, errors.New("the sum of the MOCK_RATE_* values must not exceed 1"))
	}
	if cfg.DelayMin > cfg.DelayMax {
		errs = append(errs, errors.New("MOCK_DELAY_MIN must not exceed MOCK_DELAY_MAX"))
	}
	return cfg, errors.Join(errs...)
}

// String hides the database URL. Use it for logs.
func (c Config) String() string {
	return fmt.Sprintf("mockprovider.Config{seed=%d 5xx=%g 429=%g lost=%g delay=%s..%s retry_after=%s}",
		c.Seed, c.Rate5xx, c.Rate429, c.RateLost, c.DelayMin, c.DelayMax, c.RetryAfter)
}
