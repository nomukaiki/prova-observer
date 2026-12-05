// Command migrate applies the Postgres schema. Run it before starting the services; it is
// idempotent and waits for the database.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nomukaiki/prova-observer/pkg/config"
	"github.com/nomukaiki/prova-observer/pkg/db"
	"github.com/nomukaiki/prova-observer/pkg/migrations"
)

func main() {
	log := config.Logger("migrate")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, config.Duration("PROVA_MIGRATE_TIMEOUT", 3*time.Minute))
	defer cancel()
	pg, err := db.Postgres(ctx)
	if err != nil {
		log.Error("postgres", "err", err)
		os.Exit(1)
	}
	defer pg.Close()
	if err := db.WaitFor(ctx, "postgres", pg.Ping); err != nil {
		log.Error("postgres", "err", err)
		os.Exit(1)
	}
	if err := migrations.Postgres(ctx, pg, func(f string, a ...any) { log.Info(fmt.Sprintf(f, a...)) }); err != nil {
		log.Error("migrations", "err", err)
		os.Exit(1)
	}
	log.Info("schema up to date")
}
