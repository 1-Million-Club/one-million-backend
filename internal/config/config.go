// Package config loads typed configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// EnvDevelopment is APP_ENV on a developer's machine. Some checks relax there.
const EnvDevelopment = "development"

// Config is the full application configuration.
type Config struct {
	Env      string // development, staging or production
	LogLevel slog.Level
	HTTP     HTTPConfig
	DB       DBConfig
	Auth     AuthConfig
	Storage  StorageConfig
	// FCMCredentials is a base64 Firebase service account key. Empty runs
	// without push; messages still reach the inbox.
	FCMCredentials string
}

// StorageConfig is the Cloudflare R2 bucket for proof files. With no
// account or endpoint set, the API runs without file uploads.
type StorageConfig struct {
	AccountID       string
	AccessKeyID     string
	SecretAccessKey string
	Bucket          string
	Endpoint        string // optional; for a local S3-compatible server
}

// Enabled reports whether a bucket is configured.
func (s StorageConfig) Enabled() bool { return s.AccountID != "" || s.Endpoint != "" }

// AuthConfig holds sign-in secrets and settings. Only `serve` needs them,
// so they're checked by ValidateForServe, not Load.
type AuthConfig struct {
	TokenSecret []byte // signs access and claim tokens
	HashSecret  []byte // keys the HMAC for OTP codes and IP addresses
	OTPSender   string // "log" (development only) or "zend"
	TrustProxy  bool   // take the client IP from X-Real-Ip (set by Traefik)
	Zend        ZendConfig
	// GoogleClientID is the OAuth client ID of the review web. ID tokens
	// must be issued for it.
	GoogleClientID string
}

// ZendConfig is for OTP_SENDER=zend. Zend only delivers; we make the codes.
type ZendConfig struct {
	APIKey             string
	BaseURL            string
	SenderID           string // approved SMS sender ID; empty uses the account default
	WhatsAppTemplateID string // needed for non-Ghana numbers
	WhatsAppCodeParam  string
}

const minSecretBytes = 32

// ValidateForServe checks what the API needs on top of Load.
func (c *Config) ValidateForServe() error {
	var errs []error
	if len(c.Auth.TokenSecret) < minSecretBytes {
		errs = append(errs, fmt.Errorf("AUTH_TOKEN_SECRET must be at least %d bytes", minSecretBytes))
	}
	if len(c.Auth.HashSecret) < minSecretBytes {
		errs = append(errs, fmt.Errorf("AUTH_HASH_SECRET must be at least %d bytes", minSecretBytes))
	}
	if s := c.Storage; s.Enabled() && (s.AccessKeyID == "" || s.SecretAccessKey == "" || s.Bucket == "") {
		errs = append(errs, errors.New("R2_ACCESS_KEY_ID, R2_SECRET_ACCESS_KEY and R2_BUCKET are required with R2_ACCOUNT_ID"))
	}
	if c.Auth.GoogleClientID == "" && c.Env != EnvDevelopment {
		errs = append(errs, errors.New("GOOGLE_CLIENT_ID is required outside development"))
	}
	switch c.Auth.OTPSender {
	case "log":
		if c.Env != EnvDevelopment {
			errs = append(errs, errors.New("OTP_SENDER=log prints codes to the log and is only allowed in development"))
		}
	case "zend":
		if c.Auth.Zend.APIKey == "" {
			errs = append(errs, errors.New("ZEND_API_KEY is required when OTP_SENDER=zend"))
		}
	default:
		errs = append(errs, fmt.Errorf("OTP_SENDER must be log or zend, not %q", c.Auth.OTPSender))
	}
	return errors.Join(errs...)
}

// HTTPConfig holds the API server settings.
type HTTPConfig struct {
	Addr            string
	ShutdownTimeout time.Duration
}

// DBConfig holds the PostgreSQL connection settings.
type DBConfig struct {
	Host            string
	Port            int
	User            string
	Password        string
	Name            string
	SSLMode         string
	MaxConns        int32
	MinConns        int32
	ConnMaxLifetime time.Duration
	AcquireTimeout  time.Duration
}

// DSN returns the connection string for this database.
func (c DBConfig) DSN() string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(c.User, c.Password),
		Host:     fmt.Sprintf("%s:%d", c.Host, c.Port),
		Path:     c.Name,
		RawQuery: "sslmode=" + url.QueryEscape(c.SSLMode),
	}
	return u.String()
}

