package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/config"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("DB_PORT", "5491")
	t.Setenv("DB_USER", "onemc_owner")
	t.Setenv("DB_PASSWORD", "p@ss word")
	t.Setenv("DB_NAME", "onemc")
	// Clear optional variables a developer's shell may have loaded from .env.
	for _, k := range []string{"DB_SSLMODE", "DB_MAX_CONNS", "DB_MIN_CONNS", "DB_CONN_MAX_LIFETIME", "DB_ACQUIRE_TIMEOUT",
		"APP_ENV", "LOG_LEVEL", "HTTP_ADDR", "HTTP_SHUTDOWN_TIMEOUT",
		"AUTH_TOKEN_SECRET", "AUTH_HASH_SECRET", "OTP_SENDER", "TRUST_PROXY",
		"GOOGLE_CLIENT_ID", "ZEND_API_KEY", "ZEND_BASE_URL", "ZEND_SENDER_ID", "ZEND_WHATSAPP_TEMPLATE_ID", "ZEND_WHATSAPP_CODE_PARAM"} {
		t.Setenv(k, "")
	}
}

func TestLoad_RequiredOnly_UsesDefaults(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if cfg.DB.Port != 5491 {
		t.Errorf("Port = %d, want 5491", cfg.DB.Port)
	}
	if cfg.DB.SSLMode != "require" {
		t.Errorf("SSLMode = %q, want require", cfg.DB.SSLMode)
	}
	if cfg.DB.MaxConns != 10 || cfg.DB.MinConns != 2 {
		t.Errorf("conns = %d/%d, want 10/2", cfg.DB.MaxConns, cfg.DB.MinConns)
	}
	if cfg.DB.AcquireTimeout != 5*time.Second {
		t.Errorf("AcquireTimeout = %v, want 5s", cfg.DB.AcquireTimeout)
	}
}

func TestLoad_MissingRequired_NamesEveryVariable(t *testing.T) {
	for _, k := range []string{"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME"} {
		t.Setenv(k, "")
	}

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected an error for missing variables")
	}
	for _, k := range []string{"DB_HOST", "DB_USER", "DB_PASSWORD", "DB_NAME", "DB_PORT"} {
		if !strings.Contains(err.Error(), k) {
			t.Errorf("error %q does not name %s", err, k)
		}
	}
}

func TestLoad_InvalidValues(t *testing.T) {
	tests := []struct {
		name, key, value string
	}{
		{"port not a number", "DB_PORT", "five"},
		{"max conns not a number", "DB_MAX_CONNS", "many"},
		{"acquire timeout not a duration", "DB_ACQUIRE_TIMEOUT", "5 seconds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv(tt.key, tt.value)

			_, err := config.Load()
			if err == nil || !strings.Contains(err.Error(), tt.key) {
				t.Fatalf("expected error naming %s, got %v", tt.key, err)
			}
		})
	}
}

func TestDBConfig_DSN_EscapesPassword(t *testing.T) {
	c := config.DBConfig{
		Host: "db", Port: 5432, User: "onemc_owner", Password: "p@ss word/#", Name: "onemc", SSLMode: "disable",
	}
	want := "postgres://onemc_owner:p%40ss%20word%2F%23@db:5432/onemc?sslmode=disable"
	if got := c.DSN(); got != want {
		t.Errorf("DSN() = %q, want %q", got, want)
	}
}

func TestLoad_HTTPDefaults(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env != "development" {
		t.Errorf("Env = %q, want development", cfg.Env)
	}
	if cfg.HTTP.Addr != ":8080" {
		t.Errorf("Addr = %q, want :8080", cfg.HTTP.Addr)
	}
	if cfg.HTTP.ShutdownTimeout != 20*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 20s", cfg.HTTP.ShutdownTimeout)
	}
	if cfg.LogLevel.String() != "INFO" {
		t.Errorf("LogLevel = %v, want INFO", cfg.LogLevel)
	}
}

func TestLoad_BadEnvAndLogLevel(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("APP_ENV", "prod")
	t.Setenv("LOG_LEVEL", "loud")

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, k := range []string{"APP_ENV", "LOG_LEVEL"} {
		if !strings.Contains(err.Error(), k) {
			t.Errorf("error %q does not name %s", err, k)
		}
	}
}

func TestValidateForServe(t *testing.T) {
	setRequiredEnv(t)
	secret := strings.Repeat("s", 32)

	t.Run("short secrets are refused", func(t *testing.T) {
		t.Setenv("AUTH_TOKEN_SECRET", "short")
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		err = cfg.ValidateForServe()
		for _, k := range []string{"AUTH_TOKEN_SECRET", "AUTH_HASH_SECRET"} {
			if err == nil || !strings.Contains(err.Error(), k) {
				t.Errorf("error %v does not name %s", err, k)
			}
		}
	})

	t.Run("the log sender is refused outside development", func(t *testing.T) {
		t.Setenv("AUTH_TOKEN_SECRET", secret)
		t.Setenv("AUTH_HASH_SECRET", secret)
		t.Setenv("APP_ENV", "production")
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		err = cfg.ValidateForServe()
		for _, k := range []string{"OTP_SENDER", "GOOGLE_CLIENT_ID"} {
			if err == nil || !strings.Contains(err.Error(), k) {
				t.Errorf("error %v does not name %s", err, k)
			}
		}
	})

	t.Run("zend needs an API key", func(t *testing.T) {
		t.Setenv("AUTH_TOKEN_SECRET", secret)
		t.Setenv("AUTH_HASH_SECRET", secret)
		t.Setenv("OTP_SENDER", "zend")
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "ZEND_API_KEY") {
			t.Errorf("got %v, want a ZEND_API_KEY error", err)
		}
	})

	t.Run("development with secrets is fine", func(t *testing.T) {
		t.Setenv("AUTH_TOKEN_SECRET", secret)
		t.Setenv("AUTH_HASH_SECRET", secret)
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.ValidateForServe(); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})
}
