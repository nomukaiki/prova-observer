// Package worker runs Prova's background jobs from the Postgres jobs table: syncing pull
// request metadata from GitHub, keeping the one Prova comment per pull request up to
// date, checking that pull requests which change UI paths have a proof, and removing
// abandoned uploads and expired sessions.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Options configures the worker.
type Options struct {
	Store *store.Store
	Blob  blob.Store
	// GitHub is the App; without it PR jobs are dropped.
	GitHub *github.App
	// PublicURL is the origin used for proof links in comments.
	PublicURL string
	// PublicURLFor returns a team's origin (prova-cloud subdomains). Nil means PublicURL.
	PublicURLFor func(ctx context.Context, org uuid.UUID) string
	// Cleanups run every CleanupInterval besides the built-in ones (e.g. OAuth tokens).
	Cleanups        []func(context.Context) error
	CleanupInterval time.Duration // default 10 minutes
	PollInterval    time.Duration // default 2 seconds
	Logger          *slog.Logger
}

// Worker processes jobs.
type Worker struct {
	o   Options
	log *slog.Logger
}

// New returns a Worker.
func New(o Options) *Worker {
	if o.CleanupInterval <= 0 {
		o.CleanupInterval = 10 * time.Minute
	}
	if o.PollInterval <= 0 {
		o.PollInterval = 2 * time.Second
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Worker{o: o, log: o.Logger}
}

// Run processes jobs until ctx ends.
func (w *Worker) Run(ctx context.Context) error {
	poll := time.NewTicker(w.o.PollInterval)
	defer poll.Stop()
	clean := time.NewTicker(w.o.CleanupInterval)
	defer clean.Stop()
	w.cleanup(ctx)
	for {
		for {
			ran, err := w.o.Store.ClaimJob(ctx, w.Handle)
			if err != nil && ctx.Err() == nil {
				w.log.Error("claim job", "err", err)
			}
			if !ran || err != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-poll.C:
		case <-clean.C:
			w.cleanup(ctx)
		}
	}
}

type prPayload struct {
	PullRequestID uuid.UUID `json:"pull_request_id"`
}

// Handle runs one job. An error makes the store retry it with backoff.
func (w *Worker) Handle(ctx context.Context, j store.Job) error {
	var p prPayload
	var c CheckPayload
	target := any(&p)
	if j.Kind == store.JobPRCheck {
		target = &c
	}
	if err := json.Unmarshal(j.Payload, target); err != nil {
		w.log.Warn("drop malformed job", "kind", j.Kind, "id", j.ID)
		return nil
	}
	var err error
	switch j.Kind {
	case store.JobSyncPR:
		err = w.syncPR(ctx, p.PullRequestID)
	case store.JobPRComment:
		err = w.comment(ctx, p.PullRequestID)
	case store.JobPRCheck:
		err = w.check(ctx, c)
	default:
		w.log.Warn("drop unknown job", "kind", j.Kind)
	}
	if err != nil {
		w.log.Warn("job failed", "kind", j.Kind, "attempt", j.Attempts+1, "err", err)
	}
	return err
}

func (w *Worker) publicURL(ctx context.Context, org uuid.UUID) string {
	if w.o.PublicURLFor != nil {
		if u := w.o.PublicURLFor(ctx, org); u != "" {
			return u
		}
	}
	return w.o.PublicURL
}

func (w *Worker) syncPR(ctx context.Context, id uuid.UUID) error {
	pr, _, inst, err := w.o.Store.GetPullRequestByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) || w.o.GitHub == nil || inst == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	gh, err := w.o.GitHub.GetPullRequest(ctx, inst, pr.Repository, pr.Number)
	var apiErr *github.APIError
	if errors.As(err, &apiErr) && (apiErr.Status == 404 || apiErr.Status == 403) {
		return nil // not visible to the App; the placeholder stays
	}
	if err != nil {
		return err
	}
	state := gh.State
	if gh.MergedAt != nil {
		state = "merged"
	}
	return w.o.Store.UpdatePullRequestMeta(ctx, id, store.PullRequestMeta{
		Title: gh.Title, State: state, AuthorLogin: gh.User.Login, HeadRef: gh.Head.Ref, HeadSHA: gh.Head.SHA,
		BaseRef: gh.Base.Ref, URL: gh.HTMLURL, MergedAt: gh.MergedAt,
	})
}

func (w *Worker) comment(ctx context.Context, id uuid.UUID) error {
	pr, org, inst, err := w.o.Store.GetPullRequestByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) || w.o.GitHub == nil || inst == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	commentID, oldHash, err := w.o.Store.PRComment(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	proofs, err := w.o.Store.ProofsOfPullRequest(ctx, id)
	if err != nil {
		return err
	}
	// The proof check depends on the proofs, so it follows every change to them.
	EnqueueCheck(ctx, w.o.Store, CheckPayload{OrgID: org, InstallationID: inst, Repository: pr.Repository, Number: pr.Number, HeadSHA: pr.HeadSHA}, 0)
	if len(proofs) == 0 && commentID == 0 {
		return nil
	}
	origin := w.publicURL(ctx, org)
	rows := make([]github.ProofRow, 0, len(proofs))
	for _, p := range proofs {
		row := github.ProofRow{
			Title: p.Title, Status: p.Status, Environment: p.EnvironmentKind, Evidence: p.EvidenceCount,
			Sensitive: p.Sensitivity != "non_production", URL: origin + "/proofs/" + p.ID.String(), Author: p.AuthorName,
		}
		if p.EnvironmentKind == "preview" {
			row.PreviewURL = p.EnvironmentURL
		}
		if p.CommitSHA != "" && pr.HeadSHA != "" && p.CommitSHA != pr.HeadSHA {
			row.Author += fmt.Sprintf(" · ran on %.7s, head is %.7s", p.CommitSHA, pr.HeadSHA)
		}
		rows = append(rows, row)
	}
	body := github.RenderComment(pr.URL, rows)
	h := github.Hash(body)
	if h == oldHash && commentID != 0 {
		return nil
	}
	newID, err := w.o.GitHub.UpsertComment(ctx, inst, pr.Repository, pr.Number, commentID, body)
	if err != nil {
		return err
	}
	return w.o.Store.SavePRComment(ctx, id, newID, h)
}

func (w *Worker) cleanup(ctx context.Context) {
	ups, err := w.o.Store.ExpiredUploads(ctx)
	if err != nil {
		w.log.Warn("list expired uploads", "err", err)
	}
	for _, u := range ups {
		if err := w.o.Blob.Abort(ctx, u.StorageKey, u.Parts); err != nil {
			w.log.Warn("abort upload", "upload", u.ID, "err", err)
			continue
		}
		if err := w.o.Store.DropUpload(ctx, u); err != nil {
			w.log.Warn("drop upload", "upload", u.ID, "err", err)
		}
	}
	if err := w.o.Store.Cleanup(ctx); err != nil {
		w.log.Warn("cleanup sessions", "err", err)
	}
	for _, c := range w.o.Cleanups {
		if err := c(ctx); err != nil {
			w.log.Warn("cleanup", "err", err)
		}
	}
}