// Load reads configuration from the environment. It fails on the first
// missing or invalid required variable, so a bad deploy stops at startup.
func Load() (*Config, error) {
	var errs []error
	req := func(key string) string {
		v := strings.TrimSpace(os.Getenv(key))
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is required", key))
		}
		return v
	}

	db := DBConfig{
		Host:     req("DB_HOST"),
		User:     req("DB_USER"),
		Password: req("DB_PASSWORD"),
		Name:     req("DB_NAME"),
		SSLMode:  envOr("DB_SSLMODE", "require"),
	}

	port, err := strconv.Atoi(req("DB_PORT"))
	if err != nil {
		errs = append(errs, fmt.Errorf("DB_PORT must be a number: %w", err))
	}
	db.Port = port

	db.MaxConns = connCount("DB_MAX_CONNS", 10, &errs)
	db.MinConns = connCount("DB_MIN_CONNS", 2, &errs)
	db.ConnMaxLifetime = durationOr("DB_CONN_MAX_LIFETIME", 30*time.Minute, &errs)
	db.AcquireTimeout = durationOr("DB_ACQUIRE_TIMEOUT", 5*time.Second, &errs)

	env := envOr("APP_ENV", EnvDevelopment)
	switch env {
	case EnvDevelopment, "staging", "production":
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be development, staging or production, not %q", env))
	}

	var level slog.Level
	if err := level.UnmarshalText([]byte(envOr("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error: %w", err))
	}

	httpCfg := HTTPConfig{
		Addr:            envOr("HTTP_ADDR", ":8080"),
		ShutdownTimeout: durationOr("HTTP_SHUTDOWN_TIMEOUT", 20*time.Second, &errs),
	}

	authCfg := AuthConfig{
		TokenSecret:    []byte(os.Getenv("AUTH_TOKEN_SECRET")),
		HashSecret:     []byte(os.Getenv("AUTH_HASH_SECRET")),
		OTPSender:      envOr("OTP_SENDER", "log"),
		TrustProxy:     envOr("TRUST_PROXY", "false") == "true",
		GoogleClientID: os.Getenv("GOOGLE_CLIENT_ID"),
		Zend: ZendConfig{
			APIKey:             os.Getenv("ZEND_API_KEY"),
			BaseURL:            envOr("ZEND_BASE_URL", "https://api.tryzend.com"),
			SenderID:           os.Getenv("ZEND_SENDER_ID"),
			WhatsAppTemplateID: os.Getenv("ZEND_WHATSAPP_TEMPLATE_ID"),
			WhatsAppCodeParam:  envOr("ZEND_WHATSAPP_CODE_PARAM", "code"),
		},
	}

	storageCfg := StorageConfig{
		AccountID:       os.Getenv("R2_ACCOUNT_ID"),
		AccessKeyID:     os.Getenv("R2_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("R2_SECRET_ACCESS_KEY"),
		Bucket:          os.Getenv("R2_BUCKET"),
		Endpoint:        os.Getenv("R2_ENDPOINT"),
	}

	if len(errs) > 0 {
		return nil, fmt.Errorf("loading config: %w", errors.Join(errs...))
	}
	return &Config{Env: env, LogLevel: level, HTTP: httpCfg, DB: db, Auth: authCfg, Storage: storageCfg,
		FCMCredentials: strings.TrimSpace(os.Getenv("FCM_CREDENTIALS_BASE64"))}, nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func intOr(key string, fallback int, errs *[]error) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s must be a number: %w", key, err))
		return fallback
	}
	return n
}

// connCount reads a pool size, which must fit between 0 and 1000.
func connCount(key string, fallback int, errs *[]error) int32 {
	n := intOr(key, fallback, errs)
	if n < 0 || n > 1000 {
		*errs = append(*errs, fmt.Errorf("%s must be between 0 and 1000", key))
		return int32(fallback) //nolint:gosec // fallback is a small constant
	}
	return int32(n) //nolint:gosec // range checked above
}

func durationOr(key string, fallback time.Duration, errs *[]error) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s must be a duration like 5s: %w", key, err))
		return fallback
	}
	return d
}
