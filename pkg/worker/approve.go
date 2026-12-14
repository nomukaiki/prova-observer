package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Approving pull requests on GitHub after a person approves a proof (ADR 0037). The GitHub
// App submits the review, so it works when the person approving the proof opened the pull
// request (GitHub never lets authors approve their own).

// Approved reports whether a proof's current review is an approval.
func Approved(p store.Proof) bool {
	return p.Review == store.ReviewApproved && p.ReviewedAt != nil
}

// Outdated reports whether a pull request changed after the proof: both commits are known
// and differ. Either may be abbreviated.
func Outdated(p store.Proof, pr store.PullRequest) bool {
	a, b := strings.ToLower(p.CommitSHA), strings.ToLower(pr.HeadSHA)
	if a == "" || b == "" {
		return false
	}
	return !strings.HasPrefix(a, b) && !strings.HasPrefix(b, a)
}

// ApprovalBody renders the body of the approving review for p.
func ApprovalBody(origin string, p store.Proof) string {
	return github.RenderApproval(github.Approval{Title: p.Title, URL: origin + "/proofs/" + p.ID.String(), Reviewer: p.ReviewerName, Commit: p.CommitSHA})
}

// ApprovePullRequests submits an approving review on each target and records it. by is who
// asked; the zero Actor when Prova approves on its own. It goes on with the other pull
// requests when one fails and returns what it approved with the errors.
func ApprovePullRequests(ctx context.Context, st *store.Store, gh *github.App, origin string, p store.Proof, targets []HandoffTarget, by store.Actor) ([]store.PRApproval, error) {
	if gh == nil || !Approved(p) {
		return nil, nil
	}
	body := ApprovalBody(origin, p)
	var done []store.PRApproval
	var errs []error
	for _, t := range targets {
		id, url, err := gh.ApprovePullRequest(ctx, t.Installation, t.PR.Repository, t.PR.Number, body)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s#%d: %w", t.PR.Repository, t.PR.Number, err))
			continue
		}
		a := store.PRApproval{ProofID: p.ID, PullRequestID: t.PR.ID, Repository: t.PR.Repository, Number: t.PR.Number,
			ReviewedAt: *p.ReviewedAt, ReviewID: id, ReviewURL: url, Approver: by}
		if err := st.SavePRApproval(ctx, a); err != nil {
			errs = append(errs, err)
			continue
		}
		done = append(done, a)
	}
	return done, errors.Join(errs...)
}

// approve runs after a person reviews a proof: it dismisses the approvals Prova submitted
// for an approval that was since undone or changed, and, when the proof is approved and
// its app asks for it, approves the open pull requests that do not have Prova's approval
// for this review yet and did not change after the proof.
func (w *Worker) approve(ctx context.Context, h HandoffPayload) error {
	if w.o.GitHub == nil {
		return nil
	}
	p, err := w.o.Store.GetProof(ctx, h.OrgID, h.ProofID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var current = p.ReviewedAt
	if !Approved(p) || p.DeletedAt != nil {
		current = nil
	}
	stale, err := w.o.Store.StalePRApprovals(ctx, p.ID, current)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range stale {
		pr, _, inst, err := w.o.Store.GetPullRequestByID(ctx, a.PullRequestID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, err)
			continue
		}
		// Merged or closed pull requests keep their history; without the App there is
		// nothing Prova can do.
		if err == nil && inst != 0 && pr.State != "merged" && pr.State != "closed" {
			if err := w.o.GitHub.DismissReview(ctx, inst, a.Repository, a.Number, a.ReviewID, "The Prova proof is no longer approved."); err != nil {
				errs = append(errs, fmt.Errorf("%s#%d: %w", a.Repository, a.Number, err))
				continue
			}
		}
		if err := w.o.Store.DismissPRApproval(ctx, a.ID); err != nil {
			errs = append(errs, err)
		}
	}
	if current == nil {
		return errors.Join(errs...)
	}
	targets, err := HandoffTargets(ctx, w.o.Store, p.ID)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	done, err := w.o.Store.PRApprovals(ctx, p.ID, *p.ReviewedAt)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	seen := map[uuid.UUID]bool{}
	for _, d := range done {
		seen[d.PullRequestID] = true
	}
	var todo []HandoffTarget
	for _, t := range targets {
		if t.AutoApprove && !seen[t.PR.ID] && !Outdated(p, t.PR) {
			todo = append(todo, t)
		}
	}
	if _, err := ApprovePullRequests(ctx, w.o.Store, w.o.GitHub, w.publicURL(ctx, h.OrgID), p, todo, store.Actor{}); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
