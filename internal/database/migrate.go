package database

import (
	"context"
	"database/sql"
	"fmt"

	// Registers the "pgx" database/sql driver that goose uses.
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/1-Million-Club/one-million-backend/migrations"
)

// Migrate runs goose against the database at dsn. command is one of
// "up", "down" (one step), "status" or "version". Migrations run as a separate
// step, never on API startup.
func Migrate(ctx context.Context, dsn, command string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("opening database: %w", err)
	}
	defer func() { _ = db.Close() }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		return fmt.Errorf("creating migration provider: %w", err)
	}

	switch command {
	case "up":
		_, err = provider.Up(ctx)
	case "down":
		_, err = provider.Down(ctx)
	case "status":
		var results []*goose.MigrationStatus
		results, err = provider.Status(ctx)
		for _, r := range results {
			fmt.Printf("%-8s %s\n", r.State, r.Source.Path)
		}
	case "version":
		var v int64
		v, err = provider.GetDBVersion(ctx)
		fmt.Println(v)
	default:
		return fmt.Errorf("unknown migrate command %q: want up, down, status or version", command)
	}
	if err != nil {
		return fmt.Errorf("migrate %s: %w", command, err)
	}
	return nil
}
