// Package worker runs Prova's background jobs from the Postgres jobs table: syncing pull
// request metadata from GitHub (on link, and every RefreshInterval for pull requests that
// are not merged or closed, in case a webhook was missed or the App is not installed), keeping the one Prova comment per pull request up to
// date, sending Slack notifications about new proofs and applications, checking that pull requests which change UI paths have a proof, and removing
// abandoned uploads, expired sessions and proofs that have been in the trash for 30 days. It
// also has GitHub send again the events this deployment could not receive (ADR 0060).
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/slack"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Options configures the worker.
type Options struct {
	Store *store.Store
	Blob  blob.Store
	// GitHub is the App; without it PR jobs are dropped.
	GitHub *github.App
	// Slack is the Slack app (ADR 0026); without it Slack notifications are dropped.
	Slack *slack.App
	// PublicURL is the origin used for proof links in comments.
	PublicURL string
	// PublicURLFor returns a team's origin (prova-cloud subdomains). Nil means PublicURL.
	PublicURLFor func(ctx context.Context, org uuid.UUID) string
	// Cleanups run every CleanupInterval besides the built-in ones (e.g. OAuth tokens).
	Cleanups        []func(context.Context) error
	CleanupInterval time.Duration // default 10 minutes
	PollInterval    time.Duration // default 2 seconds
	// RefreshInterval is how often pull requests that are not merged or closed are synced
	// again (default 10 minutes); each is synced at most every RefreshInterval*3.
	RefreshInterval time.Duration
	// PublicRefreshLimit is how many pull requests outside the App's repositories are
	// synced per refresh without credentials (public repositories only; GitHub allows 60
	// anonymous requests an hour). 0 means 8; negative turns it off.
	PublicRefreshLimit int
	// UsageInterval is how often today's storage snapshot is rewritten (default 1 hour;
	// ADR 0019).
	UsageInterval time.Duration
	// GitHubAPIURL is the API used for anonymous syncs (default https://api.github.com).
	GitHubAPIURL string
	Logger       *slog.Logger
}

// Worker processes jobs.
type Worker struct {
	o   Options
	log *slog.Logger
	// redelivered is when failed webhook deliveries were last looked for (ADR 0060).
	redelivered time.Time
}

