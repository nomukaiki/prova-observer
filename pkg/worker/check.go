package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/proofcheck"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// CheckName is the name of the GitHub check run Prova reports on pull requests.
const CheckName = "Prova proofs"

// CheckPayload identifies a pull request to check: whether it changes UI paths and has a
// proof. It carries what the check needs because most pull requests have no row in Prova
// until a proof links to them.
type CheckPayload struct {
	OrgID          uuid.UUID `json:"org_id"`
	InstallationID int64     `json:"installation_id"`
	Repository     string    `json:"repository"` // owner/name
	Number         int       `json:"number"`
	HeadSHA        string    `json:"head_sha"`
}

// EnqueueCheck schedules the proof check of a pull request, debounced per pull request.
// Errors are logged by the store's caller; a missed check is redone on the next push.
func EnqueueCheck(ctx context.Context, st *store.Store, p CheckPayload, delay time.Duration) {
	if p.InstallationID == 0 || p.Repository == "" || p.Number == 0 {
		return
	}
	_ = st.Enqueue(ctx, store.JobPRCheck, fmt.Sprintf("%s#%d", strings.ToLower(p.Repository), p.Number), p, delay)
}

func forbidden(err error) bool {
	var ae *github.APIError
	return errors.As(err, &ae) && (ae.Status == 403 || ae.Status == 404)
}

// check reports the "Prova proofs" check run on the pull request's head commit and, when
// UI paths changed and no proof is linked, says so in Prova's pull request comment.
func (w *Worker) check(ctx context.Context, p CheckPayload) error {
	gh := w.o.GitHub
	if gh == nil || p.InstallationID == 0 {
		return nil
	}
	if p.HeadSHA == "" {
		pr, err := gh.GetPullRequest(ctx, p.InstallationID, p.Repository, p.Number)
		if forbidden(err) {
			return nil
		}
		if err != nil {
			return err
		}
		p.HeadSHA = pr.Head.SHA
	}

	cfg := proofcheck.Config{}
	note := ""
	b, err := gh.RepoFile(ctx, p.InstallationID, p.Repository, proofcheck.ConfigFile, p.HeadSHA)
	switch {
	case err == nil:
		if cfg, err = proofcheck.ParseConfig(b); err != nil {
			cfg, note = proofcheck.Config{}, fmt.Sprintf("\n\n%s could not be read (%v), so the default UI paths apply.", proofcheck.ConfigFile, err)
		}
	case errors.Is(err, github.ErrNotFound) || forbidden(err):
		// No file, or the App may not read contents: defaults.
	default:
		return err
	}
	auto := w.automationOf(ctx, p.OrgID, p.Repository)
	if cfg.Mode == "" {
		// Without proof_check in .prova.yml, the repository's app decides (ADR 0017).
		cfg.Mode = auto.ProofCheck
	}
	mode := cfg.EffectiveMode()
	if mode == proofcheck.ModeOff {
		return nil
	}

	files, err := gh.PullRequestFiles(ctx, p.InstallationID, p.Repository, p.Number)
	if forbidden(err) {
		return nil
	}
	if err != nil {
		return err
	}
	ui := cfg.Match(files)

	proofs, prID := 0, uuid.Nil
	if owner, name, err := store.SplitRepo(p.Repository); err == nil {
		pr, err := w.o.Store.GetPullRequest(ctx, p.OrgID, owner, name, p.Number)
		switch {
		case err == nil:
			prID, proofs = pr.ID, pr.ProofCount
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
	}

	run := github.CheckRun{Name: CheckName, HeadSHA: p.HeadSHA, DetailsURL: w.publicURL(ctx, p.OrgID)}
	switch {
	case len(ui) == 0:
		run.Conclusion, run.Title = "success", "No UI paths changed"
		run.Summary = "This pull request changes no UI paths, so it needs no proof."
	case proofs > 0:
		run.Conclusion, run.Title = "success", fmt.Sprintf("%d proof%s linked", proofs, plural(proofs))
		run.Summary = "This pull request changes UI paths and has proofs in Prova. See Prova's comment on the pull request."
	default:
		run.Conclusion, run.Title = "neutral", "UI changed without a proof"
		if mode == proofcheck.ModeBlock {
			run.Conclusion = "failure"
		}
		run.Summary = fmt.Sprintf("This pull request changes %d UI path%s and no Prova proof is linked to it:\n\n", len(ui), plural(len(ui)))
		for i, f := range ui {
			if i == 20 {
				run.Summary += fmt.Sprintf("- and %d more\n", len(ui)-20)
				break
			}
			run.Summary += "- `" + strings.ReplaceAll(f, "`", "") + "`\n"
		}
		run.Summary += "\nAny change that affects UI or user-visible behaviour is not ready until a proof is published and linked."
	}
	run.Summary += note
	if err := gh.CreateCheckRun(ctx, p.InstallationID, p.Repository, run); forbidden(err) {
		w.log.Info("cannot create check runs; grant the GitHub App Checks (read and write)", "repository", p.Repository)
	} else if err != nil {
		return err
	}

	if len(ui) == 0 || proofs > 0 || !auto.PRComment {
		return nil // the summary comment, if any, is the comment job's
	}
	var commentID int64
	if prID != uuid.Nil {
		if commentID, _, err = w.o.Store.PRComment(ctx, prID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	body := github.RenderMissingProof(ui, mode == proofcheck.ModeBlock)
	newID, err := gh.UpsertComment(ctx, p.InstallationID, p.Repository, p.Number, commentID, body)
	if forbidden(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if prID != uuid.Nil {
		return w.o.Store.SavePRComment(ctx, prID, newID, github.Hash(body))
	}
	return nil
}

// automationOf returns the automation of the app a repository belongs to (defaults when
// none or on error).
func (w *Worker) automationOf(ctx context.Context, org uuid.UUID, repository string) store.Automation {
	owner, name, err := store.SplitRepo(repository)
	if err != nil {
		return store.DefaultAutomation
	}
	r, err := w.o.Store.FindRepository(ctx, org, owner, name)
	if err != nil {
		return store.DefaultAutomation
	}
	a, err := w.o.Store.RepositoryAutomation(ctx, r.ID)
	if err != nil {
		w.log.Warn("repository automation", "repository", repository, "err", err)
		return store.DefaultAutomation
	}
	return a
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
