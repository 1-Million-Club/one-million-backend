// Package testdb gives integration tests a fresh, migrated database.
package testdb

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/config"
	"github.com/1-Million-Club/one-million-backend/internal/database"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// New creates a database named after the test, migrates it up and returns a pool.
// The database is dropped when the test ends. It skips when no local Postgres
// is running (`make docker-up`) or with -short.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	port, err := strconv.Atoi(envOr("DB_PORT", "5491"))
	if err != nil {
		t.Fatalf("invalid DB_PORT: %v", err)
	}
	admin := config.DBConfig{
		Host:     envOr("DB_HOST", "localhost"),
		Port:     port,
		User:     envOr("DB_USER", "onemc_owner"),
		Password: envOr("DB_PASSWORD", "onemc_dev"),
		Name:     envOr("DB_NAME", "onemc"),
		SSLMode:  envOr("DB_SSLMODE", "disable"),
		MaxConns: 2, ConnMaxLifetime: time.Minute, AcquireTimeout: 5 * time.Second,
	}
	name := "onemc_test_" + strings.ToLower(strings.NewReplacer("/", "_", " ", "_", "-", "_").Replace(t.Name()))
	if len(name) > 60 {
		name = name[:60]
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	adminPool, err := database.Connect(ctx, admin)
	if err != nil {
		t.Skipf("no local database (run `make docker-up`): %v", err)
	}
	_, _ = adminPool.Exec(ctx, `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
	if _, err := adminPool.Exec(ctx, `CREATE DATABASE "`+name+`"`); err != nil {
		adminPool.Close()
		t.Fatalf("creating test database: %v", err)
	}
	adminPool.Close()

	cfg := admin
	cfg.Name = name
	cfg.MaxConns = 4
	if err := database.Migrate(ctx, cfg.DSN(), "up"); err != nil {
		t.Fatalf("migrating: %v", err)
	}
	pool, err := database.Connect(ctx, cfg)
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if p, err := database.Connect(ctx, admin); err == nil {
			_, _ = p.Exec(ctx, `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
			p.Close()
		}
	})
	return pool
}
