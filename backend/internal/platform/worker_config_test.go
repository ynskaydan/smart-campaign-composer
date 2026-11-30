package platform

import (
	"strings"
	"testing"
)

func TestLoadWorkerConfig(t *testing.T) {
	base := map[string]string{"DATABASE_URL": "postgres://x", "PROVIDER_URL": "http://mockprovider:8081"}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			if kv[i+1] == "-" {
				delete(m, kv[i])
				continue
			}
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	tests := []struct {
		name         string
		env          map[string]string
		wantErr      string
		wantProvider string
		wantPool     int
		wantMetrics  string
	}{
		{"defaults", with(), "", "http://mockprovider:8081", 32, ":8082"},
		{"trailing slash is removed", with("PROVIDER_URL", " http://p:8081/ "), "", "http://p:8081", 32, ":8082"},
		{"explicit values", with("WORKER_POOL_SIZE", "8", "WORKER_METRICS_ADDR", ":9100"), "", "http://mockprovider:8081", 8, ":9100"},
		{"missing database url", with("DATABASE_URL", "-"), "DATABASE_URL", "", 0, ""},
		{"missing provider url", with("PROVIDER_URL", "-"), "PROVIDER_URL", "", 0, ""},
		{"provider url needs http or https", with("PROVIDER_URL", "ftp://p"), "PROVIDER_URL", "", 0, ""},
		{"provider url needs a host", with("PROVIDER_URL", "http://"), "PROVIDER_URL", "", 0, ""},
		{"pool size not a number", with("WORKER_POOL_SIZE", "many"), "WORKER_POOL_SIZE", "", 0, ""},
		{"pool size zero", with("WORKER_POOL_SIZE", "0"), "WORKER_POOL_SIZE", "", 0, ""},
		{"pool size too large", with("WORKER_POOL_SIZE", "100000"), "WORKER_POOL_SIZE", "", 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := LoadWorkerConfig(env(tc.env))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error with %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ProviderURL != tc.wantProvider || cfg.PoolSize != tc.wantPool || cfg.MetricsAddr != tc.wantMetrics || cfg.DatabaseURL != "postgres://x" {
				t.Fatalf("cfg = %+v", cfg)
			}
		})
	}
}

func TestWorkerConfigReapLimit(t *testing.T) {
	tests := []struct {
		name, value, wantErr string
		want                 int
	}{
		{"default", "", "", 5},
		{"explicit", "9", "", 9},
		{"not a number", "many", "REAP_LIMIT", 0},
		{"zero", "0", "REAP_LIMIT", 0},
		{"negative", "-1", "REAP_LIMIT", 0},
		{"too large", "100000", "REAP_LIMIT", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := map[string]string{"DATABASE_URL": "postgres://x", "PROVIDER_URL": "http://p:8081", "REAP_LIMIT": tc.value}
			cfg, err := LoadWorkerConfig(func(k string) string { return m[k] })
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error with %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil || cfg.ReapLimit != tc.want {
				t.Fatalf("limit = %d, err %v, want %d", cfg.ReapLimit, err, tc.want)
			}
		})
	}
}

func TestWorkerConfigStringHidesSecrets(t *testing.T) {
	cfg := WorkerConfig{DatabaseURL: "postgres://user:pw@h/db", ProviderURL: "http://p:8081"} //nolint:gosec // Fake value. The test checks that String() hides it.
	if s := cfg.String(); strings.Contains(s, "pw") || strings.Contains(s, "user") {
		t.Fatalf("String() leaks the database url: %s", s)
	}
}
