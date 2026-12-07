// Command onemc runs operational tasks: migrations now, imports later.
//
//	onemc migrate up|down|status|version
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/1-Million-Club/one-million-backend/internal/config"
	"github.com/1-Million-Club/one-million-backend/internal/database"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("onemc failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) < 2 || args[0] != "migrate" {
		return errors.New("usage: onemc migrate up|down|status|version")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := database.Migrate(ctx, cfg.DB.DSN(), args[1]); err != nil {
		return err
	}
	slog.Info("migrate finished", "command", args[1])
	return nil
}
