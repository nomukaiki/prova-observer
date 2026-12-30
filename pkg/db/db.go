// Package db opens the Postgres connection pool from environment configuration.
package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nomukaiki/prova-observer/pkg/config"
)

// Postgres connects using PROVA_POSTGRES_URL.
func Postgres(ctx context.Context) (*pgxpool.Pool, error) {
	url := config.String("PROVA_POSTGRES_URL", "postgres://prova:prova@localhost:5432/prova?sslmode=disable")
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse PROVA_POSTGRES_URL: %w", err)
	}
	cfg.MaxConns = int32(config.Int("PROVA_POSTGRES_MAX_CONNS", 10))
	// Postgres compiles queries it expects to be expensive (JIT). The proof lists and counts
	// consist of many small subqueries, so compiling them takes far longer than running them.
	// Set per connection rather than as a startup parameter, which PgBouncer refuses; a jit
	// setting in the URL wins.
	if _, set := cfg.ConnConfig.RuntimeParams["jit"]; !set {
		cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
			_, err := c.Exec(ctx, "SET jit = off")
			return err
		}
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}

// WaitFor retries ping until it succeeds or ctx ends; databases often start after services.
func WaitFor(ctx context.Context, name string, ping func(context.Context) error) error {
	var err error
	for i := 0; ; i++ {
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = ping(pctx)
		cancel()
		if err == nil {
			return nil
		}
		if i == 0 || i%10 == 0 {
			fmt.Printf("waiting for %s: %v\n", name, err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s not reachable: %w", name, err)
		case <-time.After(time.Second):
		}
	}
}