// New returns a Worker.
func New(o Options) *Worker {
	if o.CleanupInterval <= 0 {
		o.CleanupInterval = 10 * time.Minute
	}
	if o.PollInterval <= 0 {
		o.PollInterval = 2 * time.Second
	}
	if o.RefreshInterval <= 0 {
		o.RefreshInterval = 10 * time.Minute
	}
	if o.UsageInterval <= 0 {
		o.UsageInterval = time.Hour
	}
	if o.PublicRefreshLimit == 0 {
		o.PublicRefreshLimit = 8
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
	refresh := time.NewTicker(w.o.RefreshInterval)
	defer refresh.Stop()
	usage := time.NewTicker(w.o.UsageInterval)
	defer usage.Stop()
	redeliver := time.NewTimer(redeliverAfterStart)
	defer redeliver.Stop()
	w.cleanup(ctx)
	w.Refresh(ctx)
	w.SnapshotUsage(ctx)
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
		case <-refresh.C:
			w.Refresh(ctx)
		case <-usage.C:
			w.SnapshotUsage(ctx)
		case <-redeliver.C:
			w.Redeliver(ctx)
			redeliver.Reset(redeliverInterval)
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
	case store.JobSlackEvent:
		var e store.SlackEvent
		if json.Unmarshal(j.Payload, &e) == nil {
			err = w.slackEvent(ctx, e)
		}
	case store.JobPRHandoff:
		var h HandoffPayload
		if json.Unmarshal(j.Payload, &h) == nil {
			err = w.handoff(ctx, h)
		}
	case store.JobPurgeTeamObjects:
		var t store.TeamObjects
		if json.Unmarshal(j.Payload, &t) == nil && t.OrgID != uuid.Nil {
			err = w.purgeTeamObjects(ctx, t.OrgID)
		}
	case store.JobSlackPost:
		var m store.SlackPost
		if json.Unmarshal(j.Payload, &m) == nil {
			err = w.slackPost(ctx, m)
		}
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

// Refresh schedules a sync of pull requests that are not merged or closed and were not
// synced for a while, so their proofs move to the Merged or Closed folder even when a
// webhook was missed or the GitHub App is not installed.
func (w *Worker) Refresh(ctx context.Context) {
	limit := 0
	if w.o.GitHub != nil {
		limit = 50
	}
	public := max(w.o.PublicRefreshLimit, 0)
	if limit == 0 && public == 0 {
		return
	}
	stale, err := w.o.Store.StalePullRequests(ctx, time.Now().Add(-3*w.o.RefreshInterval), limit, public)
	if err != nil {
		w.log.Warn("list pull requests to refresh", "err", err)
		return
	}
	for i, p := range stale {
		// Spread the requests over the interval's first minute.
		delay := time.Duration(i) * time.Minute / time.Duration(len(stale))
		if err := w.o.Store.Enqueue(ctx, store.JobSyncPR, p.ID.String(), prPayload{PullRequestID: p.ID}, delay); err != nil {
			w.log.Warn("enqueue pull request sync", "err", err)
		}
	}
}

func (w *Worker) syncPR(ctx context.Context, id uuid.UUID) error {
	pr, _, inst, err := w.o.Store.GetPullRequestByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var gh *github.PullRequest
	switch {
	case inst != 0 && w.o.GitHub != nil:
		gh, err = w.o.GitHub.GetPullRequest(ctx, inst, pr.Repository, pr.Number)
	case w.o.PublicRefreshLimit > 0:
		gh, err = github.GetPublicPullRequest(ctx, nil, w.o.GitHubAPIURL, pr.Repository, pr.Number)
	default:
		return nil
	}
	var apiErr *github.APIError
	if errors.As(err, &apiErr) && (apiErr.Status == 404 || apiErr.Status == 403 || apiErr.Status == 429) {
		// Not visible (private without the App) or rate limited: the placeholder stays and
		// the next refresh tries other pull requests first.
		return w.o.Store.MarkPullRequestSynced(ctx, id)
	}
	if err != nil {
		return err
	}
	return w.o.Store.UpdatePullRequestMeta(ctx, id, store.PullRequestMeta{
		Title: gh.Title, State: github.PullRequestState(gh.State, gh.Draft, gh.MergedAt), AuthorLogin: gh.User.Login, HeadRef: gh.Head.Ref, HeadSHA: gh.Head.SHA,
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
	auto, err := w.o.Store.RepositoryAutomation(ctx, pr.RepositoryID)
	if err != nil {
		return err
	}
	proofs, err := w.o.Store.ProofsOfPullRequest(ctx, id)
	if err != nil {
		return err
	}
	// The proof check depends on the proofs, so it follows every change to them.
	EnqueueCheck(ctx, w.o.Store, CheckPayload{OrgID: org, InstallationID: inst, Repository: pr.Repository, Number: pr.Number, HeadSHA: pr.HeadSHA}, 0)
	if (len(proofs) == 0 && commentID == 0) || !auto.PRComment {
		// The app turned the comment off (ADR 0017): an existing comment is left as it was.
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
		if p.Review != "" && p.ReviewerName != "" {
			row.Author += " · " + strings.ReplaceAll(p.Review, "_", " ") + " by " + p.ReviewerName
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

// PurgeProof deletes a proof for good with its stored evidence objects (ADR 0022). by is
// who deleted it; the zero Actor when the trash empties itself (ADR 0028).
func PurgeProof(ctx context.Context, st *store.Store, blobs blob.Store, org, id uuid.UUID, by store.Actor) error {
	keys, err := st.DeleteProof(ctx, org, id, by)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if err := blobs.Delete(ctx, k); err != nil {
			slog.Warn("delete evidence object", "key", k, "err", err)
		}
	}
	return nil
}

// purgeTeamObjects deletes every stored object of a deleted team (ADR 0036): evidence
// keys start with the team's id.
func (w *Worker) purgeTeamObjects(ctx context.Context, org uuid.UUID) error {
	pd, ok := w.o.Blob.(blob.PrefixDeleter)
	if !ok {
		w.log.Warn("blob store cannot delete a deleted team's objects", "team", org)
		return nil
	}
	if err := pd.DeletePrefix(ctx, org.String()+"/"); err != nil {
		return err
	}
	w.log.Info("deleted team objects", "team", org)
	return nil
}

// emptyTrash deletes for good the proofs that have been in the trash longer than
// store.TrashRetention. Their pull requests already dropped them from the comment.
func (w *Worker) emptyTrash(ctx context.Context) {
	expired, err := w.o.Store.ExpiredTrash(ctx, time.Now().Add(-store.TrashRetention), 100)
	if err != nil {
		w.log.Warn("list expired trash", "err", err)
		return
	}
	for _, t := range expired {
		if err := PurgeProof(ctx, w.o.Store, w.o.Blob, t.OrgID, t.ID, store.Actor{}); err != nil && !errors.Is(err, store.ErrNotFound) {
			w.log.Warn("empty trash", "proof", t.ID, "err", err)
			continue
		}
		w.o.Store.Audit(ctx, t.OrgID, "system", "", "proof.purge", t.ID.String(), nil)
	}
}

// SnapshotUsage records what every team stores today (ADR 0019). Each run replaces
// today's snapshot, so a day keeps its last run; a day without any run shows the day
// before it.
func (w *Worker) SnapshotUsage(ctx context.Context) {
	if err := w.o.Store.SnapshotUsage(ctx, time.Now()); err != nil {
		w.log.Warn("snapshot usage", "err", err)
	}
}

func (w *Worker) cleanup(ctx context.Context) {
	w.emptyTrash(ctx)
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
