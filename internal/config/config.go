// Package config loads and validates FlowGuard configuration from the
// environment. Invalid configuration fails startup with an actionable error
// instead of running half-configured.
package config

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Environment names accepted by FLOWGUARD_ENV.
const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

// Config is the fully validated runtime configuration.
type Config struct {
	Env         string
	BaseURL     string
	HTTP        HTTP
	DB          DB
	Auth        Auth
	Log         Log
	Bootstrap   Bootstrap
	AutoMigrate bool
	// SessionSecretGenerated is true when a development secret was generated
	// because none was configured. It must never be true in production.
	SessionSecretGenerated bool
}

// HTTP holds server and transport settings.
type HTTP struct {
	Addr            string
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	IdleTimeout     time.Duration
	ShutdownTimeout time.Duration
	MaxBodyBytes    int64
	TrustedProxies  []net.IPNet
}

// DB holds PostgreSQL pool settings.
type DB struct {
	URL             string
	MaxConns        int
	MinConns        int
	MaxConnLifetime time.Duration
	MaxConnIdleTime time.Duration
}

// Auth holds authentication and session settings.
type Auth struct {
	SessionSecret      []byte
	EncryptionKey      []byte
	SessionTTL         time.Duration
	SessionIdleTimeout time.Duration
	LoginRateLimit     int
	LoginRateWindow    time.Duration
	SecureCookies      bool
}

// Log holds logging settings.
type Log struct {
	Level  string
	Format string
}

// Bootstrap holds first-start owner credentials.
type Bootstrap struct {
	AdminEmail    string
	AdminPassword string
}

// Load reads configuration from the process environment.
func Load() (Config, error) {
	return LoadFrom(os.Getenv)
}

