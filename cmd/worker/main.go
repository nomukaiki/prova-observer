// Command worker runs background jobs: GitHub pull request sync, the Prova PR comment, Slack
// notifications, and cleanup of abandoned uploads, sessions and OAuth tokens. Run one or more replicas;
// jobs are claimed with SKIP LOCKED.
package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/config"
	"github.com/nomukaiki/prova-observer/pkg/db"
	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/oauth"
	"github.com/nomukaiki/prova-observer/pkg/slack"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

func main() {
	log := config.Logger("worker")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pg, err := db.Postgres(ctx)
	if err != nil {
		log.Error("postgres", "err", err)
		os.Exit(1)
	}
	defer pg.Close()
	var blobs blob.Store
	switch config.String("PROVA_STORAGE", "local") {
	case "local":
		blobs, err = blob.NewLocal(config.String("PROVA_STORAGE_DIR", "./data/blobs"))
	case "gcs":
		blobs, err = blob.NewGCS(ctx, blob.GCSOptions{Bucket: os.Getenv("PROVA_GCS_BUCKET"), Prefix: os.Getenv("PROVA_GCS_PREFIX"), Endpoint: os.Getenv("PROVA_GCS_ENDPOINT")})
	default:
		err = errors.New("PROVA_STORAGE must be local or gcs")
	}
	if err != nil {
		log.Error("storage", "err", err)
		os.Exit(1)
	}
	var gh *github.App
	if id := config.Int("PROVA_GITHUB_APP_ID", 0); id != 0 {
		if gh, err = github.NewApp(int64(id), os.Getenv("PROVA_GITHUB_PRIVATE_KEY"), os.Getenv("PROVA_GITHUB_WEBHOOK_SECRET")); err != nil {
			log.Error("github app", "err", err)
			os.Exit(1)
		}
		gh.APIURL = config.String("PROVA_GITHUB_API_URL", gh.APIURL)
	} else {
		log.Warn("PROVA_GITHUB_APP_ID not set: pull request comments are off")
	}
	w := worker.New(worker.Options{
		Store: store.New(pg), Blob: blobs, GitHub: gh,
		// Slack notifications (ADR 0025): the same client as the api, to open stored tokens.
		Slack:     slack.New(os.Getenv("PROVA_SLACK_CLIENT_ID"), os.Getenv("PROVA_SLACK_CLIENT_SECRET"), "").WithBaseURL(os.Getenv("PROVA_SLACK_URL")),
		PublicURL: config.String("PROVA_PUBLIC_URL", "http://localhost:8080"),
		Cleanups:  []func(context.Context) error{oauth.NewStore(pg).Cleanup},
		// Pull request states (merged, closed) for repositories without the App come from
		// GitHub's anonymous API: public repositories only, at most this many per refresh.
		RefreshInterval:    config.Duration("PROVA_PR_REFRESH_INTERVAL", 10*time.Minute),
		PublicRefreshLimit: config.Int("PROVA_PR_REFRESH_PUBLIC", 8),
		Logger:             log,
	})
	log.Info("worker started")
	if err := w.Run(ctx); err != nil {
		log.Error("worker", "err", err)
		os.Exit(1)
	}
}
