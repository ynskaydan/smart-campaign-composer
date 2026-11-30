package platform

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	defaultPoolSize    = 32
	maxPoolSize        = 512
	defaultMetricsAddr = ":8082"
	defaultReapLimit   = 5
	maxReapLimit       = 1000
)

// WorkerConfig is the worker configuration. It comes from the environment.
type WorkerConfig struct {
	DatabaseURL string
	ProviderURL string // base URL of the SMS and email provider, without a trailing slash
	PoolSize    int    // sender goroutines per channel
	MetricsAddr string // listen address of /metrics and /healthz
	ReapLimit   int    // reaper releases per row before the row fails (D-02)
}

// LoadWorkerConfig reads the configuration with getenv. A bad value is an error, so the worker fails at startup.
func LoadWorkerConfig(getenv func(string) string) (WorkerConfig, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	cfg := WorkerConfig{PoolSize: defaultPoolSize, MetricsAddr: defaultMetricsAddr, ReapLimit: defaultReapLimit}
	var errs []error

	if cfg.DatabaseURL = get("DATABASE_URL"); cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	raw := get("PROVIDER_URL")
	switch u, err := url.Parse(raw); {
	case raw == "":
		errs = append(errs, errors.New("PROVIDER_URL is required"))
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		errs = append(errs, errors.New("PROVIDER_URL must be an http or https URL with a host"))
	default:
		cfg.ProviderURL = strings.TrimRight(raw, "/")
	}
	if v := get("WORKER_POOL_SIZE"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxPoolSize {
			errs = append(errs, fmt.Errorf("WORKER_POOL_SIZE must be a number from 1 to %d", maxPoolSize))
		} else {
			cfg.PoolSize = n
		}
	}
	if v := get("REAP_LIMIT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxReapLimit {
			errs = append(errs, fmt.Errorf("REAP_LIMIT must be a number from 1 to %d", maxReapLimit))
		} else {
			cfg.ReapLimit = n
		}
	}
	if v := get("WORKER_METRICS_ADDR"); v != "" {
		cfg.MetricsAddr = v
	}
	return cfg, errors.Join(errs...)
}

// String hides the database URL. Use it for logs.
func (c WorkerConfig) String() string {
	return fmt.Sprintf("WorkerConfig{provider=%s pool=%d reap_limit=%d metrics=%s}", c.ProviderURL, c.PoolSize, c.ReapLimit, c.MetricsAddr)
}
