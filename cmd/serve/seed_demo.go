package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/allmend/docket/internal/config"
	"github.com/allmend/docket/internal/demo"
	"github.com/allmend/docket/internal/service"
	"github.com/allmend/docket/internal/store"
	"github.com/golang-migrate/migrate/v4"
)

// runSeedDemo migrates an empty database and fills it with sample data.
func runSeedDemo() int {
	if err := seedDemo(); err != nil {
		fmt.Fprintln(os.Stderr, "seed-demo:", err)
		return 1
	}
	fmt.Printf("Sample data created. Sign in as %s with SEED_PASSWORD.\n", strings.Join(demo.Users, ", "))
	return 0
}

func seedDemo() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	password := os.Getenv("SEED_PASSWORD")
	if err := config.ValidateSeedPassword(password); err != nil {
		return err
	}
	if err := service.ValidatePassword(password); err != nil {
		return fmt.Errorf("SEED_PASSWORD: %w", err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if err := runMigrations(cfg.DatabaseURL); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrations: %w", err)
	}
	pool, err := store.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer pool.Close()

	err = demo.Seed(ctx, store.New(pool, pool), password)
	if err != nil && !errors.Is(err, demo.ErrNotEmpty) {
		return fmt.Errorf("%w (the database may be partly filled; recreate it before trying again)", err)
	}
	return err
}
