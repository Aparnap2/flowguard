package config

import (
	"strings"
	"testing"
	"time"
)

func envLookup(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func prodEnv() map[string]string {
	return map[string]string{
		"FLOWGUARD_ENV":            "production",
		"FLOWGUARD_DATABASE_URL":   "postgres://flowguard:secret@db:5432/flowguard?sslmode=disable",
		"FLOWGUARD_BASE_URL":       "https://flowguard.example.com",
		"FLOWGUARD_SESSION_SECRET": strings.Repeat("s", 32),
		"FLOWGUARD_ENCRYPTION_KEY": strings.Repeat("k", 32),
		"FLOWGUARD_HTTP_ADDR":      ":8080",
		"FLOWGUARD_LOG_LEVEL":      "info",
		"FLOWGUARD_SESSION_TTL":    "8h",
		"FLOWGUARD_MAX_BODY_BYTES": "2097152",
		"FLOWGUARD_AUTO_MIGRATE":   "true",
	}
}

func TestLoadFromValidProduction(t *testing.T) {
	cfg, err := LoadFrom(envLookup(prodEnv()))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Env != EnvProduction {
		t.Fatalf("env = %q", cfg.Env)
	}
	if !cfg.Auth.SecureCookies {
		t.Fatal("production must enforce secure cookies")
	}
	if cfg.SessionSecretGenerated {
		t.Fatal("production must not generate an ephemeral secret")
	}
	if cfg.HTTP.MaxBodyBytes != 2097152 {
		t.Fatalf("max body bytes = %d", cfg.HTTP.MaxBodyBytes)
	}
	if cfg.HTTP.ReadTimeout != 10*time.Second {
		t.Fatalf("default read timeout = %s", cfg.HTTP.ReadTimeout)
	}
	if cfg.Log.Format != "json" {
		t.Fatalf("production log format = %q", cfg.Log.Format)
	}
}

func TestLoadFromDevelopmentGeneratesSecret(t *testing.T) {
	cfg, err := LoadFrom(envLookup(map[string]string{
		"FLOWGUARD_DATABASE_URL": "postgres://localhost/flowguard",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.SessionSecretGenerated || len(cfg.Auth.SessionSecret) != 32 {
		t.Fatalf("expected generated 32-byte secret, generated=%v len=%d", cfg.SessionSecretGenerated, len(cfg.Auth.SessionSecret))
	}
	if cfg.Log.Format != "text" {
		t.Fatalf("development log format = %q", cfg.Log.Format)
	}
	if cfg.Auth.SecureCookies {
		t.Fatal("http development base URL must not force secure cookies")
	}
}

func TestLoadFromInvalid(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]string)
		want   string
	}{
		{"missing database url", func(m map[string]string) { delete(m, "FLOWGUARD_DATABASE_URL") }, "FLOWGUARD_DATABASE_URL is required"},
		{"bad database scheme", func(m map[string]string) { m["FLOWGUARD_DATABASE_URL"] = "mysql://x/y" }, "postgres://"},
		{"missing production secret", func(m map[string]string) { delete(m, "FLOWGUARD_SESSION_SECRET") }, "FLOWGUARD_SESSION_SECRET is required in production"},
		{"short secret", func(m map[string]string) { m["FLOWGUARD_SESSION_SECRET"] = "too-short" }, "at least 32 bytes"},
		{"missing encryption key in production", func(m map[string]string) { delete(m, "FLOWGUARD_ENCRYPTION_KEY") }, "FLOWGUARD_ENCRYPTION_KEY is required in production"},
		{"bad encryption key", func(m map[string]string) { m["FLOWGUARD_ENCRYPTION_KEY"] = "not-a-valid-key" }, "FLOWGUARD_ENCRYPTION_KEY"},
		{"bad duration", func(m map[string]string) { m["FLOWGUARD_HTTP_READ_TIMEOUT"] = "soon" }, "must be a duration"},
		{"bad log level", func(m map[string]string) { m["FLOWGUARD_LOG_LEVEL"] = "verbose" }, "FLOWGUARD_LOG_LEVEL"},
		{"bad log format", func(m map[string]string) { m["FLOWGUARD_LOG_FORMAT"] = "xml" }, "FLOWGUARD_LOG_FORMAT"},
		{"bad env", func(m map[string]string) { m["FLOWGUARD_ENV"] = "staging" }, "FLOWGUARD_ENV"},
		{"bad base url", func(m map[string]string) { m["FLOWGUARD_BASE_URL"] = "not-a-url" }, "FLOWGUARD_BASE_URL"},
		{"bad cidr", func(m map[string]string) { m["FLOWGUARD_TRUSTED_PROXY_CIDRS"] = "10.0.0.0/33" }, "FLOWGUARD_TRUSTED_PROXY_CIDRS"},
		{"bad bool", func(m map[string]string) { m["FLOWGUARD_AUTO_MIGRATE"] = "maybe" }, "FLOWGUARD_AUTO_MIGRATE"},
		{"bootstrap without password", func(m map[string]string) { m["FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL"] = "a@b.co" }, "FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD is required"},
		{"idle exceeds ttl", func(m map[string]string) {
			m["FLOWGUARD_SESSION_TTL"] = "10m"
			m["FLOWGUARD_SESSION_IDLE_TIMEOUT"] = "20m"
		}, "must not exceed"},
		{"pool min over max", func(m map[string]string) { m["FLOWGUARD_DB_MAX_CONNS"] = "2"; m["FLOWGUARD_DB_MIN_CONNS"] = "5" }, "FLOWGUARD_DB_MIN_CONNS"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := prodEnv()
			tc.mutate(m)
			_, err := LoadFrom(envLookup(m))
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestDecodeKeyFormats(t *testing.T) {
	raw := strings.Repeat("a", 32)
	hexKey := strings.Repeat("ab", 32)
	if _, err := decodeKey(raw); err != nil {
		t.Fatalf("raw key rejected: %v", err)
	}
	decoded, err := decodeKey(hexKey)
	if err != nil || len(decoded) != 32 {
		t.Fatalf("hex key: len=%d err=%v", len(decoded), err)
	}
	if _, err := decodeKey("short"); err == nil {
		t.Fatal("short key must fail")
	}
}