// LoadFrom reads configuration through the supplied lookup function. It is the
// testable seam for configuration parsing.
func LoadFrom(getenv func(string) string) (Config, error) {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	env := strings.TrimSpace(getenv("FLOWGUARD_ENV"))
	if env == "" {
		env = EnvDevelopment
	}
	if env != EnvDevelopment && env != EnvProduction {
		fail("FLOWGUARD_ENV must be %q or %q, got %q", EnvDevelopment, EnvProduction, env)
	}

	baseURL := strings.TrimSpace(getenv("FLOWGUARD_BASE_URL"))
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	parsedBase, err := url.Parse(baseURL)
	if err != nil || parsedBase.Host == "" || (parsedBase.Scheme != "http" && parsedBase.Scheme != "https") {
		fail("FLOWGUARD_BASE_URL must be an absolute http(s) URL, got %q", baseURL)
	}

	cfg := Config{
		Env:     env,
		BaseURL: baseURL,
		HTTP: HTTP{
			Addr:            stringOr(getenv, "FLOWGUARD_HTTP_ADDR", ":8080"),
			ReadTimeout:     durationOr(getenv, "FLOWGUARD_HTTP_READ_TIMEOUT", 10*time.Second, fail),
			WriteTimeout:    durationOr(getenv, "FLOWGUARD_HTTP_WRITE_TIMEOUT", 30*time.Second, fail),
			IdleTimeout:     durationOr(getenv, "FLOWGUARD_HTTP_IDLE_TIMEOUT", 120*time.Second, fail),
			ShutdownTimeout: durationOr(getenv, "FLOWGUARD_SHUTDOWN_TIMEOUT", 20*time.Second, fail),
			MaxBodyBytes:    int64Or(getenv, "FLOWGUARD_MAX_BODY_BYTES", 1<<20, fail),
		},
		DB: DB{
			URL:             strings.TrimSpace(getenv("FLOWGUARD_DATABASE_URL")),
			MaxConns:        intOr(getenv, "FLOWGUARD_DB_MAX_CONNS", 10, fail),
			MinConns:        intOr(getenv, "FLOWGUARD_DB_MIN_CONNS", 1, fail),
			MaxConnLifetime: durationOr(getenv, "FLOWGUARD_DB_MAX_CONN_LIFETIME", time.Hour, fail),
			MaxConnIdleTime: durationOr(getenv, "FLOWGUARD_DB_MAX_CONN_IDLE_TIME", 30*time.Minute, fail),
		},
		Auth: Auth{
			SessionTTL:         durationOr(getenv, "FLOWGUARD_SESSION_TTL", 12*time.Hour, fail),
			SessionIdleTimeout: durationOr(getenv, "FLOWGUARD_SESSION_IDLE_TIMEOUT", 30*time.Minute, fail),
			LoginRateLimit:     intOr(getenv, "FLOWGUARD_LOGIN_RATE_LIMIT", 10, fail),
			LoginRateWindow:    durationOr(getenv, "FLOWGUARD_LOGIN_RATE_WINDOW", 15*time.Minute, fail),
		},
		Log: Log{
			Level:  strings.ToLower(stringOr(getenv, "FLOWGUARD_LOG_LEVEL", "info")),
			Format: strings.ToLower(strings.TrimSpace(getenv("FLOWGUARD_LOG_FORMAT"))),
		},
		Bootstrap: Bootstrap{
			AdminEmail:    strings.ToLower(strings.TrimSpace(getenv("FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL"))),
			AdminPassword: getenv("FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD"),
		},
		AutoMigrate: boolOr(getenv, "FLOWGUARD_AUTO_MIGRATE", true, fail),
	}

	if cfg.DB.URL == "" {
		fail("FLOWGUARD_DATABASE_URL is required (postgres://user:pass@host:port/db)")
	} else if u, perr := url.Parse(cfg.DB.URL); perr != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		fail("FLOWGUARD_DATABASE_URL must be a postgres:// or postgresql:// URL")
	}
	if cfg.DB.MaxConns < 1 || cfg.DB.MaxConns > 1000 {
		fail("FLOWGUARD_DB_MAX_CONNS must be between 1 and 1000")
	}
	if cfg.DB.MinConns < 0 || cfg.DB.MinConns > cfg.DB.MaxConns {
		fail("FLOWGUARD_DB_MIN_CONNS must be between 0 and FLOWGUARD_DB_MAX_CONNS")
	}
	if cfg.HTTP.MaxBodyBytes < 1024 || cfg.HTTP.MaxBodyBytes > 64<<20 {
		fail("FLOWGUARD_MAX_BODY_BYTES must be between 1024 and 67108864")
	}
	if cfg.Auth.LoginRateLimit < 1 {
		fail("FLOWGUARD_LOGIN_RATE_LIMIT must be >= 1")
	}
	if cfg.Auth.LoginRateWindow <= 0 {
		fail("FLOWGUARD_LOGIN_RATE_WINDOW must be positive")
	}
	if cfg.Auth.SessionIdleTimeout <= 0 || cfg.Auth.SessionTTL <= 0 {
		fail("FLOWGUARD_SESSION_TTL and FLOWGUARD_SESSION_IDLE_TIMEOUT must be positive")
	}
	if cfg.Auth.SessionIdleTimeout > cfg.Auth.SessionTTL {
		fail("FLOWGUARD_SESSION_IDLE_TIMEOUT must not exceed FLOWGUARD_SESSION_TTL")
	}

	secret := strings.TrimSpace(getenv("FLOWGUARD_SESSION_SECRET"))
	switch {
	case secret == "" && env == EnvProduction:
		fail("FLOWGUARD_SESSION_SECRET is required in production (>= 32 bytes)")
	case secret == "":
		generated := make([]byte, 32)
		if _, rerr := rand.Read(generated); rerr != nil {
			fail("generating development session secret: %v", rerr)
		}
		cfg.Auth.SessionSecret = generated
		cfg.SessionSecretGenerated = true
	default:
		if len(secret) < 32 {
			fail("FLOWGUARD_SESSION_SECRET must be at least 32 bytes, got %d", len(secret))
		}
		cfg.Auth.SessionSecret = []byte(secret)
	}

	if key := strings.TrimSpace(getenv("FLOWGUARD_ENCRYPTION_KEY")); key != "" {
		decoded, derr := decodeKey(key)
		if derr != nil {
			fail("FLOWGUARD_ENCRYPTION_KEY must be 32 bytes (raw, hex or base64): %v", derr)
		} else {
			cfg.Auth.EncryptionKey = decoded
		}
	} else if env == EnvProduction {
		fail("FLOWGUARD_ENCRYPTION_KEY is required in production (32 bytes)")
	}

	switch cfg.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		fail("FLOWGUARD_LOG_LEVEL must be one of debug, info, warn, error, got %q", cfg.Log.Level)
	}
	if cfg.Log.Format == "" {
		if env == EnvProduction {
			cfg.Log.Format = "json"
		} else {
			cfg.Log.Format = "text"
		}
	}
	if cfg.Log.Format != "json" && cfg.Log.Format != "text" {
		fail("FLOWGUARD_LOG_FORMAT must be json or text, got %q", cfg.Log.Format)
	}

	cfg.Auth.SecureCookies = env == EnvProduction || (parsedBase != nil && parsedBase.Scheme == "https")

	for _, raw := range splitList(getenv("FLOWGUARD_TRUSTED_PROXY_CIDRS")) {
		_, network, nerr := net.ParseCIDR(raw)
		if nerr != nil {
			fail("FLOWGUARD_TRUSTED_PROXY_CIDRS entry %q is not a CIDR: %v", raw, nerr)
			continue
		}
		cfg.HTTP.TrustedProxies = append(cfg.HTTP.TrustedProxies, *network)
	}

	if cfg.Bootstrap.AdminEmail != "" && cfg.Bootstrap.AdminPassword == "" {
		fail("FLOWGUARD_BOOTSTRAP_ADMIN_PASSWORD is required when FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL is set")
	}
	if cfg.Bootstrap.AdminEmail != "" && !strings.Contains(cfg.Bootstrap.AdminEmail, "@") {
		fail("FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL must be an email address")
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration:\n  - %s", strings.Join(errorStrings(errs), "\n  - "))
	}
	return cfg, nil
}

