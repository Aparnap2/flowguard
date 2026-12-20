package main

import (
	"context"
	"fmt"
	"os"

	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/storage"
)

func runMigrate(args []string) error {
	if len(args) > 0 && args[0] != "up" {
		return fmt.Errorf("usage: flowguard migrate [up]")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := observability.NewLogger(os.Stdout, cfg.Log.Level, cfg.Log.Format)
	ctx := context.Background()

	store, err := storage.New(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer store.Close()

	if err := store.Migrate(ctx); err != nil {
		return err
	}
	logger.Info("migrations applied")
	return nil
}

// withStore opens configuration and a store for CLI subcommands.
func withStore(fn func(ctx context.Context, cfg config.Config, store *storage.Store) error) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	store, err := storage.New(ctx, cfg.DB)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer store.Close()
	return fn(ctx, cfg, store)
}
