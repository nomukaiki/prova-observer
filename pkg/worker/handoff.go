package worker

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// HandoffPayload is a store.JobPRHandoff job: post the hand-off for the proof's current
// review on the pull requests whose app posts it on its own (ADR 0031).
type HandoffPayload struct {
	OrgID   uuid.UUID `json:"org_id"`
	ProofID uuid.UUID `json:"proof_id"`
}

// HandoffTarget is a pull request a hand-off can be posted on.
type HandoffTarget struct {
	PR           store.PullRequest
	Installation int64
	// Automatic is true when the pull request's app posts hand-offs on its own.
	Automatic bool
	// AutoApprove is true when the pull request's app approves pull requests on GitHub on
	// its own once a person approves a proof (ADR 0037).
	AutoApprove bool
}

// SentBack reports whether a proof's review asks for a new proof.
func SentBack(p store.Proof) bool {
	return (p.Review == "changes_requested" || p.Review == "rejected") && p.ReviewedAt != nil
}

// HandoffTargets lists a proof's pull requests that a hand-off can be posted on: not merged
// or closed, in a repository with the GitHub App.
func HandoffTargets(ctx context.Context, st *store.Store, proofID uuid.UUID) ([]HandoffTarget, error) {
	ids, err := st.PullRequestsOfProof(ctx, proofID)
	if err != nil {
		return nil, err
	}
	var out []HandoffTarget
	for _, id := range ids {
		pr, _, inst, err := st.GetPullRequestByID(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if inst == 0 || pr.State == "merged" || pr.State == "closed" {
			continue
		}
		auto, err := st.RepositoryAutomation(ctx, pr.RepositoryID)
		if err != nil {
			return nil, err
		}
		out = append(out, HandoffTarget{PR: pr, Installation: inst, Automatic: auto.PRHandoff, AutoApprove: auto.PRApprove})
	}
	return out, nil
}

// HandoffComment renders the comment that hands a proof sent back to the coding agent.
func HandoffComment(origin string, p store.Proof) string {
	return github.RenderHandoff(github.Handoff{
		ProofID: p.ID.String(), Title: p.Title, URL: origin + "/proofs/" + p.ID.String(),
		Verdict: p.Review, Reviewer: p.ReviewerName, OpenComments: p.OpenComments,
	})
}

// PostHandoff posts the hand-off for p's current review as a new comment on each target and
// records it. by is who posted it; the zero Actor when Prova posts it on its own. It goes on
// with the other pull requests when one fails and returns what it posted with the errors.
func PostHandoff(ctx context.Context, st *store.Store, gh *github.App, origin string, p store.Proof, targets []HandoffTarget, by store.Actor) ([]store.Handoff, error) {
	if gh == nil || !SentBack(p) {
		return nil, nil
	}
	body := HandoffComment(origin, p)
	var posted []store.Handoff
	var errs []error
	for _, t := range targets {
		id, url, err := gh.CreateComment(ctx, t.Installation, t.PR.Repository, t.PR.Number, body)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s#%d: %w", t.PR.Repository, t.PR.Number, err))
			continue
		}
		h := store.Handoff{ProofID: p.ID, PullRequestID: t.PR.ID, Repository: t.PR.Repository, Number: t.PR.Number,
			ReviewedAt: *p.ReviewedAt, CommentID: id, CommentURL: url, Poster: by}
		if err := st.SaveHandoff(ctx, h); err != nil {
			errs = append(errs, err)
			continue
		}
		posted = append(posted, h)
	}
	return posted, errors.Join(errs...)
}

// handoff posts the hand-off on its own after a person sent a proof back, on the pull
// requests whose app asks for it and that do not have one for this review yet.
func (w *Worker) handoff(ctx context.Context, h HandoffPayload) error {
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
	// Undone, changed to an approval or deleted while the job waited.
	if !SentBack(p) || p.DeletedAt != nil {
		return nil
	}
	targets, err := HandoffTargets(ctx, w.o.Store, p.ID)
	if err != nil {
		return err
	}
	done, err := w.o.Store.Handoffs(ctx, p.ID, *p.ReviewedAt)
	if err != nil {
		return err
	}
	seen := map[uuid.UUID]bool{}
	for _, d := range done {
		seen[d.PullRequestID] = true
	}
	var todo []HandoffTarget
	for _, t := range targets {
		if t.Automatic && !seen[t.PR.ID] {
			todo = append(todo, t)
		}
	}
	_, err = PostHandoff(ctx, w.o.Store, w.o.GitHub, w.publicURL(ctx, h.OrgID), p, todo, store.Actor{})
	return err
}