func errorStrings(errs []error) []string {
	out := make([]string, len(errs))
	for i, err := range errs {
		out[i] = err.Error()
	}
	return out
}

func stringOr(getenv func(string) string, key, fallback string) string {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		return v
	}
	return fallback
}

func durationOr(getenv func(string) string, key string, fallback time.Duration, fail func(string, ...any)) time.Duration {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		fail("%s must be a duration (e.g. 30s, 15m, 12h), got %q", key, raw)
		return fallback
	}
	return d
}

func intOr(getenv func(string) string, key string, fallback int, fail func(string, ...any)) int {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		fail("%s must be an integer, got %q", key, raw)
		return fallback
	}
	return n
}

func int64Or(getenv func(string) string, key string, fallback int64, fail func(string, ...any)) int64 {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		fail("%s must be an integer, got %q", key, raw)
		return fallback
	}
	return n
}

func boolOr(getenv func(string) string, key string, fallback bool, fail func(string, ...any)) bool {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		fail("%s must be a boolean (true/false), got %q", key, raw)
		return fallback
	}
	return v
}

func splitList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// decodeKey accepts 32 raw bytes, 64 hex characters, or base64 (std or raw).
func decodeKey(raw string) ([]byte, error) {
	if len(raw) == 32 {
		return []byte(raw), nil
	}
	if len(raw) == 64 {
		if decoded, err := hexDecode(raw); err == nil {
			return decoded, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err := enc.DecodeString(raw); err == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	return nil, errors.New("expected 32 raw bytes, 64 hex characters, or base64 encoding of 32 bytes")
}

func hexDecode(s string) ([]byte, error) {
	out := make([]byte, len(s)/2)
	for i := 0; i < len(out); i++ {
		hi, err := hexVal(s[2*i])
		if err != nil {
			return nil, err
		}
		lo, err := hexVal(s[2*i+1])
		if err != nil {
			return nil, err
		}
		out[i] = hi<<4 | lo
	}
	return out, nil
}

func hexVal(c byte) (byte, error) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', nil
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, nil
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, nil
	}
	return 0, fmt.Errorf("invalid hex character %q", c)
}
