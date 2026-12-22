// Package config loads typed configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the full application configuration.
type Config struct {
	DB DBConfig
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

	db.MaxConns = int32(intOr("DB_MAX_CONNS", 10, &errs))
	db.MinConns = int32(intOr("DB_MIN_CONNS", 2, &errs))
	db.ConnMaxLifetime = durationOr("DB_CONN_MAX_LIFETIME", 30*time.Minute, &errs)
	db.AcquireTimeout = durationOr("DB_ACQUIRE_TIMEOUT", 5*time.Second, &errs)

	if len(errs) > 0 {
		return nil, fmt.Errorf("loading config: %w", errors.Join(errs...))
	}
	return &Config{DB: db}, nil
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
